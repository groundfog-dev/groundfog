package iam_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/linuxuser586/gcpemu/internal/config"
	"github.com/linuxuser586/gcpemu/internal/emu"
	"github.com/linuxuser586/gcpemu/internal/frontend"
)

// lockedBuffer is a bytes.Buffer safe for the Instance's log to write to
// while the test reads it.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// tokenGrant posts form to oauth2.googleapis.com/token through the Google
// front end's Service endpoint addr, and returns the status and body.
func tokenGrant(t *testing.T, inst *testInstance, addr string, form url.Values) (int, map[string]any) {
	t.Helper()
	c := &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: inst.Env.CA.Pool(), ServerName: "oauth2.googleapis.com"},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}}
	resp, err := c.PostForm("https://oauth2.googleapis.com/token", form)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// TestRefreshGrantWorkloadCaller is ADR 0092 on the OAuth2 refresh token
// grant (#1284). gcpemu issues no refresh tokens, so every one it takes
// is a name, not a credential. Under enforce a Workload caller is refused
// all of them with Google's answer for a refresh token it didn't issue;
// under audit it gets its token and the would-be refusal is logged; under
// off nothing changes. Host clients, such as the Web console's policy
// simulator, keep the grant in every mode.
func TestRefreshGrantWorkloadCaller(t *testing.T) {
	log := &lockedBuffer{}
	inst := startIAMLog(t, log, enforce)
	host, workload := inst.Endpoint(frontend.Endpoint), inst.Endpoint(frontend.WorkloadEndpoint)
	if workload == "" || workload == host {
		t.Fatalf("workload Service endpoint %q, Host endpoint %q", workload, host)
	}
	grant := func(rt string) url.Values {
		return url.Values{"grant_type": {"refresh_token"}, "refresh_token": {rt}}
	}
	tokens := []string{"x", "user:a@example.com", "serviceAccount:sa@p.iam.gserviceaccount.com", "b@example.com"}

	for _, rt := range tokens {
		code, body := tokenGrant(t, inst, workload, grant(rt))
		if code != http.StatusBadRequest || body["error"] != "invalid_grant" || body["error_description"] != "Bad Request" {
			t.Errorf("enforce, workload, %q: %d %v", rt, code, body)
		}
		if _, ok := body["access_token"]; ok {
			t.Errorf("enforce, workload, %q: minted a token", rt)
		}
		if code, body := tokenGrant(t, inst, host, grant(rt)); code != http.StatusOK || body["access_token"] == nil {
			t.Errorf("enforce, Host client, %q: %d %v", rt, code, body)
		}
	}
	// The grant's existing refusals keep their own messages.
	if code, body := tokenGrant(t, inst, workload, url.Values{"grant_type": {"refresh_token"}}); code != http.StatusBadRequest || body["error"] != "invalid_request" {
		t.Errorf("enforce, workload, no refresh_token: %d %v", code, body)
	}
	if code, body := tokenGrant(t, inst, workload, grant("1//google")); code != http.StatusBadRequest || !strings.Contains(body["error_description"].(string), "Foreign credentials") {
		t.Errorf("enforce, workload, Google-issued: %d %v", code, body)
	}
	if strings.Contains(log.String(), "refresh token grant") {
		t.Errorf("enforce logged a would-be refusal:\n%s", log.String())
	}

	authz := inst.Env.Auth.(*emu.PolicyAuthorizer)
	authz.SetMode(config.IAMAudit)
	if code, body := tokenGrant(t, inst, workload, grant("serviceAccount:sa@p.iam.gserviceaccount.com")); code != http.StatusOK || body["access_token"] == nil {
		t.Errorf("audit, workload: %d %v", code, body)
	}
	if l := log.String(); !strings.Contains(l, "iam audit: would refuse: a Workload caller used the refresh token grant") ||
		!strings.Contains(l, "serviceAccount:sa@p.iam.gserviceaccount.com") {
		t.Errorf("audit logged no would-be refusal naming the Principal:\n%s", l)
	}

	authz.SetMode(config.IAMOff)
	before := strings.Count(log.String(), "would refuse")
	if code, body := tokenGrant(t, inst, workload, grant("x")); code != http.StatusOK || body["access_token"] == nil {
		t.Errorf("off, workload: %d %v", code, body)
	}
	if strings.Count(log.String(), "would refuse") != before {
		t.Errorf("off logged a would-be refusal:\n%s", log.String())
	}
}
