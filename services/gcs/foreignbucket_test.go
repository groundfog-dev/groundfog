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

// proxyGolangObject is an object in a foreign bucket, one the Instance
// doesn't have, as proxy.golang.org's redirect addresses it: a V2 signed
// URL, whose signature is Google's and which Cloud Storage doesn't claim.
const proxyGolangObject = "/proxy-golang-org-prod/0123abcd-golang.org-x-mod-@v-v0.1.0.zip" +
	"?Expires=9999999999&GoogleAccessId=gcs-urlsigner%40golang-modproxy.iam.gserviceaccount.com&Signature=c2lnbmF0dXJl"

// foreignRequests are requests on a foreign bucket, on the XML and JSON
// APIs, with whether the answer has Cloud Storage's XML body.
var foreignRequests = []struct {
	method, path string
	xml          bool
}{
	{"GET", proxyGolangObject, true},
	{"HEAD", proxyGolangObject, false},
	{"GET", "/proxy-golang-org-prod", true},
	{"GET", "/storage/v1/b/proxy-golang-org-prod/o/obj?alt=media", false},
	{"GET", "/storage/v1/b/proxy-golang-org-prod/o/obj", false},
	{"GET", "/storage/v1/b/proxy-golang-org-prod/o", false},
	{"GET", "/storage/v1/b/proxy-golang-org-prod", false},
	{"PUT", "/proxy-golang-org-prod/obj", true},
	{"DELETE", "/proxy-golang-org-prod", true},
	{"POST", "/upload/storage/v1/b/proxy-golang-org-prod/o?uploadType=media&name=obj", false},
	{"DELETE", "/storage/v1/b/proxy-golang-org-prod/o/obj", false},
	{"GET", "/storage/v1/b/proxy-golang-org-prod/iam", false},
}

// checkForeign sends every foreignRequests request and wants 404, with
// NoSuchBucket from the XML API.
func checkForeign(t *testing.T, send sender, mode string, opts ...func(*http.Request)) {
	t.Helper()
	for _, rq := range foreignRequests {
		code, b := send(rq.method, rq.path, opts...)
		if code != http.StatusNotFound || rq.xml && !strings.Contains(b, "<Code>NoSuchBucket</Code>") {
			t.Errorf("%s: %s %s on a foreign bucket = %d %s, want 404 NoSuchBucket", mode, rq.method, rq.path, code, b)
		}
	}
}

// A request on a foreign bucket, one the Instance doesn't have, gets 404
// under every IAM mode, whatever its Credentials, before any permission is
// checked (#1354). A Workload caller
// that sends none is not refused as sending none (ADR 0092): there is no
// bucket policy to refuse it by. Under audit it logs no would-be refusal.
// On a bucket the Instance holds it is still refused, unless allUsers may
// read the bucket.
func TestForeignBucketWorkloadCaller(t *testing.T) {
	log := &syncBuffer{}
	h := newCreateIAM(t, emutest.WithIAMMode(config.IAMEnforce), emutest.WithLogOutput(log))
	send := workloadSender(t, h.inst)
	h.bucket("held", false)
	h.bucket("held-public", false)
	h.grant("held-public", binding("roles/storage.objectViewer", "allUsers", ""))

	checkForeign(t, send, "enforce")
	const foreignObject = "//storage.googleapis.com/projects/_/buckets/proxy-golang-org-prod/objects/obj"
	logged := false
	for _, e := range h.inst.Internal().Log.Entries("") {
		logged = logged || e.Method == "GET /storage/v1/b/proxy-golang-org-prod/o/obj" && e.Resource == foreignObject
	}
	if !logged {
		t.Errorf("the Request log does not name %s for a GET of it", foreignObject)
	}
	for _, path := range []string{"/held/src", "/held/missing", "/storage/v1/b/held/o/src?alt=media"} {
		if code, b := send("GET", path); code != http.StatusUnauthorized {
			t.Errorf("enforce: GET %s on a bucket the Instance holds = %d %s, want 401", path, code, b)
		}
	}
	if code, b := send("GET", "/held-public/src"); code != http.StatusOK {
		t.Errorf("enforce: GET /held-public/src, which allUsers may read, = %d %s, want 200", code, b)
	}

	h.inst.Internal().Env.Auth.(*emu.PolicyAuthorizer).SetMode(config.IAMAudit)
	before := log.String()
	checkForeign(t, send, "audit")
	if after := strings.TrimPrefix(log.String(), before); strings.Contains(after, "would refuse") || strings.Contains(after, "would deny") {
		t.Errorf("audit: requests on a foreign bucket logged:\n%s", after)
	}

	h.inst.Internal().Env.Auth.(*emu.PolicyAuthorizer).SetMode(config.IAMOff)
	checkForeign(t, send, "off")
}

