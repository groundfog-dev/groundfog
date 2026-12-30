package gke

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/container/apiv1/containerpb"

	"groundfog.dev/internal/clock"
	"groundfog.dev/internal/emu"
	"groundfog.dev/internal/store"
)

// TestScalePodRequests is the size FR-GKE-015's node provisioning gives a
// pending Pod: its CPU and memory as the scheduler counts them, as the
// Workload restrictions count them (FR-GKE-016), plus its overhead. A
// sidecar started before an init container runs alongside it; one started
// after does not.
func TestScalePodRequests(t *testing.T) {
	for _, tc := range []struct {
		name string
		spec string
		want res
	}{
		{"containers", `{"containers":[{"resources":{"requests":{"cpu":"200m","memory":"128Mi"}}},{"resources":{"requests":{"cpu":"300m","memory":"64Mi"}}}]}`,
			res{cpu: 500, mem: 192 << 20, pods: 1}},
		{"no requests", `{"containers":[{"resources":{}}]}`, res{pods: 1}},
		{"init container larger", `{"initContainers":[{"resources":{"requests":{"cpu":"1","memory":"1Gi"}}}],
			"containers":[{"resources":{"requests":{"cpu":"200m","memory":"128Mi"}}}]}`,
			res{cpu: 1000, mem: 1 << 30, pods: 1}},
		{"sidecar before init container", `{"initContainers":[
				{"restartPolicy":"Always","resources":{"requests":{"cpu":"500m","memory":"256Mi"}}},
				{"resources":{"requests":{"cpu":"1","memory":"1Gi"}}}],
			"containers":[{"resources":{"requests":{"cpu":"200m","memory":"128Mi"}}}]}`,
			res{cpu: 1500, mem: 1280 << 20, pods: 1}},
		{"sidecar after init container", `{"initContainers":[
				{"resources":{"requests":{"cpu":"1","memory":"1Gi"}}},
				{"restartPolicy":"Always","resources":{"requests":{"cpu":"500m","memory":"256Mi"}}}],
			"containers":[{"resources":{"requests":{"cpu":"200m","memory":"128Mi"}}}]}`,
			res{cpu: 1000, mem: 1 << 30, pods: 1}},
		{"sidecars outgrowing init container", `{"initContainers":[
				{"resources":{"requests":{"cpu":"1","memory":"1Gi"}}},
				{"restartPolicy":"Always","resources":{"requests":{"cpu":"900m","memory":"1Gi"}}}],
			"containers":[{"resources":{"requests":{"cpu":"200m","memory":"128Mi"}}}]}`,
			res{cpu: 1100, mem: 1152 << 20, pods: 1}},
		{"sidecars between init containers", `{"initContainers":[
				{"restartPolicy":"Always","resources":{"requests":{"cpu":"100m","memory":"64Mi"}}},
				{"resources":{"requests":{"cpu":"1","memory":"512Mi"}}},
				{"restartPolicy":"Always","resources":{"requests":{"cpu":"200m","memory":"128Mi"}}},
				{"resources":{"requests":{"cpu":"800m","memory":"1Gi"}}}],
			"containers":[{"resources":{"requests":{"cpu":"100m","memory":"64Mi"}}}]}`,
			res{cpu: 1100, mem: 1216 << 20, pods: 1}},
		{"overhead", `{"initContainers":[
				{"restartPolicy":"Always","resources":{"requests":{"cpu":"500m","memory":"256Mi"}}},
				{"resources":{"requests":{"cpu":"1","memory":"1Gi"}}}],
			"containers":[{"resources":{"requests":{"cpu":"200m","memory":"128Mi"}}}],
			"overhead":{"cpu":"250m","memory":"120Mi"}}`,
			res{cpu: 1750, mem: 1400 << 20, pods: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var p scalePod
			if err := json.Unmarshal([]byte(`{"spec":`+tc.spec+`}`), &p); err != nil {
				t.Fatal(err)
			}
			if got := p.requests(); got != tc.want {
				t.Errorf("requests() = %+v; want %+v", got, tc.want)
			}
		})
	}
}

