package workload_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/linuxuser586/gcpemu/internal/workload"
)

// The registry proxy adds the workload's access token to a request without
// credentials. When it has none, it challenges rather than forwarding the
// request bare, which Artifact Registry's loopback listener would take as
// the Default principal (ADR 0095).
func TestRegistryProxyCredentials(t *testing.T) {
	var got []string
	reg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Get("Authorization"))
	}))
	defer reg.Close()
	addr := strings.TrimPrefix(reg.URL, "http://")

	const repo = "/v2/p/r/i/manifests/v1"
	const bare = "(none)" // forwarded without credentials
	for _, tc := range []struct {
		name, path, token, sent string
		wantCode                int
		wantAuth                string // what the registry saw; "" for not forwarded
	}{
		{"token added", repo, "tok", "", http.StatusOK, "Bearer tok"},
		{"own credentials kept", repo, "tok", "Basic dXNlcjpwYXNz", http.StatusOK, "Basic dXNlcjpwYXNz"},
		{"own credentials without a token", repo, "", "Basic dXNlcjpwYXNz", http.StatusOK, "Basic dXNlcjpwYXNz"},
		{"no token, no credentials", repo, "", "", http.StatusUnauthorized, ""},
		// Mirror pulls need no credentials (services/ar mirror.go), so
		// they still work while the account has no token.
		{"mirror by ns", "/v2/library/busybox/manifests/latest?ns=docker.io", "", "", http.StatusOK, bare},
		{"mirror by path", "/v2/docker.io/library/busybox/manifests/latest", "", "", http.StatusOK, bare},
		{"mirror token still added", "/v2/library/busybox/manifests/latest?ns=docker.io", "tok", "", http.StatusOK, "Bearer tok"},
		{"pkg.dev by ns", "/v2/p/r/i/manifests/v1?ns=us-central1-docker.pkg.dev", "", "", http.StatusUnauthorized, ""},
		{"pkg.dev by path", "/v2/us-central1-docker.pkg.dev/p/r/i/manifests/v1", "", "", http.StatusUnauthorized, ""},
		{"registry itself by ns", "/v2/p/r/i/manifests/v1?ns=REGISTRY", "", "", http.StatusUnauthorized, ""},
		// A pod picks the image's host, so ns can name the registry's
		// loopback address, which the proxy doesn't know: no loopback
		// host is a mirror request.
		{"loopback by ns", "/v2/p/r/i/manifests/v1?ns=127.0.0.1:4561", "", "", http.StatusUnauthorized, ""},
		{"localhost by ns", "/v2/p/r/i/manifests/v1?ns=localhost:4561", "", "", http.StatusUnauthorized, ""},
		{"ipv6 loopback by ns", "/v2/p/r/i/manifests/v1?ns=[::1]:4561", "", "", http.StatusUnauthorized, ""},
		{"loopback by path", "/v2/127.0.0.1:4561/p/r/i/manifests/v1", "", "", http.StatusUnauthorized, ""},
		{"localhost by path", "/v2/localhost/p/r/i/manifests/v1", "", "", http.StatusUnauthorized, ""},
		{"ping", "/v2/", "", "", http.StatusUnauthorized, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got = nil
			p := httptest.NewServer(workload.RegistryProxy(addr, func(*http.Request) string { return tc.token }))
			defer p.Close()
			req, _ := http.NewRequest(http.MethodGet, p.URL+strings.ReplaceAll(tc.path, "REGISTRY", addr), nil)
			if tc.sent != "" {
				req.Header.Set("Authorization", tc.sent)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != tc.wantCode {
				t.Errorf("status = %d, want %d", resp.StatusCode, tc.wantCode)
			}
			if tc.wantAuth == "" {
				if len(got) != 0 {
					t.Errorf("forwarded with %q", got)
				}
				if c := resp.Header.Get("WWW-Authenticate"); !strings.HasPrefix(c, "Basic ") {
					t.Errorf("challenge = %q, want Basic", c)
				}
				return
			}
			if tc.wantAuth == bare {
				tc.wantAuth = ""
			}
			if len(got) != 1 || got[0] != tc.wantAuth {
				t.Errorf("registry saw %q, want %q", got, tc.wantAuth)
			}
		})
	}
}
