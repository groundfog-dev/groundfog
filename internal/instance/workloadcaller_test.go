package instance

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/linuxuser586/gcpemu/internal/apierr"
	"github.com/linuxuser586/gcpemu/internal/config"
	"github.com/linuxuser586/gcpemu/internal/emu"
	"github.com/linuxuser586/gcpemu/internal/frontend"
)

// checkingSvc serves dns.googleapis.com: /check checks a permission for
// the caller and answers with its Principal; /token checks nothing, like
// an OAuth2 or STS token exchange, which takes its credentials in the body.
type checkingSvc struct{ env *emu.Env }

func (s *checkingSvc) Name() string { return "dns" }
func (s *checkingSvc) Register(r emu.Router) error {
	r.Mount("dns", []string{"dns.googleapis.com"}, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if strings.HasSuffix(req.URL.Path, "/check") {
			if err := s.env.Auth.Check(req.Context(), "dns.managedZones.list", "//cloudresourcemanager.googleapis.com/projects/p"); err != nil {
				apierr.Write(w, err)
				return
			}
		}
		_, _ = io.WriteString(w, string(emu.PrincipalFrom(req.Context())))
	}))
	return nil
}
func (s *checkingSvc) Start(context.Context) error { return nil }
func (s *checkingSvc) Stop(context.Context) error  { return nil }
func (s *checkingSvc) Ready() error                { return nil }

// allButPublic allows every Principal but allUsers.
type allButPublic struct{}

func (allButPublic) Allowed(_ context.Context, p emu.Principal, _, _ string) bool {
	return p != emu.AllUsers
}

type oneToken struct{}

func (oneToken) Authenticate(_ context.Context, tok string) (emu.Principal, error) {
	if tok == "sa-token" {
		return "serviceAccount:app@p.iam.gserviceaccount.com", nil
	}
	return "", emu.ErrUnknownToken
}

// TestWorkloadCallersSignIn is ADR 0092 on the API gateway: under enforce,
// a request on the Google front end's workload Service endpoint with no
// credentials, or with the owner token, is refused 401 CREDENTIALS_MISSING
// by the first permission it needs; one with a token that authenticates is
// its Principal's, and an endpoint that checks nothing (a token exchange)
// still serves it. The same request on the Host clients' Service endpoint is the
// Default principal. Under audit the Workload caller is the Default
// principal, and the would-be refusal is logged.
func TestWorkloadCallersSignIn(t *testing.T) {
	cfg := config.Defaults()
	cfg.Ephemeral = true
	cfg.DataDir = t.TempDir()
	cfg.Services = []string{"dns"}
	cfg.Ports["gateway"] = 0
	cfg.Ports[frontend.Endpoint] = 0
	cfg.IAMMode = config.IAMEnforce
	log := &syncBuffer{}
	var svc *checkingSvc
	in, err := New(&cfg, map[string]Factory{"dns": func(env *emu.Env) emu.Service { svc = &checkingSvc{env: env}; return svc }}, log)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := in.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Shutdown(ctx) })
	authz := in.Env.Auth.(*emu.PolicyAuthorizer)
	authz.Install(oneToken{}, allButPublic{})

	host, workload := in.Env.Endpoints.Get(frontend.Endpoint), in.Env.Endpoints.Get(frontend.WorkloadEndpoint)
	if workload == "" || workload == host {
		t.Fatalf("workload Service endpoint %q, Host endpoint %q", workload, host)
	}
	call := func(addr, path, authz string) (int, string) {
		t.Helper()
		c := &http.Client{Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: in.Env.CA.Pool(), ServerName: "dns.googleapis.com"},
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, addr)
			},
		}}
		req, _ := http.NewRequest("GET", "https://dns.googleapis.com/dns/v1"+path, nil)
		if authz != "" {
			req.Header.Set("Authorization", authz)
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	missing := func(code int, body string) bool {
		var e struct {
			Error struct {
				Status  string `json:"status"`
				Details []struct {
					Reason string `json:"reason"`
				} `json:"details"`
			} `json:"error"`
		}
		_ = json.Unmarshal([]byte(body), &e)
		return code == 401 && e.Error.Status == "UNAUTHENTICATED" && len(e.Error.Details) > 0 && e.Error.Details[0].Reason == "CREDENTIALS_MISSING"
	}

	for _, a := range []string{"", "Bearer owner"} {
		if code, body := call(workload, "/check", a); !missing(code, body) {
			t.Errorf("enforce, workload, %q: %d %s", a, code, body)
		}
		if code, body := call(host, "/check", a); code != 200 || body != cfg.DefaultPrincipal {
			t.Errorf("enforce, Host client, %q: %d %s", a, code, body)
		}
	}
	if code, body := call(workload, "/check", "Bearer sa-token"); code != 200 || body != "serviceAccount:app@p.iam.gserviceaccount.com" {
		t.Errorf("enforce, workload signed in: %d %s", code, body)
	}
	if code, body := call(workload, "/token", ""); code != 200 {
		t.Errorf("enforce, workload, endpoint checking nothing: %d %s", code, body)
	}

	authz.SetMode(config.IAMAudit)
	if code, body := call(workload, "/check", ""); code != 200 || body != cfg.DefaultPrincipal {
		t.Errorf("audit, workload: %d %s", code, body)
	}
	if !strings.Contains(log.String(), "a Workload caller sent no credentials") {
		t.Errorf("audit logged no would-be refusal:\n%s", log.String())
	}
}
