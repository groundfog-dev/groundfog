package cli

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLegacyCandidates(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	home, cfg := filepath.FromSlash("/home/u"), filepath.FromSlash("/home/u/.config")
	cases := []struct {
		goos string
		env  map[string]string
		want []string
	}{
		{"linux", nil, []string{"/home/u/.local/state/gcpemu", "/home/u/.config/gcpemu", "/sys/class/net/gcpemu-dns*"}},
		{"linux", map[string]string{"XDG_STATE_HOME": "/s"}, []string{"/s/gcpemu", "/home/u/.config/gcpemu", "/sys/class/net/gcpemu-dns*"}},
		{"darwin", nil, []string{"/home/u/.local/state/gcpemu", "/home/u/.config/gcpemu", "/Library/LaunchDaemons/io.github.linuxuser586.gcpemu.loopback.plist"}},
		{"windows", map[string]string{"LOCALAPPDATA": filepath.FromSlash("/l")}, []string{"/l/gcpemu", "/home/u/.config/gcpemu"}},
	}
	for _, c := range cases {
		// Compared in slash form: on a Windows host the joined paths use
		// backslashes while the fixed Linux and macOS paths don't.
		got := legacyCandidates(c.goos, home, cfg, env(c.env))
		for i := range got {
			got[i] = filepath.ToSlash(got[i])
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s %v: got %q, want %q", c.goos, c.env, got, c.want)
		}
	}
}

func TestWarnLegacy(t *testing.T) {
	var b bytes.Buffer
	warnLegacy(&b, nil)
	if b.Len() != 0 {
		t.Fatalf("no leftovers: wrote %q", b.String())
	}
	warnLegacy(&b, []string{"/home/u/.local/state/gcpemu"})
	out := b.String()
	for _, want := range []string{"/home/u/.local/state/gcpemu", "gcpemu stop", "gcpemu ca uninstall", "gcpemu dns uninstall", "ADR 0104"} {
		if !strings.Contains(out, want) {
			t.Errorf("warning lacks %q:\n%s", want, out)
		}
	}
}

func TestLegacyLeftoversGlob(t *testing.T) {
	dir := t.TempDir()
	got := legacyLeftovers([]string{filepath.Join(dir, "missing"), filepath.Join(dir, "*")}, func(p string) bool { return false })
	if len(got) != 0 {
		t.Fatalf("empty dir: got %q", got)
	}
}
