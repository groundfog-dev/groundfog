package gcs_test

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/linuxuser586/gcpemu/emutest"
	"github.com/linuxuser586/gcpemu/internal/config"
	"github.com/linuxuser586/gcpemu/internal/emu"
	"github.com/linuxuser586/gcpemu/internal/frontend"
)

// A signed URL's query signature is Credentials (#1353). A Workload caller
// that sends one to the Google front end's workload Service endpoint is
// not refused under enforce as sending none (ADR 0092): the signature
// alone decides, checked against the signer's permissions, and the Request
// log names the signer. Under audit no would-be refusal is logged for it.
// A Workload caller that sends no credentials at all is still refused.
func TestWorkloadCallerSignedURL(t *testing.T) {
	log := &syncBuffer{}
	h := newCreateIAM(t, emutest.WithIAMMode(config.IAMEnforce), emutest.WithLogOutput(log))
	const sa = "signer@test-project.iam.gserviceaccount.com"
	if code, _, b := h.call(h.owner, "POST", h.inst.GatewayURL()+"/iam/v1/projects/"+testProject+"/serviceAccounts", "application/json", `{"accountId":"signer"}`); code != 200 {
		t.Fatalf("create service account = %d %s", code, b)
	}
	h.bucket("workload-signed", false)
	h.grant("workload-signed", binding("roles/storage.objectAdmin", "serviceAccount:"+sa, ""))
	h.bucket("workload-denied", false)
	k, err := emulatorClient(t, h.inst).CreateHMACKey(context.Background(), testProject, sa)
	if err != nil {
		t.Fatal(err)
	}

	workload := h.inst.Endpoint(frontend.WorkloadEndpoint)
	if workload == "" {
		t.Fatal("no workload Service endpoint")
	}
	client := &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: h.inst.Internal().Env.CA.Pool(), ServerName: "storage.googleapis.com"},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, workload)
		},
	}}
	// send sends method on path to storage.googleapis.com through the
	// workload endpoint; with secret, as a V4 signed URL signed with it.
	// after, if given, changes the request once signed.
	send := func(method, path, secret string, after ...func(*http.Request)) (int, string) {
		t.Helper()
		var body io.Reader
		if method == "PUT" {
			body = strings.NewReader("signed")
		}
		req, _ := http.NewRequest(method, "https://storage.googleapis.com"+path, body)
		if secret != "" {
			signV4(req, "GOOG4", k.AccessID, secret, true)
		}
		for _, f := range after {
			f(req)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	loggedAs := func(method, path string) string {
		t.Helper()
		var p string
		for _, e := range h.inst.Internal().Log.Entries("") {
			if e.Method == method+" "+path {
				p = e.Principal
			}
		}
		return p
	}

	// enforce
	if code, b := send("PUT", "/workload-signed/obj", k.Secret); code != 200 {
		t.Errorf("signed PUT = %d %s, want 200", code, b)
	}
	if code, b := send("GET", "/workload-signed/obj", k.Secret); code != 200 || b != "signed" {
		t.Errorf("signed GET = %d %s, want 200 signed", code, b)
	}
	if p := loggedAs("GET", "/workload-signed/obj"); p != "serviceAccount:"+sa {
		t.Errorf("signed GET logged as %q, want the signer", p)
	}
	for _, m := range []string{"PUT", "GET"} {
		if code, b := send(m, "/workload-denied/src", k.Secret); code != http.StatusForbidden || strings.Contains(b, "SignatureDoesNotMatch") {
			t.Errorf("signed %s on a bucket the signer may not use = %d %s, want 403 for the permission", m, code, b)
		}
	}
	if code, b := send("GET", "/workload-signed/obj", "not-the-secret"); code != http.StatusForbidden || !strings.Contains(b, "<Code>SignatureDoesNotMatch</Code>") {
		t.Errorf("badly signed GET = %d %s, want Cloud Storage's own 403 SignatureDoesNotMatch", code, b)
	}
	expired := func(r *http.Request) {
		q := r.URL.Query()
		q.Set("X-Goog-Date", "20200101T000000Z")
		r.URL.RawQuery = q.Encode()
	}
	if code, b := send("GET", "/workload-signed/obj", k.Secret, expired); code != http.StatusBadRequest || !strings.Contains(b, "<Code>ExpiredToken</Code>") {
		t.Errorf("expired signed GET = %d %s, want Cloud Storage's own 400 ExpiredToken", code, b)
	}
	malformed := func(r *http.Request) { r.URL.RawQuery = "X-Goog-Algorithm=GOOG4-HMAC-SHA256" }
	if code, b := send("GET", "/workload-signed/obj", k.Secret, malformed); code != http.StatusBadRequest || !strings.Contains(b, "<Error>") {
		t.Errorf("malformed signed GET = %d %s, want Cloud Storage's own 400", code, b)
	}
	// The XML API answers in XML, without the JSON error's reason.
	for _, m := range []string{"PUT", "GET"} {
		if code, b := send(m, "/workload-signed/obj", ""); code != http.StatusUnauthorized || !strings.Contains(b, "missing required authentication credential") {
			t.Errorf("unsigned %s = %d %s, want 401 for missing credentials", m, code, b)
		}
	}
	// The JSON API verifies no query signature.
	if code, b := send("GET", "/storage/v1/b/workload-signed/o/obj", k.Secret); code != http.StatusUnauthorized || !strings.Contains(b, "CREDENTIALS_MISSING") {
		t.Errorf("signed URL on the JSON API = %d %s, want 401 CREDENTIALS_MISSING", code, b)
	}

	// audit
	h.inst.Internal().Env.Auth.(*emu.PolicyAuthorizer).SetMode(config.IAMAudit)
	const wouldRefuse = "a Workload caller sent no credentials"
	before := strings.Count(log.String(), wouldRefuse)
	if code, b := send("GET", "/workload-signed/obj", k.Secret); code != 200 {
		t.Errorf("audit: signed GET = %d %s, want 200", code, b)
	}
	if n := strings.Count(log.String(), wouldRefuse); n != before {
		t.Errorf("audit: signed GET logged a would-be refusal:\n%s", log.String())
	}
	if code, b := send("GET", "/workload-signed/obj", ""); code != 200 {
		t.Errorf("audit: unsigned GET = %d %s, want 200", code, b)
	}
	if n := strings.Count(log.String(), wouldRefuse); n != before+1 {
		t.Errorf("audit: unsigned GET logged %d would-be refusals, want 1", n-before)
	}
}