// TestNewNodeLabels is FR-GKE-015: the node Autopilot plans for a Pending
// pod gets the compute class and Spot the pod asks for through its node
// selector or a term of its required node affinity, and is planned only
// when the pod would schedule onto it, so that no node is added in a loop.
func TestNewNodeLabels(t *testing.T) {
	const cc, spot = computeClassLabel, spotLabel
	affinity := func(terms ...string) string {
		return `"affinity":{"nodeAffinity":{"requiredDuringSchedulingIgnoredDuringExecution":{"nodeSelectorTerms":[` + strings.Join(terms, ",") + `]}}}`
	}
	term := func(exprs ...string) string { return `{"matchExpressions":[` + strings.Join(exprs, ",") + `]}` }
	expr := func(key, op string, values ...string) string {
		v, _ := json.Marshal(values)
		return `{"key":"` + key + `","operator":"` + op + `","values":` + string(v) + `}`
	}
	tests := []struct {
		name, spec string
		// class and spot are the labels of the planned node; ok is
		// whether one is planned.
		class, spot string
		ok          bool
	}{
		{"none", `{}`, "", "", true},
		{"selector", `{"nodeSelector":{"` + cc + `":"Scale-Out","` + spot + `":"true"}}`, "Scale-Out", "true", true},
		{"affinity compute class", `{` + affinity(term(expr(cc, "In", "Scale-Out"))) + `}`, "Scale-Out", "", true},
		{"affinity Spot", `{` + affinity(term(expr(spot, "In", "true"))) + `}`, "", "true", true},
		{"affinity both", `{` + affinity(term(expr(cc, "In", "Balanced"), expr(spot, "In", "true"))) + `}`, "Balanced", "true", true},
		{"several values", `{` + affinity(term(expr(cc, "In", "Scale-Out", "Balanced"))) + `}`, "Scale-Out", "", true},
		{"several terms", `{` + affinity(term(expr(cc, "In", "Scale-Out")), term(expr(spot, "In", "true"))) + `}`, "Scale-Out", "", true},
		{"selector with affinity", `{"nodeSelector":{"` + cc + `":"Scale-Out"},` + affinity(term(expr(spot, "In", "true"))) + `}`, "Scale-Out", "true", true},
		{"NotIn", `{` + affinity(term(expr(cc, "NotIn", "Scale-Out"))) + `}`, "", "", true},
		{"Spot NotIn", `{` + affinity(term(expr(spot, "NotIn", "true"))) + `}`, "", "", true},
		{"Spot false", `{` + affinity(term(expr(spot, "In", "false"))) + `}`, "", "", false},
		{"selector and affinity disagree", `{"nodeSelector":{"` + cc + `":"Balanced"},` + affinity(term(expr(cc, "In", "Scale-Out"))) + `}`, "", "", false},
		{"Exists", `{` + affinity(term(expr(cc, "Exists"))) + `}`, "", "", false},
		{"empty term", `{` + affinity(term()) + `}`, "", "", false},
	}
	c := &containerpb.Cluster{Id: "c1", Autopilot: &containerpb.Autopilot{Enabled: true}}
	np := &containerpb.NodePool{Name: defaultPoolName, Locations: []string{"us-central1-a"}, Config: &containerpb.NodeConfig{}}
	a := &autoscaler{s: &Service{env: &emu.Env{IDs: emu.NewIDs(true)}}}
	capOf := func(nodeRecord) res { return res{cpu: 4000, mem: 16 << 30, pods: 32} }
	labelsOf := func(n nodeRecord) map[string]string {
		m := map[string]string{}
		for _, l := range nodeLabels(c, np, n) {
			k, v, _ := strings.Cut(l, "=")
			m[k] = v
		}
		return m
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var p scalePod
			if err := json.Unmarshal([]byte(`{"spec":`+tt.spec+`}`), &p); err != nil {
				t.Fatal(err)
			}
			n, zones := a.newNode(c, np, &p, res{cpu: 100, mem: 64 << 20, pods: 1}, map[string]int{}, capOf, labelsOf)
			if ok := len(zones) > 0; ok != tt.ok {
				t.Fatalf("newNode planned a node: %v; want %v", ok, tt.ok)
			}
			if !tt.ok {
				return
			}
			l := labelsOf(n)
			if l[cc] != tt.class || l[spot] != tt.spot {
				t.Errorf("node labels %s=%q, %s=%q; want %q, %q", cc, l[cc], spot, l[spot], tt.class, tt.spot)
			}
			if prov := l["cloud.google.com/gke-provisioning"]; (prov == "spot") != (tt.spot == "true") {
				t.Errorf("gke-provisioning=%q with Spot %q", prov, tt.spot)
			}
		})
	}
}

