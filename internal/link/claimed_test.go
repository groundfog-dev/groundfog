package link_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/linuxuser586/gcpemu/internal/emu"
	"github.com/linuxuser586/gcpemu/internal/link"
)

// A forwarded request keeps its Authorization header only when the API
// gateway marked it as Credentials that the owning Service claimed, for
// the Linked Instance's Service to verify; any other header, whatever its
// scheme, is dropped for the asserted Principal (ADR 0093).
func TestForwardKeepsOnlyClaimedCredentials(t *testing.T) {
	got := make(chan string, 1)
	laptop := newLinked(t, "laptop", "")
	office := newLinked(t, "office", "", func(c *link.Config) {
		c.Serve = func(w http.ResponseWriter, r *http.Request, _, _ string) { got <- r.Header.Get("Authorization") }
	})
	pair(t, laptop, office)
	const sig = "GOOG4-HMAC-SHA256 Credential=GOOG1X/20261203/auto/storage/goog4_request, SignedHeaders=host, Signature=00"
	for _, tc := range []struct {
		authz   string
		claimed bool
		want    string
	}{
		{sig, true, sig},
		{sig, false, ""},
		{"X-HMAC-SHA256 Credential=x", true, "X-HMAC-SHA256 Credential=x"},
		{"Basic !!!", false, ""},
		{"Bearer ya29.token", false, ""},
	} {
		r := httptest.NewRequest(http.MethodGet, "/b/o", nil)
		r.Header.Set("Authorization", tc.authz)
		if tc.claimed {
			r = r.WithContext(emu.WithClaimedCredentials(r.Context()))
		}
		w := httptest.NewRecorder()
		laptop.Forward(w, r, "office", "user:dev@example.com", func(_ http.ResponseWriter, err error) { t.Fatalf("forward: %v", err) }, nil)
		if a := <-got; a != tc.want {
			t.Errorf("%q claimed %v reached the office as %q, want %q", tc.authz, tc.claimed, a, tc.want)
		}
	}
}
