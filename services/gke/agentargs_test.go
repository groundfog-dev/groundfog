package gke

import (
	goruntime "runtime"
	"slices"
	"strings"
	"testing"

	"cloud.google.com/go/container/apiv1/containerpb"
)

// Every node, public or private, starts k3s without the fallback from its
// registry proxy to the upstream registry: on a public node the fallback
// would reach Artifact Registry without credentials, as the Default
// principal, whenever the node's service account is refused (ADR 0095,
// FR-INT-006).
func TestAgentArgsNeverFallBackToUpstreamRegistry(t *testing.T) {
	private, public := true, false
	for name, np := range map[string]*containerpb.NodePool{
		"public":  {Name: "np", Config: &containerpb.NodeConfig{MachineType: "e2-medium"}, NetworkConfig: &containerpb.NodeNetworkConfig{EnablePrivateNodes: &public}},
		"private": {Name: "np", Config: &containerpb.NodeConfig{MachineType: "e2-medium"}, NetworkConfig: &containerpb.NodeNetworkConfig{EnablePrivateNodes: &private}},
	} {
		c := &containerpb.Cluster{Name: "c", NodePools: []*containerpb.NodePool{np}}
		if got := privateNodes(c, np); got != (name == "private") {
			t.Fatalf("%s: privateNodes = %v", name, got)
		}
		args := agentArgs(c, np, nodeRecord{Name: "n1", Pool: "np"}, "10.0.0.2", 10<<30)
		if !slices.Contains(args, "--disable-default-registry-endpoint") {
			t.Errorf("%s node: args %q lack --disable-default-registry-endpoint", name, args)
		}
	}
}

// Every node, Standard or Autopilot, starts its kubelet with eviction
// thresholds sized from the image-GC floor, in its own command line, so
// the floor frees images before the kubelet evicts pods (#1379, ADR 0073).
func TestAgentArgsEvictionThresholds(t *testing.T) {
	np := &containerpb.NodePool{Name: "np", Config: &containerpb.NodeConfig{MachineType: "e2-medium"}}
	for name, c := range map[string]*containerpb.Cluster{
		"standard":  {Name: "c", NodePools: []*containerpb.NodePool{np}},
		"autopilot": {Name: "c", NodePools: []*containerpb.NodePool{np}, Autopilot: &containerpb.Autopilot{Enabled: true}},
	} {
		args := agentArgs(c, np, nodeRecord{Name: "n1", Pool: "np"}, "10.0.0.2", 8<<30)
		for _, want := range []string{
			"--kubelet-arg=eviction-hard=memory.available<100Mi,nodefs.available<4Gi,imagefs.available<4Gi",
			"--kubelet-arg=eviction-minimum-reclaim=nodefs.available=1Gi,imagefs.available=1Gi",
		} {
			if !slices.Contains(args, want) {
				t.Errorf("%s node: args %q lack %s", name, args, want)
			}
		}
	}
}

// An Autopilot node's reserve arguments keep kube-reserved but leave the
// eviction thresholds to its command line (agentArgs), so a node never
// gets two eviction-hard flags (#1379).
func TestReserveArgsLeaveEvictionToAgentArgs(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("reserveArgs reads the Linux host's CPUs and memory")
	}
	args, err := reserveArgs(nodeAllocatable{CPUMilli: 1000, MemoryKi: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(args) != 1 || !strings.HasPrefix(args[0], "--kubelet-arg=kube-reserved=cpu=") {
		t.Errorf("reserveArgs = %q; want only kube-reserved", args)
	}
}