// TestNewNodeZone is FR-GKE-015: the node Autopilot plans for a Pending
// pod is in a zone its node selector and required node affinity accept,
// the one with fewest nodes, and zones are those it could be planned in,
// which FailedScaleUp names. A pod accepting none of the cluster's zones
// gets no node.
func TestNewNodeZone(t *testing.T) {
	const zl, cc = "topology.kubernetes.io/zone", computeClassLabel
	affinity := func(terms ...string) string {
		return `"affinity":{"nodeAffinity":{"requiredDuringSchedulingIgnoredDuringExecution":{"nodeSelectorTerms":[` + strings.Join(terms, ",") + `]}}}`
	}
	term := func(exprs ...string) string { return `{"matchExpressions":[` + strings.Join(exprs, ",") + `]}` }
	expr := func(key, op string, values ...string) string {
		v, _ := json.Marshal(values)
		return `{"key":"` + key + `","operator":"` + op + `","values":` + string(v) + `}`
	}
	const za, zb, zc = "us-central1-a", "us-central1-b", "us-central1-c"
	tests := []struct {
		name, spec string
		// zone is the planned node's zone, and zones the zones a node
		// could be planned in; none when zones is empty.
		zone  string
		zones []string
	}{
		{"none", `{}`, za, []string{za, zb, zc}},
		{"selector", `{"nodeSelector":{"` + zl + `":"` + zc + `"}}`, zc, []string{zc}},
		{"affinity", `{` + affinity(term(expr(zl, "In", zc))) + `}`, zc, []string{zc}},
		{"affinity several zones", `{` + affinity(term(expr(zl, "In", zc, zb))) + `}`, zb, []string{zb, zc}},
		{"affinity NotIn", `{` + affinity(term(expr(zl, "NotIn", za))) + `}`, zb, []string{zb, zc}},
		{"affinity several terms", `{` + affinity(term(expr(zl, "In", zc)), term(expr(zl, "In", zb), expr(cc, "In", "Scale-Out"))) + `}`, zb, []string{zb, zc}},
		{"zone outside the cluster", `{` + affinity(term(expr(zl, "In", "us-east1-b"))) + `}`, "", nil},
		{"selector outside the cluster", `{"nodeSelector":{"` + zl + `":"us-east1-b"}}`, "", nil},
		{"selector and affinity disagree", `{"nodeSelector":{"` + zl + `":"` + za + `"},` + affinity(term(expr(zl, "In", zc))) + `}`, "", nil},
	}
	c := &containerpb.Cluster{Id: "c1", Autopilot: &containerpb.Autopilot{Enabled: true}}
	np := &containerpb.NodePool{Name: defaultPoolName, Locations: []string{za, zb, zc}, Config: &containerpb.NodeConfig{}}
	a := &autoscaler{s: &Service{env: &emu.Env{IDs: emu.NewIDs(true)}}}
	capOf := func(nodeRecord) res { return res{cpu: 4000, mem: 16 << 30, pods: 32} }
	labelsOf := func(n nodeRecord) map[string]string {
		m := map[string]string{}
		for _, l := range nodeLabels(c, np, n) {
			k, v, _ := strings.Cut(l, "=")
			m[k] = v
		}
		return m
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var p scalePod
			if err := json.Unmarshal([]byte(`{"spec":`+tt.spec+`}`), &p); err != nil {
				t.Fatal(err)
			}
			perZone := map[string]int{za: 1, zb: 2, zc: 3}
			n, zones := a.newNode(c, np, &p, res{cpu: 100, mem: 64 << 20, pods: 1}, perZone, capOf, labelsOf)
			if !slices.Equal(zones, tt.zones) {
				t.Fatalf("zones %v; want %v", zones, tt.zones)
			}
			if len(zones) > 0 && n.Zone != tt.zone {
				t.Errorf("node in %s; want %s", n.Zone, tt.zone)
			}
		})
	}
}

