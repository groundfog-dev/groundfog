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
// one is the gateway's 401 (#1264, ADR 0093). Through the /storage/ mount,
// header signatures and signed URLs verify over the path the client sent
// (#1285).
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
	// send signs a request, in its Authorization header or, with query,
	// as a signed URL; after, if given, changes it once signed.
	send := func(method, u, secret, prefix string, query bool, after ...func(*http.Request)) (int, string) {
		t.Helper()
		var body io.Reader
		if method == "PUT" {
			body = strings.NewReader("signed")
		}
		req, _ := http.NewRequest(method, u, body)
		signV4(req, prefix, k.AccessID, secret, query)
		for _, f := range after {
			f(req)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	refused := func(code int, b string) bool {
		return code == http.StatusForbidden && strings.Contains(b, "<Code>SignatureDoesNotMatch</Code>")
	}
	for _, prefix := range []string{"GOOG4", "AWS4"} {
		base := gw + "/signed-enforce/"
		if code, b := send("PUT", base+prefix+"-obj", k.Secret, prefix, false); code != 200 {
			t.Errorf("%s signed PUT = %d %s, want 200", prefix, code, b)
		}
		// A bad signature reaches Cloud Storage, which refuses it itself.
		if code, b := send("PUT", base+prefix+"-bad", "not-the-secret", prefix, false); !refused(code, b) {
			t.Errorf("%s badly signed PUT = %d %s, want Cloud Storage's own 403 SignatureDoesNotMatch", prefix, code, b)
		}
		// A client whose endpoint is the /storage/ mount signs the path
		// it sent, prefix included, and Cloud Storage verifies that
		// (#1285).
		mounted := gw + "/storage/signed-enforce/" + prefix + "-mounted"
		if code, b := send("PUT", mounted, k.Secret, prefix, false); code != 200 {
			t.Errorf("%s signed PUT through /storage/ = %d %s, want 200", prefix, code, b)
		}
		if code, b := send("PUT", mounted+"-bad", "not-the-secret", prefix, false); !refused(code, b) {
			t.Errorf("%s badly signed PUT through /storage/ = %d %s, want Cloud Storage's own 403 SignatureDoesNotMatch", prefix, code, b)
		}
		if code, b := send("GET", mounted, k.Secret, prefix, true); code != 200 || b != "signed" {
			t.Errorf("%s signed URL through /storage/ = %d %s, want 200 signed", prefix, code, b)
		}
		if code, b := send("GET", mounted, "not-the-secret", prefix, true); !refused(code, b) {
			t.Errorf("%s badly signed URL through /storage/ = %d %s, want Cloud Storage's own 403 SignatureDoesNotMatch", prefix, code, b)
		}
		// A client may sign the canonical encoding of a path it sent
		// spelled otherwise ('!' as %21, a raw '#' as %23), through the
		// mount as at the root.
		for _, sp := range []struct{ enc, raw string }{{"%21", "!"}, {"%23", "#"}} {
			spelled := func(r *http.Request) { r.URL.Opaque = strings.ReplaceAll(r.URL.EscapedPath(), sp.enc, sp.raw) }
			for _, u := range []string{base + prefix + "-sp" + sp.enc, gw + "/storage/signed-enforce/" + prefix + "-mounted-sp" + sp.enc} {
				if code, b := send("PUT", u, k.Secret, prefix, false, spelled); code != 200 {
					t.Errorf("%s PUT %s signed as %s, sent as %q = %d %s, want 200", prefix, strings.TrimPrefix(u, gw), sp.enc, sp.raw, code, b)
				}
			}
		}
		// The JSON API verifies no signature.
		if code, b := send("GET", gw+"/storage/v1/b/signed-enforce/o", k.Secret, prefix, false); code != 401 || !strings.Contains(b, "ACCESS_TOKEN_TYPE_UNSUPPORTED") {
			t.Errorf("%s signed JSON API list = %d %s, want the gateway's 401", prefix, code, b)
		}
	}
	// The signer, not the Default principal, is checked: it may not write
	// a bucket it was granted nothing on, by either route.
	h.bucket("signed-denied", false)
	for _, u := range []string{gw + "/signed-denied/obj", gw + "/storage/signed-denied/obj"} {
		if code, b := send("PUT", u, k.Secret, "GOOG4", false); code != http.StatusForbidden || refused(code, b) {
			t.Errorf("signed PUT %s to a bucket the signer may not write = %d %s, want 403 (not a signature refusal)", strings.TrimPrefix(u, gw), code, b)
		}
	}

	// A signed URL is verified from its query: an Authorization header
	// beside it is Credentials Cloud Storage doesn't claim.
	basic := func(r *http.Request) { r.Header.Set("Authorization", "Basic !!!") }
	if code, b := send("GET", gw+"/signed-enforce/GOOG4-obj", k.Secret, "GOOG4", true, basic); code != http.StatusUnauthorized || !strings.Contains(b, "ACCESS_TOKEN_TYPE_UNSUPPORTED") {
		t.Errorf("signed URL with a Basic header = %d %s, want the gateway's 401", code, b)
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
