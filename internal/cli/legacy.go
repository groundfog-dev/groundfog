package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// groundfog was gcpemu up to v0.19.2 (ADR 0104) and doesn't migrate what
// gcpemu left on a host: its state directory, Resolver route records, the
// macOS loopback LaunchDaemon and Linux's gcpemu-dnsN links. Starting an
// Instance warns once when any of them is still there, so a user who
// skipped the cleanup in the release notes learns why the old CA and
// routes linger and why groundfog starts empty.

// legacyCandidates returns where gcpemu kept host state for goos. A path
// may be a glob.
func legacyCandidates(goos, home, configDir string, getenv func(string) string) []string {
	state := filepath.Join(home, ".local", "state", "gcpemu")
	if d := getenv("XDG_STATE_HOME"); d != "" {
		state = filepath.Join(d, "gcpemu")
	} else if d := getenv("LOCALAPPDATA"); goos == "windows" && d != "" {
		state = filepath.Join(d, "gcpemu")
	}
	paths := []string{state, filepath.Join(configDir, "gcpemu")}
	switch goos {
	case "linux":
		paths = append(paths, "/sys/class/net/gcpemu-dns*")
	case "darwin":
		paths = append(paths, "/Library/LaunchDaemons/io.github.linuxuser586.gcpemu.loopback.plist")
	}
	return paths
}

// legacyLeftovers returns the candidates that exist, expanding globs.
// exists reports a plain path; it is a parameter for tests.
func legacyLeftovers(candidates []string, exists func(string) bool) []string {
	var found []string
	for _, p := range candidates {
		if strings.ContainsAny(p, "*?[") {
			m, _ := filepath.Glob(p)
			found = append(found, m...)
			continue
		}
		if exists(p) {
			found = append(found, p)
		}
	}
	return found
}

// warnLegacy writes the warning for found, or nothing when it is empty.
func warnLegacy(w io.Writer, found []string) {
	if len(found) == 0 {
		return
	}
	fmt.Fprintf(w, "warning: gcpemu, groundfog's former name, left state on this host that groundfog doesn't use:\n  %s\n"+
		"Clean it up with the gcpemu v0.19.x binary: gcpemu stop, gcpemu prune, gcpemu ca uninstall,\n"+
		"sudo gcpemu loopback uninstall (macOS) and gcpemu dns uninstall, then delete what remains (ADR 0104).\n",
		strings.Join(found, "\n  "))
}

// warnLegacyHost runs the check on this host. A detached Instance's child
// skips it: its parent has already warned on the user's terminal.
func warnLegacyHost(w io.Writer) {
	if os.Getenv("GROUNDFOG_DETACHED") == "1" {
		return
	}
	home, _ := os.UserHomeDir()
	cfg, _ := os.UserConfigDir()
	if home == "" || cfg == "" {
		return
	}
	exists := func(p string) bool { _, err := os.Lstat(p); return err == nil }
	warnLegacy(w, legacyLeftovers(legacyCandidates(runtime.GOOS, home, cfg, os.Getenv), exists))
}
