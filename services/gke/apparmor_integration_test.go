package gke_test

import (
	"context"
	"os"
	goruntime "runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"groundfog.dev/emutest"
	"groundfog.dev/internal/runtime"
)

// criProfile is criContainerdProfileName (package gke): the profile containerd confines pods with on GKE, and in
// an emulated node on a host that enforces AppArmor (FR-GKE-022).
const criProfile = "cri-containerd.apparmor.d"

// appArmorScript reports a pod's AppArmor label, then whether the host's
// qpdf profile confines a program at /usr/bin/qpdf (#1525: it denied
// qpdf a file in /pdfs), networking (a build of the profile for the
// wrong ABI denied pods all of it) and a signal between the pod's own
// processes. busybox, copied to /usr/bin/qpdf, runs as cat. It then waits
// for SIGTERM, so that deleting the pod takes its grace period unless
// the signal reaches it.
const appArmorScript = `mkdir -p /pdfs /usr/bin; echo content > /pdfs/x.pdf; cp /bin/busybox /usr/bin/qpdf
r="R label=[$(cat /proc/self/attr/current)]"
if (exec -a cat /usr/bin/qpdf /pdfs/x.pdf) >/dev/null 2>&1; then r="$r qpdf=ok"; else r="$r qpdf=denied"; fi
if wget -q -O /dev/null --header 'Metadata-Flavor: Google' http://169.254.169.254/computeMetadata/v1/; then r="$r net=ok"; else r="$r net=failed"; fi
sleep 60 & if kill $!; then r="$r signal=ok"; else r="$r signal=denied"; fi
echo "$r"
trap 'exit 0' TERM
while :; do sleep 1; done`

// appArmorPod is a pod that runs appArmorScript, with securityContext
// sc on the pod and csc on its container.
func appArmorPod(name string, sc, csc map[string]any) map[string]any {
	return map[string]any{
		"apiVersion": "v1", "kind": "Pod",
		"metadata": map[string]any{"name": name, "namespace": "default"},
		"spec": map[string]any{
			"terminationGracePeriodSeconds": 60,
			"securityContext":               sc,
			"containers": []map[string]any{{
				"name": "c", "image": testImage, "imagePullPolicy": "IfNotPresent",
				"command":         []string{"sh", "-c", appArmorScript},
				"securityContext": csc,
			}},
		},
	}
}

// hostAppArmorState returns the host's AppArmor state, as a node container sees
// it: whether the kernel has AppArmor enabled and, then, its loaded
// profiles' policy directories (NAME.ID, the ID new when a profile is
// replaced), which the node agent's securityfs mount shows.
func hostAppArmorState(t *testing.T, inst *emutest.Instance) (bool, []string) {
	t.Helper()
	if strings.TrimSpace(nodeExec(t, inst, "cat", "/sys/module/apparmor/parameters/enabled")) != "Y" {
		return false, nil
	}
	return true, strings.Fields(nodeExec(t, inst, "ls", "/sys/kernel/security/apparmor/policy/profiles"))
}

// profileDir returns the policy directory of profile in dirs, or "".
func profileDir(dirs []string, profile string) string {
	for _, d := range dirs {
		if strings.HasPrefix(d, profile+".") {
			return d
		}
	}
	return ""
}

// podExec runs cmd in pod's container as kubectl exec does, through the
// CRI of the node that runs it, and returns its output and exit code.
func podExec(t *testing.T, inst *emutest.Instance, pod string, cmd ...string) (string, int) {
	t.Helper()
	ctx := context.Background()
	rt, err := inst.Internal().Env.Containers.Runtime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := rt.ListContainers(ctx, map[string]string{runtime.LabelInstance: rt.InstanceID, runtime.LabelService: "gke", runtime.LabelRole: "node"})
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	for _, c := range cs {
		res, err := rt.Exec(ctx, c.ID, []string{"crictl", "ps", "-q", "--label", "io.kubernetes.pod.name=" + pod}, nil)
		if err != nil {
			t.Fatal(err)
		}
		seen = append(seen, string(res.Stdout)+string(res.Stderr))
		if id := strings.TrimSpace(string(res.Stdout)); id != "" {
			res, err := rt.Exec(ctx, c.ID, append([]string{"crictl", "exec", id}, cmd...), nil)
			if err != nil {
				t.Fatal(err)
			}
			return string(res.Stdout) + string(res.Stderr), res.ExitCode
		}
	}
	t.Fatalf("no node runs pod %s: crictl ps said %q", pod, seen)
	return "", 0
}

