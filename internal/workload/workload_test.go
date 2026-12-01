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
// the Default principal (ADR 0092).
func TestRegistryProxyCredentials(t *testing.T) {
	var got []string
	reg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Get("Authorization"))
	}))
	defer reg.Close()
	addr := strings.TrimPrefix(reg.URL, "http://")

	for _, tc := range []struct {
		name, token, sent string
		wantCode          int
		wantAuth          string // what the registry saw; "" for not forwarded
	}{
		{"token added", "tok", "", http.StatusOK, "Bearer tok"},
		{"own credentials kept", "tok", "Basic dXNlcjpwYXNz", http.StatusOK, "Basic dXNlcjpwYXNz"},
		{"own credentials without a token", "", "Basic dXNlcjpwYXNz", http.StatusOK, "Basic dXNlcjpwYXNz"},
		{"no token, no credentials", "", "", http.StatusUnauthorized, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got = nil
			p := httptest.NewServer(workload.RegistryProxy(addr, func(*http.Request) string { return tc.token }))
			defer p.Close()
			req, _ := http.NewRequest(http.MethodGet, p.URL+"/v2/p/r/i/manifests/v1", nil)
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
			if len(got) != 1 || got[0] != tc.wantAuth {
				t.Errorf("registry saw %q, want %q", got, tc.wantAuth)
			}
		})
	}
}
