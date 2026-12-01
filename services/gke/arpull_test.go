package gke_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/container/apiv1/containerpb"
	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/google/go-containerregistry/pkg/v1/remote"

	"github.com/linuxuser586/gcpemu/emutest"
	"github.com/linuxuser586/gcpemu/internal/emu"
)

// TestNodePullsAsNodeSA is FR-INT-006 / FR-AR-005: nodes pull Artifact
// Registry images as their node pool's service account, so in enforce mode
// a pull fails until that account may read the repository.
func TestNodePullsAsNodeSA(t *testing.T) {
	testNodePulls(t, zone, func(sa string) *containerpb.Cluster {
		return &containerpb.Cluster{Name: "pull", NodePools: []*containerpb.NodePool{
			{Name: "np", InitialNodeCount: 1, Config: &containerpb.NodeConfig{ServiceAccount: sa}}}}
	})
}

// TestAutopilotNodePullsAsNodeServiceAccount is FR-GKE-012 / FR-INT-006 (#1242): GKE's
// own node pool on an Autopilot cluster pulls as the cluster's
// autoprovisioning defaults' service account, not the Project's default
// compute service account, which may read every repository in it.
func TestAutopilotNodePullsAsNodeServiceAccount(t *testing.T) {
	testNodePulls(t, "us-central1", func(sa string) *containerpb.Cluster {
		return &containerpb.Cluster{Name: "pull", Autopilot: &containerpb.Autopilot{Enabled: true},
			Autoscaling: &containerpb.ClusterAutoscaling{
				AutoprovisioningNodePoolDefaults: &containerpb.AutoprovisioningNodePoolDefaults{ServiceAccount: sa}}}
	})
}

// testNodePulls creates, in loc, the cluster clusterFor returns for a Node
// service account and checks a pod's pull is refused until that account
// may read the repository.
func testNodePulls(t *testing.T, loc string, clusterFor func(sa string) *containerpb.Cluster) {
	emutest.RequireRuntime(t)
	t.Parallel()
	emutest.HoldClusterSlot(t)
	inst := emutest.Start(t, []string{"gke"}, emutest.WithIAMMode("enforce"))
	cm := newClient(t, inst)
	ctx := context.Background()

	const repo = "/artifactregistry/v1/projects/" + project + "/locations/us-central1/repositories"
	if code := gw(t, inst, "POST", repo+"?repositoryId=apps", map[string]any{"format": "DOCKER"}, nil); code != 200 {
		t.Fatalf("create repository: %d", code)
	}
	iam, _ := inst.Internal().Env.Lookup("iam")
	tok, _, err := iam.(emu.ServiceAccountKeys).AccessToken(ctx, emu.Principal(inst.Internal().Env.Config.DefaultPrincipal))
	if err != nil {
		t.Fatal(err)
	}
	ref, err := name.ParseReference(inst.Endpoint("ar")+"/"+project+"/apps/app:v1", name.Insecure)
	if err != nil {
		t.Fatal(err)
	}
	img, _ := random.Image(512, 1)
	if err := remote.Write(ref, img, remote.WithAuth(&authn.Basic{Username: "oauth2accesstoken", Password: tok})); err != nil {
		t.Fatalf("push: %v", err)
	}

	nodeSA := "gke-nodes@" + project + ".iam.gserviceaccount.com"
	gw(t, inst, "POST", "/iam/v1/projects/"+project+"/serviceAccounts", map[string]any{"accountId": "gke-nodes"}, nil)
	locParent := "projects/" + project + "/locations/" + loc
	op, err := cm.CreateCluster(ctx, &containerpb.CreateClusterRequest{Parent: locParent, Cluster: clusterFor(nodeSA)})
	if err != nil {
		t.Fatal(err)
	}
	waitOp(t, cm, loc, op.Name)
	c, _ := cm.GetCluster(ctx, &containerpb.GetClusterRequest{Name: locParent + "/clusters/pull"})
	adm, pool := adminClient(t, inst, locParent+"/clusters/pull")
	e := &env{t: t, inst: inst, cm: cm, c: c, ca: pool, adm: adm}

	image := "us-central1-docker.pkg.dev/" + project + "/apps/app:v1"
	pod := func(name string) {
		e.mustKube("POST", "/api/v1/namespaces/default/pods", map[string]any{
			"apiVersion": "v1", "kind": "Pod", "metadata": map[string]any{"name": name},
			"spec": map[string]any{"containers": []map[string]any{{"name": "c", "image": image, "imagePullPolicy": "Always"}}},
		}, nil)
	}
	// pulled reports "Pulled" or "Failed" once the kubelet has tried.
	pulled := func(name string) string {
		var ev struct {
			Items []struct{ Reason, Message string }
		}
		e.mustKube("GET", "/api/v1/namespaces/default/events?fieldSelector=involvedObject.name%3D"+name, nil, &ev)
		for _, it := range ev.Items {
			if it.Reason == "Pulled" {
				return "Pulled"
			}
			if it.Reason == "Failed" && strings.Contains(it.Message, "pull") {
				return "Failed: " + it.Message
			}
		}
		return ""
	}
	var got string
	pod("denied")
	eventually(t, 90*time.Second, "a pull attempt without permission", func() bool { got = pulled("denied"); return got != "" })
	if !strings.HasPrefix(got, "Failed") {
		t.Fatalf("pull without artifactregistry.reader: %s", got)
	}

	pol := map[string]any{"policy": map[string]any{"bindings": []map[string]any{
		{"role": "roles/artifactregistry.reader", "members": []string{"serviceAccount:" + nodeSA}}}}}
	if code := gw(t, inst, "POST", repo+"/apps:setIamPolicy", pol, nil); code != 200 {
		t.Fatalf("setIamPolicy: %d", code)
	}
	pod("allowed")
	eventually(t, 90*time.Second, "a pull attempt with permission", func() bool { got = pulled("allowed"); return got != "" })
	if got != "Pulled" {
		t.Fatalf("pull with artifactregistry.reader: %s", got)
	}
}