// testAppArmor: FR-GKE-022, ADR 0110. On a host that enforces AppArmor,
// pods run under containerd's profile, as on GKE, unless privileged or
// Unconfined. On a GitHub runner it must: Ubuntu's runners enforce
// AppArmor and load its qpdf profile, so the test fails there rather
// than skip. It returns the profile's policy directory, or "" when it
// skipped.
func testAppArmor(t *testing.T, e *env) string {
	ci := os.Getenv("GITHUB_ACTIONS") == "true" && goruntime.GOOS == "linux"
	on, dirs := hostAppArmorState(t, e.inst)
	switch {
	case !on && ci:
		t.Fatal("the runner's kernel has AppArmor disabled; this job tests GKE nodes' AppArmor (FR-GKE-022)")
	case !on:
		t.Skip("the host's kernel has AppArmor disabled")
	}
	qpdf := profileDir(dirs, "qpdf") != ""
	if !qpdf && ci {
		t.Fatal("the runner has no qpdf profile loaded, which this test needs (#1525)")
	}
	loaded := profileDir(dirs, criProfile)
	if loaded == "" {
		t.Errorf("%s isn't loaded; policy directories: %q", criProfile, dirs)
	}

	pods := map[string]map[string]any{
		"aa-plain":      appArmorPod("aa-plain", nil, nil),
		"aa-rtdefault":  appArmorPod("aa-rtdefault", map[string]any{"appArmorProfile": map[string]any{"type": "RuntimeDefault"}}, nil),
		"aa-unconfined": appArmorPod("aa-unconfined", map[string]any{"appArmorProfile": map[string]any{"type": "Unconfined"}}, nil),
		"aa-privileged": appArmorPod("aa-privileged", nil, map[string]any{"privileged": true}),
	}
	for _, p := range pods {
		e.mustKube("POST", "/api/v1/namespaces/default/pods", p, nil)
	}
	report := map[string]string{}
	// RuntimeDefault last: when AppArmor is off, it never starts.
	for _, name := range []string{"aa-plain", "aa-unconfined", "aa-privileged", "aa-rtdefault"} {
		eventually(t, 90*time.Second, name+" reports", func() bool {
			_, b := e.kube("GET", "/api/v1/namespaces/default/pods/"+name+"/log", "", nil, nil)
			if i := strings.Index(b, "R label="); i >= 0 {
				report[name] = strings.TrimSpace(b[i:])
				t.Logf("%s: %s", name, report[name])
				return true
			}
			return false
		})
	}
	// The whole label: the stacked cri-containerd.apparmor.d//&unconfined
	// also ends in (enforce).
	confined := "R label=[" + criProfile + " (enforce)]"
	for _, name := range []string{"aa-plain", "aa-rtdefault"} {
		want := confined
		if qpdf {
			want += " qpdf=ok"
		}
		if r := report[name]; !strings.HasPrefix(r, want+" ") {
			t.Errorf("%s: %q, want it to start %q", name, r, want)
		}
	}
	if r := report["aa-plain"]; !strings.HasSuffix(r, " net=ok signal=ok") {
		t.Errorf("aa-plain: %q, want net=ok signal=ok", r)
	}
	// Not confined: the host's profiles still attach in them, a known
	// difference from GKE (SRS 10.3).
	for _, name := range []string{"aa-unconfined", "aa-privileged"} {
		r := report[name]
		if !strings.HasPrefix(r, "R label=[unconfined] ") && !strings.HasPrefix(r, "R label=[runc (unconfined)] ") {
			t.Errorf("%s: %q, want label unconfined or runc (unconfined)", name, r)
		}
	}

	if out, code := podExec(t, e.inst, "aa-plain", "cat", "/proc/self/attr/current"); code != 0 || strings.TrimSpace(out) != criProfile+" (enforce)" {
		t.Errorf("exec in aa-plain: %d %q", code, out)
	}
	// Deleting a confined pod stops it at once: the SIGTERM reaches it.
	start := time.Now()
	e.mustKube("DELETE", "/api/v1/namespaces/default/pods/aa-plain", nil, nil)
	eventually(t, 90*time.Second, "aa-plain deleted", func() bool {
		code, _ := e.kube("GET", "/api/v1/namespaces/default/pods/aa-plain", "", nil, nil)
		return code == 404
	})
	if took := time.Since(start); took > 30*time.Second {
		t.Errorf("deleting aa-plain took %v: SIGTERM didn't stop it", took)
	}
	for name := range pods {
		e.kube("DELETE", "/api/v1/namespaces/default/pods/"+name+"?gracePeriodSeconds=0", "", nil, nil)
	}

	return loaded
}

// checkAppArmorKept: ADR 0110. The profile a node loaded (its policy
// directory, from testAppArmor) is never replaced by a node started
// later, and never unloaded with its cluster.
func checkAppArmorKept(t *testing.T, inst *emutest.Instance, dir, after string) {
	t.Helper()
	if dir == "" {
		return
	}
	if _, now := hostAppArmorState(t, inst); !slices.Contains(now, dir) {
		t.Errorf("%s: %s is gone; policy directories now %q", after, dir, now)
	}
}
