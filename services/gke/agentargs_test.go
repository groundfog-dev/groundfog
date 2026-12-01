package gke

import (
	"slices"
	"testing"

	"cloud.google.com/go/container/apiv1/containerpb"
)

// Every node, public or private, starts k3s without the fallback from its
// registry proxy to the upstream registry: on a public node the fallback
// would reach Artifact Registry without credentials, as the Default
// principal, whenever the node's service account is refused (ADR 0093,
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
		args := agentArgs(c, np, nodeRecord{Name: "n1", Pool: "np"}, "10.0.0.2")
		if !slices.Contains(args, "--disable-default-registry-endpoint") {
			t.Errorf("%s node: args %q lack --disable-default-registry-endpoint", name, args)
		}
	}
}
