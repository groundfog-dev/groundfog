package ar

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/linuxuser586/gcpemu/internal/config"
	"github.com/linuxuser586/gcpemu/internal/emu"
)

// iamOff is an Authorizer that only reports IAM as off.
type iamOff struct{ emu.Authorizer }

func (iamOff) Mode() string { return config.IAMOff }

// The registry refuses its own upstream fetches when they carry no
// credentials (or the owner token), so it never serves itself as the
// Default principal. Another Instance's fetch is another matter: one
// Instance's registry may be another's remote or mirror upstream.
func TestUpstreamFetchMark(t *testing.T) {
	self := &Service{env: &emu.Env{Auth: iamOff{}}, upstream: newUpstreamClient(time.Now)}
	other := newUpstreamClient(time.Now)
	if self.upstream.mark == "" || self.upstream.mark == other.mark {
		t.Fatalf("marks %q and %q: want distinct and non-empty", self.upstream.mark, other.mark)
	}
	for _, tc := range []struct {
		name, mark, auth string
		served           bool
	}{
		{"own fetch, no credentials", self.upstream.mark, "", false},
		{"own fetch, owner", self.upstream.mark, "Bearer owner", false},
		{"own fetch, a token", self.upstream.mark, "Bearer tok", true},
		{"another Instance's fetch", other.mark, "", true},
		{"no mark", "", "", true},
	} {
		served := false
		h := self.withRegistryAuth(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served = true }))
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4561/v2/p/r/i/manifests/v1", nil)
		if tc.mark != "" {
			r.Header.Set(upstreamFetchHeader, tc.mark)
		}
		if tc.auth != "" {
			r.Header.Set("Authorization", tc.auth)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if served != tc.served {
			t.Errorf("%s: served = %v (status %d), want %v", tc.name, served, w.Code, tc.served)
		}
	}
}
