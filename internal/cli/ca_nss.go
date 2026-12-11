package cli

import (
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
)

// Browsers on Linux ignore the OS trust store: Chrome reads the user's
// shared NSS database (~/.pki/nssdb), a sandboxed Chromium or Chrome
// (snap, flatpak) its own and Firefox each profile's own cert9.db. `groundfog ca install` adds the CA to them with certutil, as the
// user who owns them (Section 7.4).

// nssProvider is the package that ships certutil on Debian and Ubuntu.
const nssProvider = "libnss3-tools"

// firefoxProfileRoots are where native, snap and flatpak Firefox keep
// their profiles, relative to the home directory.
var firefoxProfileRoots = []string{
	".mozilla/firefox",
	"snap/firefox/common/.mozilla/firefox",
	".var/app/org.mozilla.firefox/.mozilla/firefox",
}

// sandboxedChromiumDBs are the NSS databases of Chromium-based browsers
// whose sandbox hides ~/.pki/nssdb, relative to the home directory. The
// snap's path goes through `current`, the symlink snapd moves to each new
// revision after copying the data forward, so it survives a refresh.
var sandboxedChromiumDBs = []nssDB{
	{"snap/chromium/current/.pki/nssdb", "Chromium snap"},
	{".var/app/org.chromium.Chromium/.pki/nssdb", "Chromium flatpak"},
	{".var/app/com.google.Chrome/.pki/nssdb", "Chrome flatpak"},
}

// nssUser returns the user whose NSS databases groundfog manages: the
// invoking user, or the one behind sudo when run as root. name is set
// only in the sudo case, where steps must run as that user.
func nssUser(root bool) (home, name string) {
	if su := os.Getenv("SUDO_USER"); root && su != "" && su != "root" {
		if u, err := user.Lookup(su); err == nil {
			return u.HomeDir, su
		}
	}
	home, _ = os.UserHomeDir()
	return home, ""
}

// nssDB is one NSS database the CA is trusted in.
type nssDB struct {
	dir  string
	what string // "Chrome", "Chromium snap", … or "Firefox profile NAME"
}

func (d nssDB) arg() string { return "sql:" + d.dir }

// nssDBs lists the user's NSS databases: Chrome's (even if it does not
// exist yet), then each sandboxed Chromium's and every Firefox profile's
// that has a cert9.db. Those are never created: a browser that has not
// run has nothing to trust the CA in.
func nssDBs(home string) []nssDB {
	if home == "" {
		return nil
	}
	dbs := []nssDB{{dir: filepath.Join(home, ".pki/nssdb"), what: "Chrome"}}
	for _, b := range sandboxedChromiumDBs {
		b.dir = filepath.Join(home, b.dir)
		if fileExists(filepath.Join(b.dir, "cert9.db")) {
			dbs = append(dbs, b)
		}
	}
	for _, r := range firefoxProfileRoots {
		m, _ := filepath.Glob(filepath.Join(home, r, "*", "cert9.db"))
		for _, f := range m {
			dir := filepath.Dir(f)
			dbs = append(dbs, nssDB{dir: dir, what: "Firefox profile " + filepath.Base(dir)})
		}
	}
	return dbs
}

func nssNickname(instance string) string { return "groundfog-" + instance }

func certutilPresent() bool { _, err := exec.LookPath("certutil"); return err == nil }

// nssCerts counts the certificates db holds under nick: a rotated or
// re-created CA has the same subject, so an older groundfog could leave it
// beside the current one.
func nssCerts(db, nick string) int {
	out, err := exec.Command("certutil", "-L", "-d", "sql:"+db, "-n", nick, "-a").Output()
	if err != nil {
		return 0
	}
	return strings.Count(string(out), "-----BEGIN CERTIFICATE-----")
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// nssMode selects what nssPlan does.
type nssMode int

const (
	nssInstall   nssMode = iota // add to every database, creating Chrome's
	nssUninstall                // remove where present
	nssReplace                  // re-add where present (`ca rotate`)
)

// nssPlan returns the certutil steps for mode, run as the NSS user. The
// CA is added as a trusted CA for TLS servers ("C,,") under the nickname
// groundfog-INSTANCE; every existing entry (certutil -D removes one at a
// time) is deleted first so a rotated CA replaces the earlier ones.
// Without certutil the plan is empty and note says what to install. The
// steps are soft: a failing browser database never fails the rest of the
// install.
func nssPlan(h trustHost, instance string, c trustCert, mode nssMode) (plan []trustStep, note string) {
	if h.goos != "linux" {
		return nil, ""
	}
	dbs := nssDBs(h.home)
	if len(dbs) == 0 {
		return nil, ""
	}
	if !h.lookPath("certutil") {
		if mode == nssInstall {
			note = "certutil not found: install " + nssProvider + " and re-run `groundfog ca install` to trust the CA in Chrome and Firefox"
		}
		return nil, note
	}
	as := func(args ...string) []string {
		if h.nssUser != "" {
			return append([]string{"sudo", "-u", h.nssUser}, args...)
		}
		return args
	}
	nick := nssNickname(instance)
	for _, d := range dbs {
		n := 0
		if h.fileExists(filepath.Join(d.dir, "cert9.db")) {
			n = h.nssCerts(d.dir, nick)
		}
		has := n > 0
		for range n {
			plan = append(plan, trustStep{args: as("certutil", "-D", "-d", d.arg(), "-n", nick), soft: true})
		}
		if mode == nssUninstall || (mode == nssReplace && !has) {
			continue
		}
		if !h.fileExists(filepath.Join(d.dir, "cert9.db")) {
			plan = append(plan,
				trustStep{args: as("mkdir", "-p", d.dir), soft: true},
				trustStep{args: as("certutil", "-N", "-d", d.arg(), "--empty-password"), soft: true})
		}
		plan = append(plan, trustStep{args: as("certutil", "-A", "-d", d.arg(), "-n", nick, "-t", "C,,", "-a"), stdin: c.PEM(), soft: true})
	}
	return plan, note
}
