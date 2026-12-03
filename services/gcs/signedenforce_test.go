package gcs_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/linuxuser586/gcpemu/emutest"
	"github.com/linuxuser586/gcpemu/internal/config"
)

// Under enforce, the gateway passes a header-signed XML API request on to
// Cloud Storage, which verifies it and attributes it to the signing service
// account, or refuses it; a signature anywhere Cloud Storage doesn't verify
// one is the gateway's 401 (#1264, ADR 0093).
func TestEnforceHeaderSignatures(t *testing.T) {
	h := newCreateIAM(t, emutest.WithIAMMode(config.IAMEnforce))
	const sa = "signer@test-project.iam.gserviceaccount.com"
	h.bucket("signed-enforce", false)
	if code, _, b := h.call(h.owner, "POST", h.inst.GatewayURL()+"/iam/v1/projects/"+testProject+"/serviceAccounts", "application/json", `{"accountId":"signer"}`); code != 200 {
		t.Fatalf("create service account = %d %s", code, b)
	}
	h.grant("signed-enforce", binding("roles/storage.objectAdmin", "serviceAccount:"+sa, ""))
	k, err := emulatorClient(t, h.inst).CreateHMACKey(context.Background(), testProject, sa)
	if err != nil {
		t.Fatal(err)
	}
	gw := h.inst.GatewayURL()
	send := func(method, u, secret, prefix string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, u, strings.NewReader("signed"))
		signV4(req, prefix, k.AccessID, secret, false)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	for _, prefix := range []string{"GOOG4", "AWS4"} {
		base := gw + "/signed-enforce/"
		if code, b := send("PUT", base+prefix+"-obj", k.Secret, prefix); code != 200 {
			t.Errorf("%s signed PUT = %d %s, want 200", prefix, code, b)
		}
		// A bad signature reaches Cloud Storage, which refuses it itself.
		if code, b := send("PUT", base+prefix+"-bad", "not-the-secret", prefix); code != http.StatusForbidden || !strings.Contains(b, "<Code>SignatureDoesNotMatch</Code>") {
			t.Errorf("%s badly signed PUT = %d %s, want Cloud Storage's own 403 SignatureDoesNotMatch", prefix, code, b)
		}
		// So does a signature through the /storage/ mount, which Cloud
		// Storage claims; whether it then verifies is #1285.
		if code, b := send("PUT", gw+"/storage/signed-enforce/"+prefix+"-mounted", k.Secret, prefix); strings.Contains(b, "ACCESS_TOKEN_TYPE_UNSUPPORTED") {
			t.Errorf("%s signed PUT through /storage/ = %d %s, want it passed on to Cloud Storage", prefix, code, b)
		}
		// The JSON API verifies no signature.
		if code, b := send("GET", gw+"/storage/v1/b/signed-enforce/o", k.Secret, prefix); code != 401 || !strings.Contains(b, "ACCESS_TOKEN_TYPE_UNSUPPORTED") {
			t.Errorf("%s signed JSON API list = %d %s, want the gateway's 401", prefix, code, b)
		}
	}
	// The signer, not the Default principal, is checked: it may not write
	// a bucket it was granted nothing on.
	h.bucket("signed-denied", false)
	if code, b := send("PUT", gw+"/signed-denied/obj", k.Secret, "GOOG4"); code != http.StatusForbidden {
		t.Errorf("signed PUT to a bucket the signer may not write = %d %s, want 403", code, b)
	}

	// A signed URL is verified from its query: an Authorization header
	// beside it is Credentials Cloud Storage doesn't claim.
	req, _ := http.NewRequest("GET", gw+"/signed-enforce/GOOG4-obj", nil)
	signV4(req, "GOOG4", k.AccessID, k.Secret, true)
	req.Header.Set("Authorization", "Basic !!!")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(string(b), "ACCESS_TOKEN_TYPE_UNSUPPORTED") {
		t.Errorf("signed URL with a Basic header = %d %s, want the gateway's 401", resp.StatusCode, b)
	}
}

// Under enforce, a V4 signature header sent to an API that verifies none,
// such as Pub/Sub, is the gateway's 401 (#1264).
func TestEnforceHeaderSignatureOnPubSub(t *testing.T) {
	inst := emutest.Start(t, []string{"gcs", "pubsub"}, emutest.WithIAMMode(config.IAMEnforce))
	req, _ := http.NewRequest("GET", inst.GatewayURL()+"/pubsub/v1/projects/"+testProject+"/topics", nil)
	signV4(req, "GOOG4", "GOOG1EXAMPLE", "secret", false)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(string(b), "ACCESS_TOKEN_TYPE_UNSUPPORTED") {
		t.Errorf("signed Pub/Sub list = %d %s, want the gateway's 401", resp.StatusCode, b)
	}
}
