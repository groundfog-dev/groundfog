package ar

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"

	"github.com/linuxuser586/gcpemu/internal/apierr"
	"github.com/linuxuser586/gcpemu/internal/config"
	"github.com/linuxuser586/gcpemu/internal/emu"
)

// checkErr is an Authorizer whose Check fails with err.
type checkErr struct {
	emu.Authorizer
	err error
}

func (c checkErr) Check(context.Context, string, string) error { return c.err }
func (checkErr) Mode() string                                  { return config.IAMEnforce }

// authorize challenges only a denial, and only for a caller who could sign
// in as someone else: the Default principal (ADR 0092). Any other failure
// of the IAM check is reported as it is, so a client neither loops on
// challenges nor reads "unauthorized" for an unreachable Linked Instance.
func TestAuthorizeChallengesOnlyDenial(t *testing.T) {
	denied := apierr.PermissionDenied("denied")
	down := apierr.New(codes.Unavailable, "Linked Instance office is unreachable")
	for _, tc := range []struct {
		name, auth string
		err        error
		want       int
		challenge  bool
	}{
		{"denied, no credentials", "", denied, http.StatusUnauthorized, true},
		{"denied, owner", "Bearer owner", denied, http.StatusUnauthorized, true},
		{"denied, signed in", "Bearer tok", denied, http.StatusForbidden, false},
		{"unavailable, no credentials", "", down, http.StatusServiceUnavailable, false},
		{"unavailable, owner", "Bearer owner", down, http.StatusServiceUnavailable, false},
		{"unavailable, signed in", "Bearer tok", down, http.StatusServiceUnavailable, false},
	} {
		s := &Service{env: &emu.Env{Auth: checkErr{err: tc.err}}}
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:5000/v2/p/r/i/manifests/v1", nil)
		if tc.auth != "" {
			r.Header.Set("Authorization", tc.auth)
		}
		w := httptest.NewRecorder()
		tgt := &target{ref: repoRef{Project: "p", Location: "us-central1", Repo: "r"}, img: "i", name: "p/r/i"}
		if s.authorize(w, r, tgt, permDownload) {
			t.Fatalf("%s: authorized", tc.name)
		}
		c := w.Header().Get("WWW-Authenticate")
		if w.Code != tc.want || strings.HasPrefix(c, "Bearer ") != tc.challenge {
			t.Errorf("%s: %d %q, want %d (challenge %v)", tc.name, w.Code, c, tc.want, tc.challenge)
		}
		if tc.err == down && !strings.Contains(w.Body.String(), "office is unreachable") {
			t.Errorf("%s: body %s does not name the link", tc.name, w.Body.String())
		}
	}
}