// scaleFixture runs an Autopilot cluster's autoscaler against a fake API
// server, on a clock the test moves. No container runtime is configured:
// a removed node only leaves the cluster's record, and an added one fails
// to start and is removed at once, after its TriggeredScaleUp event.
type scaleFixture struct {
	t    *testing.T
	a    *autoscaler
	k    *fakeKube
	clk  *clock.Offset
	logs *syncBuffer
}

func newScaleFixture(t *testing.T, nodes ...string) *scaleFixture {
	t.Helper()
	s := newUnitService(t)
	f := &scaleFixture{t: t, clk: clock.NewOffset(clock.Real{}), logs: &syncBuffer{}}
	s.env.Clock, s.env.Log = f.clk, slog.New(slog.NewTextHandler(f.logs, nil))
	rec := &clusterRecord{Int: clusterInternal{Project: "p", Location: "us-central1", Name: "ap"}}
	for _, n := range nodes {
		rec.Int.Nodes = append(rec.Int.Nodes, nodeRecord{Name: n, Pool: defaultPoolName, Zone: "us-central1-a", MachineType: autopilotShapes[0].Name})
	}
	rec.setCluster(&containerpb.Cluster{Name: "ap", Id: "id1", Location: "us-central1", Status: containerpb.Cluster_RUNNING,
		Autopilot: &containerpb.Autopilot{Enabled: true},
		NodePools: []*containerpb.NodePool{{Name: defaultPoolName, Locations: []string{"us-central1-a"}, Config: &containerpb.NodeConfig{}}}})
	if err := s.env.Store.Update(func(tx store.Tx) error { return putCluster(tx, rec) }); err != nil {
		t.Fatal(err)
	}
	k, kc := newFakeKube(t)
	markRunning(s, rec.key(), kc)
	f.k, f.a = k, newAutoscaler(s, rec.key())
	for _, n := range nodes {
		f.node(n, true)
	}
	return f
}

// node sets whether the API server has the node Ready.
func (f *scaleFixture) node(name string, ready bool) {
	st := map[bool]string{true: "True", false: "Unknown"}[ready]
	f.k.put(`{"apiVersion":"v1","kind":"Node","metadata":{"name":"` + name + `","labels":{"kubernetes.io/hostname":"` + name + `"}},
		"status":{"allocatable":{"cpu":"1930m","memory":"6Gi","pods":"32"},"conditions":[{"type":"Ready","status":"` + st + `"}]}}`)
}

// hostTerm is a node selector term for the nodes named hosts.
func hostTerm(hosts ...string) string {
	v, _ := json.Marshal(hosts)
	return `{"matchExpressions":[{"key":"kubernetes.io/hostname","operator":"In","values":` + string(v) + `}]}`
}

