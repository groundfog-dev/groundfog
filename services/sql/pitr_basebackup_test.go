package sql_test

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	sqladmin "google.golang.org/api/sqladmin/v1beta4"

	"groundfog.dev/emutest"
	"groundfog.dev/services/sql"
	"groundfog.dev/services/sql/proxy"
)

// recyclingBaseBackup stands in for pg_basebackup in an instance's
// container. It runs the real one and, once the server is sending the data
// files, freezes it, writes to the database and checkpoints until the
// server has removed the WAL segment the Base backup starts in, and lets it
// go on. The rate limit makes the backup last a few seconds, so that it is
// still sending when it is frozen; if it were not, the script would fail.
const recyclingBaseBackup = `#!/bin/sh
set -eu
sql() { psql -X -At -v ON_ERROR_STOP=1 -h "$SOCKET" -p "$PORT" -U "$SUPERUSER" -d app -c "$1"; }
pg_basebackup.real --max-rate=4M "$@" &
pid=$!
until [ "$(sql "SELECT phase FROM pg_stat_progress_basebackup")" = "streaming database files" ]; do
	kill -0 $pid
	sleep 0.05
done
kill -STOP $pid
start=$(sql "SELECT pg_walfile_name(pg_current_wal_lsn())")
while [ "$(sql "SELECT count(*) FROM pg_ls_waldir() WHERE name = '$start'")" != 0 ]; do
	sql "UPDATE items SET n = n + 1" >&2
	sql "SELECT pg_switch_wal()" >&2
	sql "CHECKPOINT" >&2
done
[ "$(sql "SELECT phase FROM pg_stat_progress_basebackup")" = "streaming database files" ]
touch /tmp/recycled
kill -CONT $pid
wait $pid
`

// TestBaseBackupWhileWALIsRecycled covers #1497: a Base backup succeeds
// when the server removes the WAL it starts in while it runs, holds no WAL
// itself, and is recovered from with the archived WAL alone; and restoring
// another instance's backup into an instance with point-in-time recovery
// leaves it with one Base backup, of the restored data.
func TestBaseBackupWhileWALIsRecycled(t *testing.T) {
	emutest.RequireRuntime(t)
	t.Parallel()
	inst := emutest.Start(t, []string{"sql"})
	svc := adminClient(t, inst)
	sqlSvc := serviceNamed(t, inst, "sql")
	ctx := context.Background()
	create := func(name string) {
		t.Helper()
		createInstance(t, svc, &sqladmin.DatabaseInstance{
			Name: name, DatabaseVersion: "POSTGRES_18", RootPassword: "rootpw",
			Settings: &sqladmin.Settings{
				IpConfiguration:     &sqladmin.IpConfiguration{Ipv4Enabled: true, AuthorizedNetworks: []*sqladmin.AclEntry{{Value: "0.0.0.0/0"}}},
				BackupConfiguration: &sqladmin.BackupConfiguration{Enabled: true, PointInTimeRecoveryEnabled: true},
			},
		})
	}
	sh := func(name, script string) string {
		t.Helper()
		out, err := sql.ExecIn(ctx, sqlSvc, testProject, name, "sh", "-c", script)
		if err != nil {
			t.Fatalf("%s: %v", script, err)
		}
		return strings.TrimSpace(out)
	}
	exec := func(name, q string) {
		t.Helper()
		c := connectHost(t, inst, name, "postgres", "rootpw", "app")
		defer c.Close(ctx)
		if _, err := c.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	rows := func(name string) int {
		t.Helper()
		c := connectHost(t, inst, name, "postgres", "rootpw", "app")
		defer c.Close(ctx)
		return count(t, c, "SELECT count(*) FROM items")
	}

	create("busy")
	waitOp(t, svc, must(svc.Databases.Insert(testProject, "busy", &sqladmin.Database{Name: "app"}).Do()))
	exec("busy", "CREATE TABLE items (id int PRIMARY KEY, n int NOT NULL DEFAULT 0); INSERT INTO items SELECT generate_series(1, 5)")

	script := strings.NewReplacer("$SOCKET", proxy.SocketDir, "$PORT", strconv.Itoa(proxy.InternalPort), "$SUPERUSER", sql.Superuser).Replace(recyclingBaseBackup)
	sh("busy", "bin=$(command -v pg_basebackup) && mv \"$bin\" \"$bin.real\" && cat > \"$bin\" <<'EOF'\n"+script+"EOF\nchmod 755 \"$bin\"")
	waitOp(t, svc, must(svc.BackupRuns.Insert(testProject, "busy", &sqladmin.BackupRun{}).Do()))
	sh("busy", "test -f /tmp/recycled") // the stand-in ran
	sh("busy", "bin=$(command -v pg_basebackup) && mv \"$bin.real\" \"$bin\"")

	bases, _, err := sql.WALArchive(ctx, sqlSvc, testProject, "busy")
	if err != nil || len(bases) != 2 {
		t.Fatalf("Base backups = %+v, %v; want the one from the create and the backup's", bases, err)
	}
	base := bases[1]
	files := strings.Fields(sh("busy", "tar -tzf "+proxy.ArchiveDir+"/base/"+strconv.FormatInt(base.End, 10)+"/base.tar.gz"))
	hasControl := false
	for _, f := range files {
		f = strings.TrimPrefix(f, "./")
		hasControl = hasControl || f == "global/pg_control"
		if strings.HasPrefix(f, "pg_wal/") && !strings.HasSuffix(f, "/") {
			t.Errorf("the Base backup holds WAL: %s", f)
		}
	}
	if !hasControl {
		t.Fatalf("the Base backup lacks global/pg_control: %v", files)
	}

	// Recovery to just after the Base backup's end needs all of the WAL
	// written while it ran, which only the archive has.
	exec("busy", "INSERT INTO items SELECT generate_series(6, 10)")
	waitOp(t, svc, must(svc.Instances.Clone(testProject, "busy", &sqladmin.InstancesCloneRequest{CloneContext: &sqladmin.CloneContext{
		DestinationInstanceName: "busy-clone", PointInTime: time.UnixMicro(base.End + 1).UTC().Format(time.RFC3339Nano),
	}}).Do()))
	if n := rows("busy-clone"); n != 5 {
		t.Fatalf("rows in the clone as of the Base backup's end = %d, want 5", n)
	}

	// Another instance's backup.
	create("target")
	run := must(svc.BackupRuns.List(testProject, "busy").Do()).Items[0]
	restored := time.Now()
	waitOp(t, svc, must(svc.Instances.RestoreBackup(testProject, "target", &sqladmin.InstancesRestoreBackupRequest{
		RestoreBackupContext: &sqladmin.RestoreBackupContext{BackupRunId: run.Id, InstanceId: "busy", Project: testProject},
	}).Do()))
	if n := rows("target"); n != 5 {
		t.Fatalf("rows after the restore = %d, want 5", n)
	}
	if bases, _, err := sql.WALArchive(ctx, sqlSvc, testProject, "target"); err != nil || len(bases) != 1 {
		t.Fatalf("Base backups after the restore = %+v, %v; want one", bases, err)
	}
	if rt := must(svc.Projects.Instances.GetLatestRecoveryTime(testProject, "target").Do()); !parseTime(t, rt.EarliestRecoveryTime).After(restored) {
		t.Fatalf("earliestRecoveryTime = %s, want it after the restore began at %s", rt.EarliestRecoveryTime, restored)
	}
}
