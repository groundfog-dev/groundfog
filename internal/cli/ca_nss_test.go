package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"groundfog.dev/internal/ca"
)

// nssHome makes a home with a native, a snap and a flatpak Firefox
// profile (each with a cert9.db) and one profile Firefox never started.
func nssHome(t *testing.T, create func(dir string)) string {
	t.Helper()
	home := t.TempDir()
	for _, p := range []string{".mozilla/firefox/a.default", "snap/firefox/common/.mozilla/firefox/b.default", ".var/app/org.mozilla.firefox/.mozilla/firefox/c.default"} {
		dir := filepath.Join(home, p)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		create(dir)
	}
	if err := os.MkdirAll(filepath.Join(home, ".mozilla/firefox/unused"), 0o700); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestNSSPlan(t *testing.T) {
	c, err := ca.Load(t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	home := nssHome(t, func(dir string) { _ = os.WriteFile(filepath.Join(dir, "cert9.db"), nil, 0o600) })
	present := map[string]bool{filepath.Join(home, ".mozilla/firefox/a.default"): true}
	h := trustHost{goos: "linux", home: home, lookPath: func(string) bool { return true }, fileExists: fileExists,
		nssCerts: func(db, nick string) int {
			if nick == "groundfog-x" && present[db] {
				return 1
			}
			return 0
		}}
	strs := func(plan []trustStep) string {
		var s []string
		for _, p := range plan {
			s = append(s, filepath.ToSlash(strings.ReplaceAll(p.String(), home, "~")))
			if !p.soft {
				t.Errorf("%s is not soft", p)
			}
		}
		return strings.Join(s, "\n")
	}

	plan, note := nssPlan(h, "x", c, nssInstall)
	want := `mkdir -p ~/.pki/nssdb
certutil -N -d sql:~/.pki/nssdb --empty-password
certutil -A -d sql:~/.pki/nssdb -n groundfog-x -t C,, -a
certutil -D -d sql:~/.mozilla/firefox/a.default -n groundfog-x
certutil -A -d sql:~/.mozilla/firefox/a.default -n groundfog-x -t C,, -a
certutil -A -d sql:~/snap/firefox/common/.mozilla/firefox/b.default -n groundfog-x -t C,, -a
certutil -A -d sql:~/.var/app/org.mozilla.firefox/.mozilla/firefox/c.default -n groundfog-x -t C,, -a`
	if got := strs(plan); got != want || note != "" {
		t.Fatalf("install = %q (note %q), want\n%s", got, note, want)
	}
	if !bytes.Equal(plan[2].stdin, c.PEM()) {
		t.Error("add step does not read the CA from stdin")
	}
	plan, _ = nssPlan(h, "x", c, nssUninstall)
	if got := strs(plan); got != "certutil -D -d sql:~/.mozilla/firefox/a.default -n groundfog-x" {
		t.Errorf("uninstall = %q", got)
	}
	plan, _ = nssPlan(h, "x", c, nssReplace)
	if got := strs(plan); got != "certutil -D -d sql:~/.mozilla/firefox/a.default -n groundfog-x\ncertutil -A -d sql:~/.mozilla/firefox/a.default -n groundfog-x -t C,, -a" {
		t.Errorf("replace = %q", got)
	}

	sudo := h
	sudo.nssUser = "alice"
	plan, _ = nssPlan(sudo, "x", c, nssUninstall)
	if got := strs(plan); got != "sudo -u alice certutil -D -d sql:~/.mozilla/firefox/a.default -n groundfog-x" {
		t.Errorf("as sudo user = %q", got)
	}

	missing := h
	missing.lookPath = func(n string) bool { return n != "certutil" }
	plan, note = nssPlan(missing, "x", c, nssInstall)
	if plan != nil || !strings.Contains(note, "libnss3-tools") {
		t.Errorf("without certutil: %v, note %q", plan, note)
	}
	if _, note = nssPlan(missing, "x", c, nssUninstall); note != "" {
		t.Errorf("uninstall without certutil notes %q", note)
	}
	if plan, _ = nssPlan(trustHost{goos: "darwin", home: home}, "x", c, nssInstall); plan != nil {
		t.Errorf("darwin plan = %v", plan)
	}
}

// TestNSSPlanSandboxedChromium: the Chromium snap and the flatpak
// Chromium and Chrome each keep their own NSS database, which is managed
// like a Firefox profile: only when it has a cert9.db, never created
// (#1259).
func TestNSSPlanSandboxedChromium(t *testing.T) {
	c, err := ca.Load(t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	sandboxed := []string{"snap/chromium/current/.pki/nssdb", ".var/app/org.chromium.Chromium/.pki/nssdb", ".var/app/com.google.Chrome/.pki/nssdb"}
	chrome := "mkdir -p ~/.pki/nssdb\ncertutil -N -d sql:~/.pki/nssdb --empty-password\ncertutil -A -d sql:~/.pki/nssdb -n groundfog-x -t C,, -a"
	h := trustHost{goos: "linux", home: home, lookPath: func(string) bool { return true }, fileExists: fileExists,
		// The snap's database holds the CA and an earlier one beside it,
		// the Chrome flatpak's the CA alone.
		nssCerts: func(db, nick string) int {
			if nick != "groundfog-x" {
				return 0
			}
			switch db {
			case filepath.Join(home, sandboxed[0]):
				return 2
			case filepath.Join(home, sandboxed[2]):
				return 1
			}
			return 0
		}}
	strs := func(plan []trustStep) string {
		var s []string
		for _, p := range plan {
			s = append(s, filepath.ToSlash(strings.ReplaceAll(p.String(), home, "~")))
			if !p.soft {
				t.Errorf("%s is not soft", p)
			}
		}
		return strings.Join(s, "\n")
	}

	// None installed: the plan is Chrome's alone and creates nothing
	// under snap/ or .var/app/.
	if plan, _ := nssPlan(h, "x", c, nssInstall); strs(plan) != chrome {
		t.Errorf("install without sandboxed browsers =\n%s\nwant\n%s", strs(plan), chrome)
	}

	for _, p := range sandboxed {
		dir := filepath.Join(home, p)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "cert9.db"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const (
		snapDel     = "certutil -D -d sql:~/snap/chromium/current/.pki/nssdb -n groundfog-x"
		snapAdd     = "certutil -A -d sql:~/snap/chromium/current/.pki/nssdb -n groundfog-x -t C,, -a"
		chromiumAdd = "certutil -A -d sql:~/.var/app/org.chromium.Chromium/.pki/nssdb -n groundfog-x -t C,, -a"
		chromeDel   = "certutil -D -d sql:~/.var/app/com.google.Chrome/.pki/nssdb -n groundfog-x"
		chromeAdd   = "certutil -A -d sql:~/.var/app/com.google.Chrome/.pki/nssdb -n groundfog-x -t C,, -a"
	)
	plan, _ := nssPlan(h, "x", c, nssInstall)
	want := strings.Join([]string{chrome, snapDel, snapDel, snapAdd, chromiumAdd, chromeDel, chromeAdd}, "\n")
	if got := strs(plan); got != want {
		t.Fatalf("install =\n%s\nwant\n%s", got, want)
	}
	for _, p := range plan {
		if p.args[1] == "-A" && !bytes.Equal(p.stdin, c.PEM()) {
			t.Errorf("%s does not read the CA from stdin", p)
		}
	}

	if got, want := strs(planOf(nssPlan(h, "x", c, nssUninstall))), strings.Join([]string{snapDel, snapDel, chromeDel}, "\n"); got != want {
		t.Errorf("uninstall =\n%s\nwant\n%s", got, want)
	}
	if got, want := strs(planOf(nssPlan(h, "x", c, nssReplace))), strings.Join([]string{snapDel, snapDel, snapAdd, chromeDel, chromeAdd}, "\n"); got != want {
		t.Errorf("replace =\n%s\nwant\n%s", got, want)
	}
	sudo := h
	sudo.nssUser = "alice"
	for _, mode := range []nssMode{nssInstall, nssUninstall, nssReplace} {
		for _, p := range planOf(nssPlan(sudo, "x", c, mode)) {
			if !strings.HasPrefix(p.String(), "sudo -u alice ") {
				t.Errorf("mode %d: %s does not run as the sudo user", mode, p)
			}
		}
	}
}

// planOf drops nssPlan's note.
func planOf(plan []trustStep, _ string) []trustStep { return plan }

// TestNSSTrust runs the plans with the real certutil: install creates
// Chrome's database and trusts the CA everywhere (the Chromium snap's and
// the Firefox profiles' too), rotate replaces it and uninstall removes it.
func TestNSSTrust(t *testing.T) {
	// The certutil on Windows is Microsoft's, not NSS's; groundfog uses NSS
	// only on Linux.
	if runtime.GOOS != "linux" {
		t.Skip("NSS trust is Linux-only")
	}
	if !certutilPresent() {
		t.Skip("no certutil")
	}
	home := nssHome(t, func(dir string) {
		if out, err := exec.Command("certutil", "-N", "-d", "sql:"+dir, "--empty-password").CombinedOutput(); err != nil {
			t.Fatalf("certutil -N: %v\n%s", err, out)
		}
	})
	// The Chromium snap's database, reached through `current` as on a
	// real system, where it links to the active revision.
	rev := filepath.Join(home, "snap/chromium/3301/.pki/nssdb")
	if err := os.MkdirAll(rev, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("3301", filepath.Join(home, "snap/chromium/current")); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("certutil", "-N", "-d", "sql:"+rev, "--empty-password").CombinedOutput(); err != nil {
		t.Fatalf("certutil -N: %v\n%s", err, out)
	}
	c, err := ca.Load(t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	h := trustHost{goos: "linux", home: home, lookPath: func(n string) bool { _, err := exec.LookPath(n); return err == nil },
		nssCerts: nssCerts, fileExists: fileExists}
	run := func(mode nssMode) {
		t.Helper()
		plan, _ := nssPlan(h, "test", c, mode)
		var out, errb bytes.Buffer
		cmd := &cobra.Command{}
		cmd.SetOut(&out)
		cmd.SetErr(&errb)
		if err := runPlan(cmd, plan, true, false); err != nil || errb.Len() > 0 {
			t.Fatalf("run: %v\n%s", err, errb.String())
		}
	}
	dbs := nssDBs(home)
	if len(dbs) != 5 || dbs[1].what != "Chromium snap" || dbs[1].dir != filepath.Join(home, "snap/chromium/current/.pki/nssdb") {
		t.Fatalf("dbs = %v", dbs)
	}
	// untrusted is a Firefox profile that loses the CA before rotate.
	const untrusted = 2
	// trusted returns the DER of the CA trusted in db with "C,,".
	trusted := func(db nssDB) []byte {
		out, err := exec.Command("certutil", "-L", "-d", db.arg()).Output()
		if err != nil || !strings.Contains(string(out), "groundfog-test") {
			return nil
		}
		for _, l := range strings.Split(string(out), "\n") {
			if f := strings.Fields(l); len(f) == 2 && f[0] == "groundfog-test" && f[1] != "C,," {
				t.Errorf("%s: trust %q", db.what, f[1])
			}
		}
		der, _ := exec.Command("certutil", "-L", "-d", db.arg(), "-n", "groundfog-test", "-r").Output()
		return der
	}

	run(nssInstall)
	run(nssInstall) // idempotent
	for _, d := range dbs {
		if !bytes.Equal(trusted(d), c.Certificate().Raw) {
			t.Errorf("%s does not trust the CA after install", d.what)
		}
	}

	if err := c.Rotate("test"); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("certutil", "-D", "-d", dbs[untrusted].arg(), "-n", "groundfog-test").CombinedOutput(); err != nil {
		t.Fatalf("certutil -D: %v\n%s", err, out)
	}
	run(nssReplace)
	if trusted(dbs[untrusted]) != nil {
		t.Errorf("rotate added the CA to %s, which did not trust the old one", dbs[untrusted].what)
	}
	for _, d := range append(dbs[:untrusted:untrusted], dbs[untrusted+1:]...) {
		if !bytes.Equal(trusted(d), c.Certificate().Raw) {
			t.Errorf("%s does not trust the rotated CA", d.what)
		}
	}

	// An earlier CA of the instance beside the current one, as an older
	// groundfog could leave it: install keeps only the current one (#1174).
	earlier, err := ca.Load(t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	add := exec.Command("certutil", "-A", "-d", dbs[0].arg(), "-n", "groundfog-test", "-t", "C,,", "-a")
	add.Stdin = bytes.NewReader(earlier.PEM())
	if out, err := add.CombinedOutput(); err != nil {
		t.Fatalf("certutil -A: %v\n%s", err, out)
	}
	if n := nssCerts(dbs[0].dir, "groundfog-test"); n != 2 {
		t.Fatalf("%s holds %d groundfog-test certificates, want 2", dbs[0].what, n)
	}
	run(nssInstall)
	if n := nssCerts(dbs[0].dir, "groundfog-test"); n != 1 || !bytes.Equal(trusted(dbs[0]), c.Certificate().Raw) {
		t.Errorf("%s holds %d groundfog-test certificates after install, want only the current CA", dbs[0].what, n)
	}

	run(nssUninstall)
	for _, d := range dbs {
		if n := nssCerts(d.dir, "groundfog-test"); n != 0 {
			t.Errorf("%s holds %d groundfog-test certificates after uninstall", d.what, n)
		}
		if trusted(d) != nil {
			t.Errorf("%s still trusts the CA after uninstall", d.what)
		}
	}
}

// TestNSSPlanRemovesEveryCopy: certutil -D removes one certificate of a
// nickname at a time, so a database holding the instance's earlier CAs
// too gets one delete for each before the add, and on uninstall (#1174).
func TestNSSPlanRemovesEveryCopy(t *testing.T) {
	c, err := ca.Load(t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	db := filepath.Join(home, ".pki/nssdb")
	h := trustHost{goos: "linux", home: home, lookPath: func(string) bool { return true }, fileExists: func(string) bool { return true },
		nssCerts: func(d, nick string) int {
			if d == db && nick == "groundfog-x" {
				return 3
			}
			return 0
		}}
	dels := strings.Repeat("certutil -D -d sql:"+db+" -n groundfog-x\n", 3)
	readd := dels + "certutil -A -d sql:" + db + " -n groundfog-x -t C,, -a"
	for mode, want := range map[nssMode]string{
		nssInstall:   readd,
		nssReplace:   readd,
		nssUninstall: strings.TrimSuffix(dels, "\n"),
	} {
		plan, _ := nssPlan(h, "x", c, mode)
		if got := planString(plan); got != want {
			t.Errorf("mode %d =\n%s\nwant\n%s", mode, got, want)
		}
	}
}
