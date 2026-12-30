package gke

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// fakeAppArmor is a node's AppArmor, for startK3s.
type fakeAppArmor struct {
	off          bool              // the kernel has AppArmor disabled
	mountedFS    bool              // securityfs is mounted
	loaded       map[string]string // the kernel's profiles and their modes
	restrict     bool              // kernel.apparmor_restrict_unprivileged_unconfined=1
	refuseLoad   bool              // the kernel refuses the profile
	refuseAttr   bool              // the exec attribute can't be written
	failMount    bool              // securityfs can't be mounted
	failProfiles bool              // the profiles file can't be read
	failParser   bool              // the placeholder can't be written
	loadVanishes bool              // a load succeeds, yet the profile isn't listed
	raced        bool              // another node loads the profile first
	parser       bool              // the placeholder parser is installed
	loads        int
	startProfile []string // the profile of each start
	startEnv     [][]string
}

func (f *fakeAppArmor) enabled() bool { return !f.off }

func (f *fakeAppArmor) mountSecurityfs() (bool, error) {
	if f.mountedFS {
		return false, nil
	}
	if f.failMount {
		return false, errors.New("mount: permission denied")
	}
	f.mountedFS = true
	return true, nil
}

func (f *fakeAppArmor) unmountSecurityfs() error { f.mountedFS = false; return nil }

func (f *fakeAppArmor) profiles() (map[string]string, error) {
	if !f.mountedFS || f.failProfiles {
		return nil, errors.New("profiles: no such file")
	}
	return maps.Clone(f.loaded), nil
}

func (f *fakeAppArmor) load(compiled []byte) error {
	f.loads++
	if f.refuseLoad {
		return errors.New("invalid argument")
	}
	if !bytes.Equal(compiled, criContainerdProfile) {
		return errors.New("not the embedded profile")
	}
	if f.loaded == nil {
		f.loaded = map[string]string{}
	}
	if f.loadVanishes {
		return nil
	}
	f.loaded[criContainerdProfileName] = "enforce"
	if f.raced {
		return fmt.Errorf("write: %w", os.ErrExist)
	}
	return nil
}

func (f *fakeAppArmor) restricted() bool { return f.restrict }
func (f *fakeAppArmor) installParser() error {
	if f.failParser {
		return errors.New("read-only file system")
	}
	f.parser = true
	return nil
}

func (f *fakeAppArmor) start(cmd *exec.Cmd, profile string) error {
	if profile != "" && f.refuseAttr {
		return &execAttrError{profile, errors.New("permission denied")}
	}
	f.startProfile = append(f.startProfile, profile)
	f.startEnv = append(f.startEnv, cmd.Env)
	return nil
}

// runStartK3s runs startK3s on f with env, failing unless k3s started
// exactly once, and returns its log.
func runStartK3s(t *testing.T, f *fakeAppArmor, env ...string) string {
	t.Helper()
	cmd := exec.Command("/bin/k3s", "agent")
	cmd.Env = env
	var log strings.Builder
	if err := startK3s(f, cmd, &log); err != nil {
		t.Fatalf("startK3s: %v", err)
	}
	if len(f.startProfile) != 1 {
		t.Fatalf("k3s started %d times, want once", len(f.startProfile))
	}
	return log.String()
}

// wantUnconfined checks that k3s started as before #1525: under no
// profile, with its environment, securityfs unmounted, and one warning
// saying why.
func wantUnconfined(t *testing.T, f *fakeAppArmor, log, why string, env []string) {
	t.Helper()
	if f.startProfile[0] != "" {
		t.Errorf("k3s started under %q, want no profile", f.startProfile[0])
	}
	if !slices.Equal(f.startEnv[0], env) {
		t.Errorf("k3s env = %q, want %q", f.startEnv[0], env)
	}
	if f.mountedFS {
		t.Error("securityfs left mounted")
	}
	if strings.Count(log, "\n") != 1 || !strings.Contains(log, "pods run unconfined") || !strings.Contains(log, why) {
		t.Errorf("log = %q, want one warning saying %q", log, why)
	}
}

// #1525: a host without AppArmor starts k3s as before and logs nothing.
func TestAppArmorOff(t *testing.T) {
	f := &fakeAppArmor{off: true}
	env := []string{"PATH=/bin", "container=podman"}
	if log := runStartK3s(t, f, env...); log != "" {
		t.Errorf("log = %q, want nothing", log)
	}
	if f.startProfile[0] != "" || !slices.Equal(f.startEnv[0], env) || f.mountedFS || f.loads != 0 || f.parser {
		t.Errorf("AppArmor off changed the node: %+v", f)
	}
}

// ADR 0110: the profile is loaded when missing, and k3s starts with
// securityfs mounted and the placeholder parser installed.
func TestAppArmorLoadsProfile(t *testing.T) {
	f := &fakeAppArmor{}
	if log := runStartK3s(t, f, "PATH=/bin"); log != "" {
		t.Errorf("log = %q", log)
	}
	if f.loads != 1 || f.loaded[criContainerdProfileName] != "enforce" {
		t.Errorf("loads = %d, profiles %v", f.loads, f.loaded)
	}
	if !f.mountedFS || !f.parser || f.startProfile[0] != "" {
		t.Errorf("mounted %v, parser %v, k3s under %q; want mounted, parser, no profile", f.mountedFS, f.parser, f.startProfile[0])
	}
}

