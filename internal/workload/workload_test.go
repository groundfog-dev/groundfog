package workload_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/linuxuser586/gcpemu/internal/workload"
)

// The registry proxy adds the workload's access token to a request without
// credentials, and forwards any other request as it was sent: Artifact
// Registry's workload Service endpoint decides about one without credentials
// (ADR 0092).
func TestRegistryProxyCredentials(t *testing.T) {
	var got []string
	reg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Get("Authorization"))
	}))
	defer reg.Close()
	addr := strings.TrimPrefix(reg.URL, "http://")

	const repo = "/v2/p/r/i/manifests/v1"
	for _, tc := range []struct {
		name, path, token, sent string
		wantAuth                string // what the registry saw
	}{
		{"token added", repo, "tok", "", "Bearer tok"},
		{"own credentials kept", repo, "tok", "Basic dXNlcjpwYXNz", "Basic dXNlcjpwYXNz"},
		{"own credentials without a token", repo, "", "Basic dXNlcjpwYXNz", "Basic dXNlcjpwYXNz"},
		{"no token, no credentials", repo, "", "", ""},
		{"mirror", "/v2/library/busybox/manifests/latest?ns=docker.io", "", "", ""},
		{"ping", "/v2/", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got = nil
			p := httptest.NewServer(workload.RegistryProxy(addr, func(*http.Request) string { return tc.token }))
			defer p.Close()
			req, _ := http.NewRequest(http.MethodGet, p.URL+tc.path, nil)
			if tc.sent != "" {
				req.Header.Set("Authorization", tc.sent)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK || len(got) != 1 || got[0] != tc.wantAuth {
				t.Errorf("status %d, registry saw %q, want %q", resp.StatusCode, got, tc.wantAuth)
			}
		})
	}
}