// pv adds PersistentVolume name in phase, with a required node affinity of
// terms, if any.
func (f *scaleFixture) pv(name, phase string, terms ...string) {
	aff := ""
	if len(terms) > 0 {
		aff = `"nodeAffinity":{"required":{"nodeSelectorTerms":[` + strings.Join(terms, ",") + `]}}`
	}
	f.k.put(`{"apiVersion":"v1","kind":"PersistentVolume","metadata":{"name":"` + name + `"},"spec":{` + aff + `},"status":{"phase":"` + phase + `"}}`)
}

// pendingPod adds Pending pod default/web, which no node could take, with a
// claim bound to volume; none when volume is empty.
func (f *scaleFixture) pendingPod(volume string) {
	f.k.put(`{"apiVersion":"v1","kind":"PersistentVolumeClaim","metadata":{"namespace":"default","name":"data"},"spec":{"volumeName":"` + volume + `"}}`)
	f.k.put(`{"apiVersion":"v1","kind":"Pod","metadata":{"namespace":"default","name":"web","uid":"u1"},
		"spec":{"containers":[{"resources":{"requests":{"cpu":"1500m"}}}],"volumes":[{"name":"tmp"},{"name":"data","persistentVolumeClaim":{"claimName":"data"}}]},
		"status":{"phase":"Pending","conditions":[{"type":"PodScheduled","status":"False","reason":"Unschedulable"}]}}`)
}

// runningPod adds a running pod of 1 CPU, which keeps node from being empty.
func (f *scaleFixture) runningPod(node string) {
	f.k.put(`{"apiVersion":"v1","kind":"Pod","metadata":{"namespace":"default","name":"on-` + node + `"},
		"spec":{"nodeName":"` + node + `","containers":[{"resources":{"requests":{"cpu":"1"}}}]},"status":{"phase":"Running"}}`)
}

// run steps the autoscaler every 5 s for d.
func (f *scaleFixture) run(d time.Duration) {
	f.t.Helper()
	for end := f.clk.Now().Add(d); f.clk.Now().Before(end); f.clk.Advance(5 * time.Second) {
		if err := f.a.step(context.Background()); err != nil {
			f.t.Fatal(err)
		}
	}
}

func (f *scaleFixture) wantNodes(want ...string) {
	f.t.Helper()
	rec, err := f.a.s.loadKey(f.a.key)
	if err != nil {
		f.t.Fatal(err)
	}
	var got []string
	for _, n := range rec.Int.Nodes {
		got = append(got, n.Name)
	}
	if !slices.Equal(got, want) {
		f.t.Errorf("nodes %v; want %v\n%s", got, want, f.logs)
	}
}

// logged returns the log lines that hold every one of parts.
func (f *scaleFixture) logged(parts ...string) []string {
	var out []string
	for _, l := range strings.Split(f.logs.String(), "\n") {
		if !slices.ContainsFunc(parts, func(p string) bool { return !strings.Contains(l, p) }) {
			out = append(out, l)
		}
	}
	return out
}

// wantRemoved checks that one line logs the node's removal, with reason.
func (f *scaleFixture) wantRemoved(node, reason string) {
	f.t.Helper()
	l := f.logged("removing an Autopilot node", "node="+node+" ")
	if len(l) != 1 || !strings.Contains(l[0], "reason="+reason+" ") || !strings.Contains(l[0], "cluster="+f.a.key+" ") || !strings.Contains(l[0], " for=") {
		f.t.Errorf("removal of %s logged as %q; want one line with its cluster, reason=%s and for how long", node, l, reason)
	}
}

// events returns the reasons and messages of the recorded events.
func (f *scaleFixture) events() []string {
	f.k.mu.Lock()
	defer f.k.mu.Unlock()
	var out []string
	for p, o := range f.k.objs {
		if strings.Contains(p, "/events/") {
			out = append(out, fmt.Sprintf("%v: %v", o["reason"], o["message"]))
		}
	}
	return out
}

