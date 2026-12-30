package gke

import (
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// On a host that enforces AppArmor, a node's containerd confines pods
// with its default profile, cri-containerd.apparmor.d, as on GKE (#1525,
// ADR 0110). Unconfined, a pod's programs fall under the host's own
// per-program profiles: Ubuntu's qpdf profile denied qpdf in a pod its
// file. containerd leaves AppArmor off in a node unless securityfs is
// mounted, /sbin/apparmor_parser exists and the container variable is
// unset; rancher/k3s has no parser, so the gke-node Sidecar agent loads
// the profile itself, from a copy compiled for ABI 3.0 (`just apparmor-profile`).

//go:embed apparmor/cri-containerd.apparmor.d.bin
var criContainerdProfile []byte

const (
	criContainerdProfileName = "cri-containerd.apparmor.d"
	// runcProfileName is the host's profile k3s starts under where the
	// kernel restricts unprivileged unconfined processes. Ubuntu ships it
	// unconfined, and cri-containerd.apparmor.d accepts its signals.
	runcProfileName = "runc"

	securityfsDir  = "/sys/kernel/security"
	apparmorFSDir  = securityfsDir + "/apparmor"
	apparmorParser = "/sbin/apparmor_parser"
)

// parserPlaceholder stands in for apparmor_parser, which containerd
// requires to exist but runs only to load a profile that isn't loaded.
const parserPlaceholder = `#!/bin/sh
echo "apparmor_parser: a placeholder; the gke-node agent loads cri-containerd.apparmor.d itself (groundfog ADR 0110)" >&2
exit 1
`

// appArmorHost is what setting up AppArmor does to the node, apart from
// deciding what to do (startK3s), so that the decision is unit tested.
type appArmorHost interface {
	// enabled reports whether the kernel has AppArmor enabled.
	enabled() bool
	// mountSecurityfs mounts securityfs where AppArmor's isn't there
	// already, and says whether it did.
	mountSecurityfs() (mounted bool, err error)
	unmountSecurityfs() error
	// profiles returns the mode of each loaded profile, by name.
	profiles() (map[string]string, error)
	// load loads a compiled profile, never replacing one of its name: it
	// fails with an error wrapping os.ErrExist when one is loaded.
	load(compiled []byte) error
	// restricted reports kernel.apparmor_restrict_unprivileged_unconfined.
	restricted() bool
	// installParser puts parserPlaceholder at apparmorParser, unless
	// something is there.
	installParser() error
	// start starts cmd; when profile is set, under that profile, from
	// the exec. It fails with an *execAttrError when it couldn't set that,
	// and then hasn't started cmd.
	start(cmd *exec.Cmd, profile string) error
}

// execAttrError is a failure to set the AppArmor exec attribute.
type execAttrError struct {
	profile string
	err     error
}

func (e *execAttrError) Error() string {
	return "starting k3s under " + e.profile + ": " + e.err.Error()
}
func (e *execAttrError) Unwrap() error { return e.err }

// startK3s starts cmd, k3s, so that containerd confines pods with
// cri-containerd.apparmor.d where the kernel has AppArmor enabled. When
// that can't be set up, it starts cmd as before, with its pods
// unconfined, saying why on log, and leaves securityfs unmounted: with it
// mounted, the kubelet would accept AppArmor pods that containerd then
// refuses. Without AppArmor it starts cmd as before and says nothing.
func startK3s(h appArmorHost, cmd *exec.Cmd, log io.Writer) error {
	if !h.enabled() {
		return h.start(cmd, "")
	}
	mounted, err := h.mountSecurityfs()
	if err == nil {
		var profile string
		if profile, err = setUpAppArmor(h); err == nil {
			env := cmd.Env
			// Podman sets it, and containerd then takes AppArmor as off.
			cmd.Env = withoutEnv(env, "container")
			var attrErr *execAttrError
			if err = h.start(cmd, profile); !errors.As(err, &attrErr) {
				return err
			}
			cmd.Env = env
		}
	}
	if mounted {
		if uerr := h.unmountSecurityfs(); uerr != nil {
			err = fmt.Errorf("%w (and unmounting securityfs: %v)", err, uerr)
		}
	}
	fmt.Fprintf(log, "gke-node: pods run unconfined, not under AppArmor profile %s: %v\n", criContainerdProfileName, err)
	return h.start(cmd, "")
}

// setUpAppArmor loads cri-containerd.apparmor.d unless it is loaded,
// never replacing it, since the host's kernel shares it with every
// Instance and any containerd on the host, and installs the placeholder
// parser. It returns the profile k3s must start under: runc where the
// kernel restricts unprivileged unconfined processes, since there a pod
// started from an unconfined k3s gets the stacked label
// cri-containerd.apparmor.d//&unconfined, under which host profiles
// still attach and a pod's processes can't signal each other.
func setUpAppArmor(h appArmorHost) (string, error) {
	loaded, err := h.profiles()
	if err != nil {
		return "", err
	}
	var profile string
	if h.restricted() {
		if mode, ok := loaded[runcProfileName]; !ok || mode != "unconfined" {
			return "", fmt.Errorf("kernel.apparmor_restrict_unprivileged_unconfined is 1, and the host has no unconfined %s profile loaded to start k3s under", runcProfileName)
		}
		profile = runcProfileName
	}
	if _, ok := loaded[criContainerdProfileName]; !ok {
		// Another node can load it meanwhile: then it is reused too.
		if err := h.load(criContainerdProfile); err != nil && !errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("loading %s: %w", criContainerdProfileName, err)
		}
		if loaded, err = h.profiles(); err != nil {
			return "", err
		}
		if _, ok := loaded[criContainerdProfileName]; !ok {
			return "", fmt.Errorf("%s isn't loaded after loading it", criContainerdProfileName)
		}
	}
	if err := h.installParser(); err != nil {
		return "", fmt.Errorf("installing a placeholder %s: %w", apparmorParser, err)
	}
	return profile, nil
}