// ADR 0110: a loaded profile is reused, never replaced.
func TestAppArmorReusesLoadedProfile(t *testing.T) {
	f := &fakeAppArmor{loaded: map[string]string{criContainerdProfileName: "enforce"}}
	runStartK3s(t, f, "PATH=/bin")
	if f.loads != 0 {
		t.Errorf("replaced a loaded profile (%d loads)", f.loads)
	}
	if !f.mountedFS || !f.parser {
		t.Errorf("mounted %v, parser %v", f.mountedFS, f.parser)
	}
}

// A refused profile leaves the node as before.
func TestAppArmorLoadRefused(t *testing.T) {
	f := &fakeAppArmor{refuseLoad: true}
	env := []string{"PATH=/bin", "container=podman"}
	log := runStartK3s(t, f, env...)
	wantUnconfined(t, f, log, "invalid argument", env)
}

// Each other failure leaves the node as before too.
func TestAppArmorSetupFails(t *testing.T) {
	for name, c := range map[string]struct {
		f   *fakeAppArmor
		why string
	}{
		"mount":      {&fakeAppArmor{failMount: true}, "mount: permission denied"},
		"profiles":   {&fakeAppArmor{failProfiles: true}, "profiles: no such file"},
		"parser":     {&fakeAppArmor{failParser: true}, "read-only file system"},
		"not listed": {&fakeAppArmor{loadVanishes: true}, "isn't loaded after loading it"},
	} {
		t.Run(name, func(t *testing.T) {
			env := []string{"PATH=/bin", "container=podman"}
			log := runStartK3s(t, c.f, env...)
			wantUnconfined(t, c.f, log, c.why, env)
		})
	}
}

// A node that loses the race to load the profile reuses the winner's.
func TestAppArmorLoadRaced(t *testing.T) {
	f := &fakeAppArmor{raced: true}
	if log := runStartK3s(t, f, "PATH=/bin"); log != "" {
		t.Errorf("log = %q", log)
	}
	if !f.mountedFS || !f.parser {
		t.Errorf("mounted %v, parser %v", f.mountedFS, f.parser)
	}
}

// Podman sets container, and containerd then ignores AppArmor.
func TestAppArmorDropsContainerEnv(t *testing.T) {
	f := &fakeAppArmor{}
	runStartK3s(t, f, "PATH=/bin", "container=podman", "containerish=1")
	if want := []string{"PATH=/bin", "containerish=1"}; !slices.Equal(f.startEnv[0], want) {
		t.Errorf("k3s env = %q, want %q", f.startEnv[0], want)
	}
}

// Where the kernel restricts unprivileged unconfined processes, k3s
// starts under the host's runc profile.
func TestAppArmorRestrictedUnderRunc(t *testing.T) {
	f := &fakeAppArmor{restrict: true, loaded: map[string]string{runcProfileName: "unconfined"}}
	runStartK3s(t, f, "PATH=/bin")
	if f.startProfile[0] != runcProfileName || !f.mountedFS || f.loaded[criContainerdProfileName] == "" {
		t.Errorf("k3s under %q, mounted %v, profiles %v", f.startProfile[0], f.mountedFS, f.loaded)
	}
}

// Restricted without an unconfined runc profile, k3s starts as before,
// and nothing is loaded into the host's kernel.
func TestAppArmorRestrictedWithoutRunc(t *testing.T) {
	for name, loaded := range map[string]map[string]string{
		"none":     {},
		"enforced": {runcProfileName: "enforce"},
	} {
		t.Run(name, func(t *testing.T) {
			f := &fakeAppArmor{restrict: true, loaded: loaded}
			env := []string{"PATH=/bin", "container=podman"}
			log := runStartK3s(t, f, env...)
			wantUnconfined(t, f, log, "no unconfined runc profile", env)
			if f.loads != 0 {
				t.Errorf("loaded %d profiles", f.loads)
			}
		})
	}
}

// An exec attribute that can't be written leaves the node as before.
func TestAppArmorExecAttrRefused(t *testing.T) {
	f := &fakeAppArmor{restrict: true, refuseAttr: true, loaded: map[string]string{runcProfileName: "unconfined"}}
	env := []string{"PATH=/bin", "container=podman"}
	log := runStartK3s(t, f, env...)
	wantUnconfined(t, f, log, "permission denied", env)
}

// securityfs mounted before the Sidecar agent (by the runtime) stays
// mounted when setup fails: the agent unmounts only its own mount.
func TestAppArmorKeepsRuntimeSecurityfs(t *testing.T) {
	f := &fakeAppArmor{mountedFS: true, refuseLoad: true}
	runStartK3s(t, f, "PATH=/bin")
	if !f.mountedFS {
		t.Error("unmounted securityfs the agent didn't mount")
	}
}

func TestParseAppArmorProfiles(t *testing.T) {
	got := parseAppArmorProfiles([]byte("docker-default (enforce)\nrunc (unconfined)\n/usr/bin/man//man_groff (enforce)\ncri-containerd.apparmor.d (enforce)\n\n"))
	want := map[string]string{"docker-default": "enforce", "runc": "unconfined", "/usr/bin/man//man_groff": "enforce", "cri-containerd.apparmor.d": "enforce"}
	if !maps.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// The embedded profile is the compiled copy, not its source.
func TestEmbeddedAppArmorProfile(t *testing.T) {
	if len(criContainerdProfile) < 1000 || bytes.Contains(criContainerdProfile, []byte("Licensed under")) ||
		!bytes.Contains(criContainerdProfile, []byte(criContainerdProfileName)) {
		t.Errorf("embedded profile (%d bytes) isn't the compiled %s", len(criContainerdProfile), criContainerdProfileName)
	}
}
