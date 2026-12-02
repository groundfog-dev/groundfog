package ar

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"

	"github.com/linuxuser586/gcpemu/internal/apierr"
	"github.com/linuxuser586/gcpemu/internal/clock"
	"github.com/linuxuser586/gcpemu/internal/config"
	"github.com/linuxuser586/gcpemu/internal/emu"
	"github.com/linuxuser586/gcpemu/internal/lanbind"
)

// TestLANNotLocal is #497: an --ar-bind address that isn't the Instance's
// is skipped with a warning that, in a container, names the cause and the
// fix, and on the host is unchanged.
func TestLANNotLocal(t *testing.T) {
	const ip = "192.0.2.1" // TEST-NET-1: never an address of this host
	if l, err := net.Listen("tcp", ip+":0"); err == nil {
		l.Close()
		t.Skip(ip + " is an address of this host")
	}
	for _, tc := range []struct {
		where       lanbind.Where
		want, avoid string
	}{
		{lanbind.Bridge, "not an address of this container", "may not"},
		{lanbind.Unconfirmed, "may not be an address of this container", ""},
		{lanbind.Host, "cannot serve the registry", "container"},
	} {
		var out strings.Builder
		cfg := config.Defaults()
		cfg.ARBind = []string{ip}
		s := &Service{env: &emu.Env{
			Config:       &cfg,
			Log:          slog.New(slog.NewTextHandler(&out, nil)),
			LANBindWhere: func(context.Context) lanbind.Where { return tc.where },
		}}
		if srvs := s.startLAN(context.Background(), 0, http.NotFoundHandler()); len(srvs) != 0 {
			t.Errorf("%v: served %d listeners", tc.where, len(srvs))
		}
		log := out.String()
		if !strings.Contains(log, "level=WARN") || !strings.Contains(log, tc.want) {
			t.Errorf("%v: log lacks %q:\n%s", tc.where, tc.want, log)
		}
		if tc.avoid != "" && strings.Contains(log, tc.avoid) {
			t.Errorf("%v: log has %q:\n%s", tc.where, tc.avoid, log)
		}
		if tc.where != lanbind.Host && !strings.Contains(log, "--network host") {
			t.Errorf("%v: log lacks the fix:\n%s", tc.where, log)
		}
		if tc.where != lanbind.Host && strings.Contains(log, "port taken") {
			t.Errorf("%v: log blames the port:\n%s", tc.where, log)
		}
	}
}

// authnErr is an Authorizer whose Authenticate fails with err.
type authnErr struct {
	emu.Authorizer
	err error
}

func (a authnErr) Authenticate(context.Context, string) (emu.Principal, error) {
	return "", a.err
}

// A LAN token endpoint that cannot verify a token, because only an
// unreachable Linked Instance could have issued it (ADR 0027), answers 503
// UNAVAILABLE as the guard does, not 401 (#1262).
func TestLANTokenUnavailable(t *testing.T) {
	down := apierr.New(codes.Unavailable, "Linked Instance office is unreachable")
	s := &Service{env: &emu.Env{Auth: authnErr{err: down}, Clock: clock.Real{}}}
	lan := context.WithValue(context.Background(), lanKey{}, true)
	for _, tc := range []struct {
		name string
		req  func() *http.Request
	}{
		{"bearer", func() *http.Request {
			r := httptest.NewRequest(http.MethodGet, "https://10.0.0.2:5000/v2/token", nil)
			r.Header.Set("Authorization", "Bearer tok")
			return r
		}},
		{"refresh_token", func() *http.Request {
			r := httptest.NewRequest(http.MethodPost, "https://10.0.0.2:5000/v2/token",
				strings.NewReader(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"tok"}}.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			return r
		}},
	} {
		w := httptest.NewRecorder()
		s.token(w, tc.req().WithContext(lan))
		if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "UNAVAILABLE") ||
			!strings.Contains(w.Body.String(), "office") {
			t.Errorf("%s: token = %d %s", tc.name, w.Code, w.Body)
		}
	}
}