// TestPinnedNodeIsNotEmpty is ADR 0107: a node that a PersistentVolume in
// any phase pins is not removed for being empty, until the volume is gone.
// A volume that other nodes can use pins none.
func TestPinnedNodeIsNotEmpty(t *testing.T) {
	const zone = `{"matchExpressions":[{"key":"topology.kubernetes.io/zone","operator":"In","values":["us-central1-a"]}]}`
	for _, phase := range []string{"Bound", "Released", "Available"} {
		t.Run(phase, func(t *testing.T) {
			f := newScaleFixture(t, "n1", "n2")
			f.pv("pv1", phase, hostTerm("n2"))
			// n1, the older node, goes in place of n2.
			f.run(2 * time.Minute)
			f.wantNodes("n2")
			f.wantRemoved("n1", "empty")
		})
	}
	for name, terms := range map[string][]string{
		"no affinity": nil, "zone": {zone}, "two hosts": {hostTerm("n1", "n2")},
		"host or host": {hostTerm("n1"), hostTerm("n2")}, "host or zone": {hostTerm("n2"), zone},
	} {
		t.Run(name, func(t *testing.T) {
			f := newScaleFixture(t, "n1", "n2")
			f.pv("pv1", "Bound", terms...)
			f.run(2 * time.Minute)
			f.wantNodes("n1")
			f.wantRemoved("n2", "empty")
		})
	}
	t.Run("volume deleted", func(t *testing.T) {
		f := newScaleFixture(t, "n1", "n2")
		f.pv("pv1", "Bound", hostTerm("n1"))
		f.pv("pv2", "Released", hostTerm("n2"))
		f.run(2 * time.Minute)
		f.wantNodes("n1", "n2")
		f.k.remove("/api/v1/persistentvolumes/pv2")
		f.run(scaleDownDelay) // empty only from now on
		f.wantNodes("n1", "n2")
		f.run(10 * time.Second)
		f.wantNodes("n1")
	})
}

// TestNotReadyNodes is ADR 0107: a node not Ready for nodeReadyWait is
// removed, as never-ready or as lost, unless it is a Pinned node, which is
// kept with one warning an episode.
func TestNotReadyNodes(t *testing.T) {
	t.Run("never ready", func(t *testing.T) {
		f := newScaleFixture(t, "n1", "n2")
		f.node("n2", false)
		f.run(nodeReadyWait)
		f.wantNodes("n1", "n2")
		f.run(10 * time.Second)
		f.wantNodes("n1")
		f.wantRemoved("n2", "never-ready")
	})
	t.Run("lost", func(t *testing.T) {
		f := newScaleFixture(t, "n1", "n2")
		f.run(10 * time.Second)
		f.node("n2", false)
		f.run(nodeReadyWait)
		f.wantNodes("n1", "n2")
		f.run(10 * time.Second)
		f.wantNodes("n1")
		f.wantRemoved("n2", "lost")
	})
	t.Run("lost and pinned", func(t *testing.T) {
		f := newScaleFixture(t, "n1", "n2", "n3")
		f.runningPod("n1")
		f.pv("pv1", "Bound", hostTerm("n2"))
		f.pv("pv2", "Released", hostTerm("n2"))
		f.run(10 * time.Second)
		f.node("n2", false)
		f.run(10 * time.Minute)
		f.wantNodes("n1", "n2")
		f.wantRemoved("n3", "empty")
		warned := func(n int) {
			t.Helper()
			l := f.logged("level=WARN", "node=n2 ", "cluster="+f.a.key+" ", "pv1", "pv2", " for=", "stop and start the Instance")
			if len(l) != n || len(f.logged("stop and start the Instance")) != n {
				t.Errorf("want %d warnings, each about n2:\n%s", n, f.logs)
			}
		}
		warned(1)
		// A new episode warns again.
		f.node("n2", true)
		f.run(10 * time.Second)
		f.node("n2", false)
		f.run(10 * time.Minute)
		f.wantNodes("n1", "n2")
		warned(2)
		// Without its volumes, it is a Lost node like any other.
		f.k.remove("/api/v1/persistentvolumes/pv1")
		f.k.remove("/api/v1/persistentvolumes/pv2")
		f.run(10 * time.Second)
		f.wantNodes("n1")
		f.wantRemoved("n2", "lost")
	})
	// After an emulator restart the autoscaler has not seen the node Ready,
	// but its volume's data is no less there.
	t.Run("pinned, not seen ready", func(t *testing.T) {
		f := newScaleFixture(t, "n1", "n2")
		f.pv("pv1", "Bound", hostTerm("n2"))
		f.node("n2", false)
		f.run(10 * time.Minute)
		f.wantNodes("n1", "n2")
	})
	// The last Ready node stays: its system pods would only need another.
	t.Run("last ready node beside a kept node", func(t *testing.T) {
		f := newScaleFixture(t, "n1", "n2")
		f.pv("pv1", "Bound", hostTerm("n2"))
		f.run(10 * time.Second)
		f.node("n2", false)
		f.run(10 * time.Minute)
		f.wantNodes("n1", "n2")
	})
	// A kept Lost node is not one about to start, which a pod would wait for.
	t.Run("scale-up beside a kept node", func(t *testing.T) {
		f := newScaleFixture(t, "n1")
		f.pv("pv1", "Bound", hostTerm("n1"))
		f.run(10 * time.Second)
		f.node("n1", false)
		f.run(4 * time.Minute)
		f.pendingPod("")
		f.run(5 * time.Second)
		if ev := f.events(); len(ev) != 1 || !strings.HasPrefix(ev[0], "TriggeredScaleUp:") {
			t.Errorf("events %q; want TriggeredScaleUp", ev)
		}
	})
}