// A Principal without the permission gets 404 on a foreign bucket, not 403, and under audit no would-deny line (#1354).
// Creating a bucket still needs storage.buckets.create on the Project.
func TestForeignBucketPrincipalWithoutPermission(t *testing.T) {
	log := &syncBuffer{}
	h := newCreateIAM(t, emutest.WithIAMMode(config.IAMEnforce), emutest.WithLogOutput(log))
	send := workloadSender(t, h.inst)
	bearer := func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+h.token("user:nobody@example.com")) }

	checkForeign(t, send, "enforce", bearer)
	if code, b := send("POST", "/storage/v1/b?project="+testProject, bearer); code != http.StatusForbidden {
		t.Errorf("enforce: create bucket without storage.buckets.create = %d %s, want 403", code, b)
	}

	h.inst.Internal().Env.Auth.(*emu.PolicyAuthorizer).SetMode(config.IAMAudit)
	before := log.String()
	checkForeign(t, send, "audit", bearer)
	if after := strings.TrimPrefix(log.String(), before); strings.Contains(after, "would deny") {
		t.Errorf("audit: requests on a foreign bucket logged:\n%s", after)
	}
}

// A V4 signature, which Cloud Storage verifies, is checked before the
// bucket, as on GCP: a bad one on a foreign bucket gets
// SignatureDoesNotMatch, and a valid one 404, whatever the signer may do
// (#1354).
func TestForeignBucketV4Signature(t *testing.T) {
	h := newCreateIAM(t, emutest.WithIAMMode(config.IAMEnforce))
	send := workloadSender(t, h.inst)
	const sa = "foreign-signer@test-project.iam.gserviceaccount.com"
	if code, _, b := h.call(h.owner, "POST", h.inst.GatewayURL()+"/iam/v1/projects/"+testProject+"/serviceAccounts", "application/json", `{"accountId":"foreign-signer"}`); code != 200 {
		t.Fatalf("create service account = %d %s", code, b)
	}
	k, err := emulatorClient(t, h.inst).CreateHMACKey(context.Background(), testProject, sa)
	if err != nil {
		t.Fatal(err)
	}
	signed := func(secret string) func(*http.Request) {
		return func(r *http.Request) { signV4(r, "GOOG4", k.AccessID, secret, true) }
	}

	if code, b := send("GET", "/proxy-golang-org-prod/obj", signed(k.Secret)); code != http.StatusNotFound || !strings.Contains(b, "<Code>NoSuchBucket</Code>") {
		t.Errorf("validly signed GET on a foreign bucket = %d %s, want 404 NoSuchBucket", code, b)
	}
	if code, b := send("GET", "/proxy-golang-org-prod/obj", signed("not-the-secret")); code != http.StatusForbidden || !strings.Contains(b, "<Code>SignatureDoesNotMatch</Code>") {
		t.Errorf("badly signed GET on a foreign bucket = %d %s, want 403 SignatureDoesNotMatch", code, b)
	}
}

// sender sends method on path to storage.googleapis.com; each opt changes
// the request before it is sent.
type sender func(method, path string, opts ...func(*http.Request)) (int, string)

// workloadSender returns a sender that sends as a Workload caller, through
// the Google front end's workload Service endpoint, with no Authorization
// header unless an opt adds one.
func workloadSender(t *testing.T, inst *emutest.Instance) sender {
	t.Helper()
	workload := inst.Endpoint(frontend.WorkloadEndpoint)
	if workload == "" {
		t.Fatal("no workload Service endpoint")
	}
	client := &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: inst.Internal().Env.CA.Pool(), ServerName: "storage.googleapis.com"},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, workload)
		},
	}}
	return func(method, path string, opts ...func(*http.Request)) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, "https://storage.googleapis.com"+path, nil)
		for _, opt := range opts {
			opt(req)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
}
