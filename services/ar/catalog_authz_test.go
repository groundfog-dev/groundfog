package ar_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"cloud.google.com/go/iam/apiv1/iampb"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	iamv1 "google.golang.org/api/iam/v1"
	"google.golang.org/api/option"

	"github.com/linuxuser586/gcpemu/emutest"
	"github.com/linuxuser586/gcpemu/internal/config"
	"github.com/linuxuser586/gcpemu/internal/emu"
)

// Under enforce, the catalog lists only what the caller may see (#1260): a
// service account with no role gets an empty list; Artifact Registry
// Reader on a repository plus Browser on its project shows that
// repository's images and no others.
func TestCatalogFiltersByIAM(t *testing.T) {
	e := start(t, emutest.WithIAMMode(config.IAMEnforce))
	e.createRepo(testLoc, "shared")
	e.createRepo(testLoc, "private")
	img, _ := random.Image(128, 1)
	for _, ref := range []string{"/shared/app:v1", "/private/secret:v1"} {
		if err := remote.Write(e.ref(testProject+ref), img); err != nil {
			t.Fatalf("push %s: %v", ref, err)
		}
	}
	iamSvc, err := iamv1.NewService(e.ctx, option.WithEndpoint(e.inst.GatewayURL()+"/iam/"), option.WithoutAuthentication())
	if err != nil {
		t.Fatal(err)
	}
	acct, err := iamSvc.Projects.ServiceAccounts.Create("projects/"+testProject, &iamv1.CreateServiceAccountRequest{AccountId: "reader"}).Do()
	if err != nil {
		t.Fatalf("create SA: %v", err)
	}
	sa := "serviceAccount:" + acct.Email
	svc, _ := e.inst.Internal().Env.Lookup("iam")
	tok, _, err := svc.(emu.ServiceAccountKeys).AccessToken(e.ctx, emu.Principal(sa))
	if err != nil {
		t.Fatal(err)
	}
	catalog := func() []string {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, "http://"+e.registry()+"/v2/_catalog", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var body struct {
			Repositories []string `json:"repositories"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil || resp.StatusCode != http.StatusOK || body.Repositories == nil {
			t.Fatalf("catalog = %d %v %v", resp.StatusCode, body, err)
		}
		return body.Repositories
	}

	if got := catalog(); len(got) != 0 {
		t.Errorf("catalog with no role = %v, want []", got)
	}

	res := "projects/" + testProject + "/locations/" + testLoc + "/repositories/shared"
	if _, err := e.c.SetIamPolicy(e.ctx, &iampb.SetIamPolicyRequest{Resource: res, Policy: &iampb.Policy{
		Bindings: []*iampb.Binding{{Role: "roles/artifactregistry.reader", Members: []string{sa}}},
	}}); err != nil {
		t.Fatal(err)
	}
	if got := catalog(); len(got) != 0 {
		t.Errorf("catalog with Reader but not Browser = %v, want []", got)
	}

	crm := e.inst.GatewayURL() + "/cloudresourcemanager/v1/projects/" + testProject
	resp, err := http.Post(crm+":getIamPolicy", "application/json", bytes.NewReader([]byte("{}")))
	if err != nil {
		t.Fatal(err)
	}
	var pol map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&pol)
	resp.Body.Close()
	bindings, _ := pol["bindings"].([]any)
	bindings = append(bindings, map[string]any{"role": "roles/browser", "members": []string{sa}})
	body, _ := json.Marshal(map[string]any{"policy": map[string]any{"bindings": bindings, "etag": pol["etag"]}})
	if resp, err = http.Post(crm+":setIamPolicy", "application/json", bytes.NewReader(body)); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("project setIamPolicy = %d", resp.StatusCode)
	}
	if got, want := catalog(), []string{testProject + "/shared/app"}; !slices.Equal(got, want) {
		t.Errorf("catalog with Reader and Browser = %v, want %v", got, want)
	}
}