// TestScaleUpForVolumes is ADR 0107: a Pending pod whose volume is pinned
// to a node, whatever that node's state, adds no node, which could not take
// it; other volumes don't matter to scale-up.
func TestScaleUpForVolumes(t *testing.T) {
	for _, tt := range []struct {
		name, volume string
		terms        []string
		want         string
	}{
		{"pinned to a present node", "pv1", []string{hostTerm("n1")}, "NotTriggerScaleUp"},
		{"pinned to an absent node", "pv1", []string{hostTerm("gone")}, "NotTriggerScaleUp"},
		{"unbound", "", []string{hostTerm("n1")}, "TriggeredScaleUp"},
		{"no node affinity", "pv1", nil, "TriggeredScaleUp"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newScaleFixture(t, "n1")
			// n1 is full, so that only a new node could take the pod.
			f.runningPod("n1")
			f.pv("pv1", "Bound", tt.terms...)
			f.pendingPod(tt.volume)
			f.run(time.Minute)
			ev := f.events()
			if len(ev) != 1 || !strings.HasPrefix(ev[0], tt.want+":") {
				t.Fatalf("events %q; want one %s", ev, tt.want)
			}
			if tt.want == "NotTriggerScaleUp" && !strings.Contains(ev[0], "volume is pinned to a node") {
				t.Errorf("event %q doesn't say that the pod's volume is pinned to a node", ev[0])
			}
			f.wantNodes("n1")
		})
	}
}

// TestStepNeedsVolumes: a round that can't list the volumes or claims fails
// rather than remove a node that may be a Pinned node.
func TestStepNeedsVolumes(t *testing.T) {
	for _, res := range []string{"persistentvolumes", "persistentvolumeclaims"} {
		f := newScaleFixture(t, "n1", "n2")
		f.k.failList = res
		for range 20 {
			if err := f.a.step(context.Background()); err == nil {
				t.Fatalf("step succeeded without the list of %s", res)
			}
			f.clk.Advance(5 * time.Second)
		}
		f.wantNodes("n1", "n2")
	}
}
