package gke

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"cloud.google.com/go/container/apiv1/containerpb"

	"github.com/linuxuser586/gcpemu/internal/netplane"
	"github.com/linuxuser586/gcpemu/internal/runtime"
	"github.com/linuxuser586/gcpemu/internal/store"
	"github.com/linuxuser586/gcpemu/internal/vmrelay"
)

// logDocker is a Docker API serving one node container, which has written
// logs, or whose logs it fails to read when logErr is set.
type logDocker struct {
	mu      sync.Mutex
	name    string
	logs    string
	logErr  string
	deleted bool
}

func (d *logDocker) serve(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/v1.41")
	d.mu.Lock()
	defer d.mu.Unlock()
	ct := "/containers/" + d.name
	switch {
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/networks/"):
		_ = json.NewEncoder(w).Encode(map[string]any{"Id": "svc", "Name": strings.TrimPrefix(path, "/networks/"),
			"Options": map[string]string{"com.docker.network.bridge.name": "br-svc"},
			"IPAM":    map[string]any{"Config": []map[string]string{{"Subnet": "10.9.0.0/24", "Gateway": "10.9.0.1"}}}})
	case r.Method == http.MethodGet && path == ct+"/logs" && !d.deleted:
		if d.logErr != "" {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]string{"message": d.logErr})
			return
		}
		// One stderr frame of Docker's multiplexed stream.
		hdr := make([]byte, 8)
		hdr[0] = 2
		binary.BigEndian.PutUint32(hdr[4:], uint32(len(d.logs)))
		_, _ = w.Write(append(hdr, d.logs...))
	case r.Method == http.MethodDelete && path == ct:
		d.deleted = true
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodDelete && strings.HasPrefix(path, "/volumes/"):
		w.WriteHeader(http.StatusNoContent)
	default:
		notFound(w)
	}
}

// removeOneNode stores a running cluster c with node n0 in pool pool-a,
// removes n0 through removeNodes against d, and returns what the
// service logged.
func removeOneNode(t *testing.T, d *logDocker) string {
	t.Helper()
	s := newUnitService(t)
	logBuf := &syncBuffer{}
	s.env.Log = slog.New(slog.NewTextHandler(logBuf, nil))
	rec := &clusterRecord{Int: clusterInternal{Project: "p", Location: "us-central1-a", Name: "c",
		Nodes: []nodeRecord{{Name: "n0", Pool: "pool-a"}}}}
	rec.setCluster(&containerpb.Cluster{Name: "c", Id: "id1", Location: "us-central1-a", Status: containerpb.Cluster_RUNNING})
	if err := s.env.Store.Update(func(tx store.Tx) error { return putCluster(tx, rec) }); err != nil {
		t.Fatal(err)
	}
	d.name = "gcpemu-i1-gke-c-id1-n0"
	srv := httptest.NewServer(http.HandlerFunc(d.serve))
	t.Cleanup(srv.Close)
	cl, err := runtime.New("tcp://" + strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(vmrelay.Env, "off")
	m := &runtime.Manager{Client: cl, InstanceID: "i1", Ephemeral: true, Log: slog.Default()}
	np := netplane.New(m, func() map[string]string { return nil }, "127.0.0.1", slog.Default())
	t.Cleanup(func() { np.Close(context.Background()) })
	s.env.Containers = planeOnly{np: np}
	s.testVPC = noSubnets{}

	if err := s.removeNodes(context.Background(), rec.key(), rec.Int.Nodes); err != nil {
		t.Fatalf("removeNodes: %v", err)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.deleted {
		t.Error("the node's container was not removed")
	}
	return logBuf.String()
}

// Removing a node copies the tail of its container's log into the
// emulator's log first, tagged with the cluster, pool and node, so that it
// outlives the container (#1246).
func TestRemovedNodeLogTail(t *testing.T) {
	out := removeOneNode(t, &logDocker{logs: "k3s: node lease renewed\ngke-node: front end unreachable\n"})
	var line string
	for l := range strings.Lines(out) {
		if strings.Contains(l, "node=n0") {
			line = l
		}
	}
	if line == "" {
		t.Fatalf("no log record names node n0; log:\n%s", out)
	}
	for _, want := range []string{"cluster=p/us-central1-a/c", "pool=pool-a", "k3s: node lease renewed", "gke-node: front end unreachable"} {
		if !strings.Contains(line, want) {
			t.Errorf("node log record %q; want it to contain %q", line, want)
		}
	}
}

// A node whose log cannot be read is still removed, with one line naming
// the node and the read error (#1246).
func TestRemovedNodeLogTailUnreadable(t *testing.T) {
	out := removeOneNode(t, &logDocker{logErr: "unable to open a handle to the library"})
	var lines []string
	for l := range strings.Lines(out) {
		if strings.Contains(l, "node=n0") {
			lines = append(lines, l)
		}
	}
	if len(lines) != 1 || !strings.Contains(lines[0], "unable to open a handle to the library") {
		t.Fatalf("log records naming node n0: %q; want one with the read error", lines)
	}
}
