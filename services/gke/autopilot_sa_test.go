package gke

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"cloud.google.com/go/container/apiv1/containerpb"

	"github.com/linuxuser586/gcpemu/internal/emu"
)

// TestAutopilotNodeServiceAccount is FR-GKE-012 (#1242): GKE's own node
// pool on an Autopilot cluster runs as the cluster's autoprovisioning
// defaults' service account, with their OAuth scopes, and as the Project's
// default compute service account without them.
func TestAutopilotNodeServiceAccount(t *testing.T) {
	const sa = "ap-nodes@ap-test.iam.gserviceaccount.com"
	scopes := []string{"https://www.googleapis.com/auth/cloud-platform"}
	tests := []struct {
		name       string
		defaults   *containerpb.AutoprovisioningNodePoolDefaults
		wantSA     string
		wantScopes []string
	}{
		{"no autoscaling", nil, "default", defaultScopes},
		{"empty defaults", &containerpb.AutoprovisioningNodePoolDefaults{}, "default", defaultScopes},
		{"account", &containerpb.AutoprovisioningNodePoolDefaults{ServiceAccount: sa}, sa, defaultScopes},
		{"account and scopes", &containerpb.AutoprovisioningNodePoolDefaults{ServiceAccount: sa, OauthScopes: scopes}, sa, scopes},
		{"scopes only", &containerpb.AutoprovisioningNodePoolDefaults{OauthScopes: scopes}, "default", scopes},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newAPI(t)
			c := autopilot("ap")
			if tt.defaults != nil {
				c.Autoscaling = &containerpb.ClusterAutoscaling{AutoprovisioningNodePoolDefaults: tt.defaults}
			}
			c = createRunning(t, a, apParent, c)
			if len(c.NodePools) != 1 {
				t.Fatalf("pools = %v, want GKE's own node pool", c.NodePools)
			}
			for field, cfg := range map[string]*containerpb.NodeConfig{"pool": c.NodePools[0].Config, "nodeConfig": c.NodeConfig} {
				if got := cfg.GetServiceAccount(); got != tt.wantSA {
					t.Errorf("%s serviceAccount = %q, want %q", field, got, tt.wantSA)
				}
				if got := cfg.GetOauthScopes(); !slices.Equal(got, tt.wantScopes) {
					t.Errorf("%s oauthScopes = %v, want %v", field, got, tt.wantScopes)
				}
				if got := cfg.GetMachineType(); got != defaultMachineType {
					t.Errorf("%s machineType = %q, want GKE's default", field, got)
				}
			}
		})
	}
}

// tokenIAM is an iam peer that mints access tokens and records whom for.
type tokenIAM struct {
	fakeIAM
	mu    sync.Mutex
	asked []emu.Principal
}

func (*tokenIAM) PublicKeys(context.Context, string) ([]*rsa.PublicKey, error) { return nil, nil }
func (*tokenIAM) SignBlob(context.Context, string, []byte) (string, []byte, error) {
	return "", nil, nil
}
func (*tokenIAM) IDToken(context.Context, string, string) (string, error) { return "", nil }
func (f *tokenIAM) AccessToken(_ context.Context, p emu.Principal) (string, int, error) {
	f.mu.Lock()
	f.asked = append(f.asked, p)
	f.mu.Unlock()
	return "tok-" + string(p), 3600, nil
}

// TestAutopilotNodeToken is FR-INT-006 (#1242): the node token endpoint,
// which a node's registry proxy pulls Artifact Registry images with,
// issues a token for an Autopilot node pool's autoprovisioning account,
// not the Project's default compute service account.
func TestAutopilotNodeToken(t *testing.T) {
	const sa = "ap-nodes@ap-test.iam.gserviceaccount.com"
	tests := []struct {
		name string
		sa   string
		want emu.Principal
	}{
		{"autoprovisioning account", sa, "serviceAccount:" + sa},
		{"default", "", emu.Principal("serviceAccount:" + nodeServiceAccount("ap-test", "default"))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newAPI(t)
			iam := &tokenIAM{}
			a.s.env.SetServices(map[string]emu.Service{"iam": iam})
			c := autopilot("ap")
			if tt.sa != "" {
				c.Autoscaling = &containerpb.ClusterAutoscaling{
					AutoprovisioningNodePoolDefaults: &containerpb.AutoprovisioningNodePoolDefaults{ServiceAccount: tt.sa}}
			}
			c = createRunning(t, a, apParent, c)
			rec, err := a.s.loadKey(ref{Project: "ap-test", Location: "us-central1", Cluster: "ap"}.key())
			if err != nil {
				t.Fatal(err)
			}
			if len(rec.Int.Nodes) == 0 {
				t.Fatal("no nodes")
			}
			w := httptest.NewRecorder()
			path := "/_emu/node/" + c.Id + "/" + rec.Int.Secret + "/" + rec.Int.Nodes[0].Name + "/token"
			a.s.internalHandler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
			if w.Code != http.StatusOK {
				t.Fatalf("GET token = %d %s", w.Code, w.Body)
			}
			var got struct {
				AccessToken string `json:"access_token"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.AccessToken != "tok-"+string(tt.want) || !slices.Equal(iam.asked, []emu.Principal{tt.want}) {
				t.Errorf("token %q for %v, want one for %v", got.AccessToken, iam.asked, tt.want)
			}
		})
	}
}