// withoutEnv returns env without the variable name.
func withoutEnv(env []string, name string) []string {
	var out []string
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); k != name {
			out = append(out, kv)
		}
	}
	return out
}

// parseAppArmorProfiles parses securityfs's profiles file: a line per
// profile, "NAME (MODE)".
func parseAppArmorProfiles(b []byte) map[string]string {
	out := map[string]string{}
	for line := range strings.Lines(string(b)) {
		line = strings.TrimSpace(line)
		i := strings.LastIndex(line, " (")
		if i <= 0 || !strings.HasSuffix(line, ")") {
			continue
		}
		out[line[:i]] = line[i+2 : len(line)-1]
	}
	return out
}

// nodeAppArmor is appArmorHost in a node container.
type nodeAppArmor struct{}

func (nodeAppArmor) enabled() bool {
	b, err := os.ReadFile("/sys/module/apparmor/parameters/enabled")
	return err == nil && strings.TrimSpace(string(b)) == "Y"
}

func (nodeAppArmor) mountSecurityfs() (bool, error) {
	if _, err := os.Stat(apparmorFSDir); err == nil {
		return false, nil
	}
	if out, err := exec.Command("mount", "-t", "securityfs", "securityfs", securityfsDir).CombinedOutput(); err != nil {
		return false, fmt.Errorf("mounting securityfs: %v: %s", err, strings.TrimSpace(string(out)))
	}
	if _, err := os.Stat(apparmorFSDir); err != nil {
		return true, err
	}
	return true, nil
}

func (nodeAppArmor) unmountSecurityfs() error {
	if out, err := exec.Command("umount", securityfsDir).CombinedOutput(); err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (nodeAppArmor) profiles() (map[string]string, error) {
	b, err := os.ReadFile(apparmorFSDir + "/profiles")
	if err != nil {
		return nil, err
	}
	return parseAppArmorProfiles(b), nil
}

// load writes compiled to .load in a single write, which is how the
// kernel takes a policy. Unlike .replace, .load refuses a profile that is
// loaded already (EEXIST), so two nodes starting at once never replace
// each other's.
func (nodeAppArmor) load(compiled []byte) error {
	f, err := os.OpenFile(apparmorFSDir+"/.load", os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	return writeOnce(f, compiled)
}

func (nodeAppArmor) restricted() bool {
	b, err := os.ReadFile("/proc/sys/kernel/apparmor_restrict_unprivileged_unconfined")
	return err == nil && strings.TrimSpace(string(b)) == "1"
}

func (nodeAppArmor) installParser() error {
	if _, err := os.Lstat(apparmorParser); err == nil {
		return nil
	}
	if err := os.MkdirAll("/sbin", 0o755); err != nil {
		return err
	}
	return os.WriteFile(apparmorParser, []byte(parserPlaceholder), 0o755)
}

// start sets the exec attribute on a thread of its own, which the child
// forked from it inherits and its exec of k3s consumes. The thread stays
// locked, so it ends with its goroutine and no other exec inherits it.
// So cmd must not set SysProcAttr.Pdeathsig, which the end of the thread
// that forked it delivers.
func (nodeAppArmor) start(cmd *exec.Cmd, profile string) error {
	if profile == "" {
		return cmd.Start()
	}
	errc := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		if err := setExecAttr(profile); err != nil {
			errc <- &execAttrError{profile, err}
			return
		}
		errc <- cmd.Start()
	}()
	return <-errc
}

// setExecAttr asks for profile on this thread's next exec: through the
// AppArmor attribute directory (Linux 5.1 on), or the shared one.
func setExecAttr(profile string) error {
	err := os.WriteFile("/proc/thread-self/attr/apparmor/exec", []byte("exec "+profile), 0)
	if errors.Is(err, os.ErrNotExist) {
		err = os.WriteFile("/proc/thread-self/attr/exec", []byte("exec "+profile), 0)
	}
	return err
}
