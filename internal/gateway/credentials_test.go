package gateway

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/linuxuser586/gcpemu/internal/config"
	"github.com/linuxuser586/gcpemu/internal/emu"
	"github.com/linuxuser586/gcpemu/internal/reqlog"
)

const (
	credsDefault = "user:default@example.com"
	credsSA      = "serviceAccount:runner@p.iam.gserviceaccount.com"
	credsTok     = "ya29.gcpemu.valid"
	credsSig     = "GOOG4-HMAC-SHA256 Credential=GOOG1EXAMPLE/20261203/auto/storage/goog4_request, SignedHeaders=host, Signature=00"
)

// tokenAuthn knows exactly one access token, credsTok, as credsSA.
type tokenAuthn struct{}

func (tokenAuthn) Authenticate(_ context.Context, tok string) (emu.Principal, error) {
	if tok == credsTok {
		return credsSA, nil
	}
	return "", emu.ErrUnknownToken
}

// signingService is a Service that verifies a request's Credentials itself
// when they are a V4 signature on a path under /xml/, in the Authorization
// header or, without one, in the query string, as Cloud Storage does on
// its XML API (ADR 0093); a query signature "valid" is credsSA's, as the
// handler records for the Request log. Its handler answers with the
// Principal it ran as, marked when the request is a Workload caller's
// without credentials.
type signingService struct{}

func (signingService) Name() string                { return "signer" }
func (signingService) Start(context.Context) error { return nil }
func (signingService) Stop(context.Context) error  { return nil }
func (signingService) Ready() error                { return nil }
func (signingService) Info() any                   { return nil }
func (signingService) Reset(context.Context) error { return nil }
func (signingService) ResetDone()                  {}
func (signingService) Register(r emu.Router) error {
	r.Mount("signer", nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("X-Goog-Signature") == "valid" {
			emu.NotePrincipal(r.Context(), credsSA)
			r = r.WithContext(emu.WithPrincipal(r.Context(), credsSA))
		}
		_, _ = w.Write([]byte(emu.PrincipalFrom(r.Context())))
		if emu.NoCredentials(r.Context()) {
			_, _ = w.Write([]byte(noCredsMark))
		}
	}))
	return nil
}
func (signingService) ClaimsCredentials(r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, "/xml/") {
		return false
	}
	if a := r.Header.Get("Authorization"); a != "" {
		return strings.HasPrefix(a, "GOOG4-")
	}
	return r.URL.Query().Has("X-Goog-Signature")
}

// noCredsMark follows the Principal in signingService's answer to a
// Workload caller's request without credentials.
const noCredsMark = " (no credentials)"

// credsGateway is a gateway under IAM mode that knows credsTok and has
// signingService registered, plus a plain handler at /v1/.
func credsGateway(t *testing.T, mode string) *Gateway {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	auth := emu.NewPolicyAuthorizer(mode, log)
	auth.Install(tokenAuthn{}, nil)
	g := New(&emu.Env{Config: &config.Config{DefaultPrincipal: credsDefault}, Auth: auth, Log: log}, reqlog.New(16, log))
	if err := g.Register(signingService{}); err != nil {
		t.Fatal(err)
	}
	g.Router("plain").Handle("/v1/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(emu.PrincipalFrom(r.Context())))
	}))
	return g
}

// credsREST sends path with the Authorization header authz through g,
// returning the status and body (the Principal the handler ran as).
func credsREST(g *Gateway, path, authz string) (int, string) {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	if authz != "" {
		r.Header.Set("Authorization", authz)
	}
	w := httptest.NewRecorder()
	g.mux.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

// isUnsupportedToken reports whether body is the gateway's refusal of
// failed Credentials.
func isUnsupportedToken(body string) bool {
	var e struct {
		Error struct {
			Status  string
			Details []struct{ Reason, Domain string }
		}
	}
	if json.Unmarshal([]byte(body), &e) != nil || e.Error.Status != "UNAUTHENTICATED" {
		return false
	}
	for _, d := range e.Error.Details {
		if d.Reason == "ACCESS_TOKEN_TYPE_UNSUPPORTED" && d.Domain == "googleapis.com" {
			return true
		}
	}
	return false
}

var failedCreds = []string{"Basic !!!", "Token xyz", "Bearer", "Bearer ", "Basic owner", "Bearer ya29.unknown"}

// Under enforce, failed Credentials of any scheme are refused as an
// unknown Bearer token is; the Bearer scheme is matched in any case, and
// "Bearer owner" is still no credentials (#1264, ADR 0093).
func TestEnforceRefusesFailedCredentials(t *testing.T) {
	g := credsGateway(t, config.IAMEnforce)
	for _, authz := range failedCreds {
		if code, body := credsREST(g, "/v1/things", authz); code != http.StatusUnauthorized || !isUnsupportedToken(body) {
			t.Errorf("%q = %d %s, want 401 ACCESS_TOKEN_TYPE_UNSUPPORTED", authz, code, body)
		}
	}
	for _, authz := range []string{"Bearer " + credsTok, "BEARER " + credsTok, "bEaReR " + credsTok} {
		if code, body := credsREST(g, "/v1/things", authz); code != http.StatusOK || body != credsSA {
			t.Errorf("%q = %d %s, want 200 as %s", authz, code, body, credsSA)
		}
	}
	for _, authz := range []string{"", "Bearer owner", "BEARER owner"} {
		if code, body := credsREST(g, "/v1/things", authz); code != http.StatusOK || body != credsDefault {
			t.Errorf("%q = %d %s, want 200 as the Default principal", authz, code, body)
		}
	}
}

// Under audit and off, failed Credentials are the Default principal's.
func TestFailedCredentialsAreDefaultUnlessEnforced(t *testing.T) {
	for _, mode := range []string{config.IAMAudit, config.IAMOff} {
		g := credsGateway(t, mode)
		for _, authz := range append(failedCreds, credsSig) {
			if code, body := credsREST(g, "/v1/things", authz); code != http.StatusOK || body != credsDefault {
				t.Errorf("%s: %q = %d %s, want 200 as the Default principal", mode, authz, code, body)
			}
		}
	}
}

// A header the route's owning Service claims goes on to it as the
// Default principal's under enforce; the same header anywhere the Service
// doesn't claim it is refused (ADR 0093).
func TestEnforcePassesClaimedCredentials(t *testing.T) {
	g := credsGateway(t, config.IAMEnforce)
	if code, body := credsREST(g, "/signer/xml/obj", credsSig); code != http.StatusOK || body != credsDefault {
		t.Errorf("claimed signature = %d %s, want 200 passed on as the Default principal", code, body)
	}
	for _, path := range []string{"/signer/json/obj", "/v1/things"} {
		if code, body := credsREST(g, path, credsSig); code != http.StatusUnauthorized || !isUnsupportedToken(body) {
			t.Errorf("unclaimed signature on %s = %d %s, want 401 ACCESS_TOKEN_TYPE_UNSUPPORTED", path, code, body)
		}
	}
	if code, body := credsREST(g, "/signer/xml/obj", "Basic !!!"); code != http.StatusUnauthorized {
		t.Errorf("unclaimed Basic on a signing path = %d %s, want 401", code, body)
	}
}

// A request a Linked Instance forwarded keeps its asserted Principal,
// whatever its Authorization header says.
func TestAssertedPrincipalIgnoresCredentials(t *testing.T) {
	g := credsGateway(t, config.IAMEnforce)
	for _, authz := range append(failedCreds, credsSig) {
		ctx := emu.WithAsserted(t.Context(), "office", credsSA)
		p, _, err := g.principal(ctx, authz, nil)
		if err != nil || p != credsSA {
			t.Errorf("forwarded %q = %q, %v; want %s", authz, p, err, credsSA)
		}
	}
}

// Over gRPC, under enforce, failed Credentials of any scheme are refused
// UNAUTHENTICATED with the same reason; no gRPC Service claims a scheme.
func TestEnforceRefusesFailedCredentialsGRPC(t *testing.T) {
	for _, mode := range []string{config.IAMEnforce, config.IAMAudit} {
		g := credsGateway(t, mode)
		conn := serveCreds(t, g)
		for _, authz := range append(failedCreds, credsSig) {
			ctx := metadata.AppendToOutgoingContext(t.Context(), "authorization", authz)
			var hdr metadata.MD
			err := conn.Invoke(ctx, "/test.Creds/Call", &emptypb.Empty{}, &emptypb.Empty{}, grpc.Header(&hdr))
			if mode == config.IAMEnforce {
				s, _ := status.FromError(err)
				if s.Code() != codes.Unauthenticated || !hasReason(s, "ACCESS_TOKEN_TYPE_UNSUPPORTED") {
					t.Errorf("%s: gRPC %q = %v, want UNAUTHENTICATED ACCESS_TOKEN_TYPE_UNSUPPORTED", mode, authz, err)
				}
			} else if err != nil || strings.Join(hdr.Get("principal"), "") != credsDefault {
				t.Errorf("%s: gRPC %q = %v as %v, want served as the Default principal", mode, authz, err, hdr.Get("principal"))
			}
		}
		ctx := metadata.AppendToOutgoingContext(t.Context(), "authorization", "BEARER "+credsTok)
		var hdr metadata.MD
		if err := conn.Invoke(ctx, "/test.Creds/Call", &emptypb.Empty{}, &emptypb.Empty{}, grpc.Header(&hdr)); err != nil || strings.Join(hdr.Get("principal"), "") != credsSA {
			t.Errorf("%s: gRPC BEARER token = %v as %v, want %s", mode, err, hdr.Get("principal"), credsSA)
		}
	}
}

// hasReason reports whether s carries an ErrorInfo with reason.
func hasReason(s *status.Status, reason string) bool {
	for _, d := range s.Details() {
		if e, ok := d.(interface{ GetReason() string }); ok && e.GetReason() == reason {
			return true
		}
	}
	return false
}

// serveCreds serves g's gRPC server with test.Creds/Call, which answers
// with the caller's Principal in the "principal" header.
func serveCreds(t *testing.T, g *Gateway) *grpc.ClientConn {
	t.Helper()
	g.grpc.RegisterService(&grpc.ServiceDesc{
		ServiceName: "test.Creds",
		HandlerType: (*any)(nil),
		Methods: []grpc.MethodDesc{{MethodName: "Call", Handler: func(_ any, ctx context.Context, dec func(any) error, ic grpc.UnaryServerInterceptor) (any, error) {
			in := new(emptypb.Empty)
			if err := dec(in); err != nil {
				return nil, err
			}
			h := func(ctx context.Context, _ any) (any, error) {
				_ = grpc.SetHeader(ctx, metadata.Pairs("principal", string(emu.PrincipalFrom(ctx))))
				return &emptypb.Empty{}, nil
			}
			return ic(ctx, in, &grpc.UnaryServerInfo{FullMethod: "/test.Creds/Call"}, h)
		}}},
	}, struct{}{})
	g.grpcOwners["test.Creds"] = "signer"
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = g.grpc.Serve(lis) }()
	t.Cleanup(g.grpc.Stop)
	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// A request forwarded to a Delegated Project asks the Service that would
// serve it here, about the request as that Service would see it.
func TestForwardedClaims(t *testing.T) {
	g := credsGateway(t, config.IAMEnforce)
	for path, want := range map[string]bool{"/signer/xml/obj": true, "/signer/json/obj": false, "/v1/things": false, "/xml/obj": false} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header.Set("Authorization", credsSig)
		if got := g.forwardedClaims(r); got != want {
			t.Errorf("forwardedClaims(%s) = %v, want %v", path, got, want)
		}
	}
}

// claimLinks delegates every Project as fakeLinks does and records whether
// the request it forwards was marked as carrying claimed Credentials.
type claimLinks struct {
	fakeLinks
	claimed *bool
}

func (l claimLinks) Forward(w http.ResponseWriter, r *http.Request, name, ref string, fail func(http.ResponseWriter, error), done func(*http.Response)) {
	*l.claimed = emu.ClaimedCredentials(r.Context())
	l.fakeLinks.Forward(w, r, name, ref, fail, done)
}

// A request for a Delegated Project whose Credentials the owning Service
// claims is forwarded marked so, and the link keeps them for the Linked
// Instance to verify; under audit, unclaimed Credentials are forwarded
// unmarked, and under enforce they are refused here (ADR 0093).
func TestDelegatedClaimedCredentials(t *testing.T) {
	for _, tc := range []struct {
		mode, authz string
		code        int
		claimed     bool
	}{
		{config.IAMEnforce, credsSig, http.StatusOK, true},
		{config.IAMAudit, credsSig, http.StatusOK, true},
		{config.IAMAudit, "Basic !!!", http.StatusOK, false},
		{config.IAMEnforce, "Basic !!!", http.StatusUnauthorized, false},
	} {
		g := credsGateway(t, tc.mode)
		var claimed bool
		g.SetLinks(claimLinks{fakeLinks{delegated: map[string]string{"team-shared": "office"}}, &claimed})
		r := httptest.NewRequest(http.MethodGet, "/signer/xml/projects/team-shared/obj", nil)
		r.Header.Set("Authorization", tc.authz)
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if w.Code != tc.code || claimed != tc.claimed {
			t.Errorf("%s: %q = %d, claimed %v; want %d, claimed %v (%s)", tc.mode, tc.authz, w.Code, claimed, tc.code, tc.claimed, w.Body)
		}
	}
}

// A signed URL's query signature is Credentials (#1353): a Workload
// caller that sends one where the owning Service claims it is not a
// caller without credentials, locally or for a Delegated Project, under
// enforce. Without one, or where the Service doesn't claim it, the
// request still has no credentials (ADR 0092).
func TestWorkloadCallerClaimedQuerySignature(t *testing.T) {
	const sig = "?X-Goog-Algorithm=GOOG4-HMAC-SHA256&X-Goog-Signature=00"
	serve := func(g *Gateway, target string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, target, nil)
		r = r.WithContext(emu.WithWorkloadCaller(r.Context()))
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		return w
	}
	g := credsGateway(t, config.IAMEnforce)
	for target, want := range map[string]string{
		"/signer/xml/obj" + sig:  credsDefault,
		"/signer/xml/obj":        credsDefault + noCredsMark,
		"/signer/json/obj" + sig: credsDefault + noCredsMark,
	} {
		if w := serve(g, target); w.Code != http.StatusOK || w.Body.String() != want {
			t.Errorf("workload %s = %d %q, want 200 %q", target, w.Code, w.Body, want)
		}
	}

	var claimed bool
	g.SetLinks(claimLinks{fakeLinks{delegated: map[string]string{"team-shared": "office"}}, &claimed})
	if w := serve(g, "/signer/xml/projects/team-shared/obj"+sig); w.Code != http.StatusOK || w.Header().Get("Forwarded-To") != "office" {
		t.Errorf("workload signed URL for a Delegated Project = %d %s, want forwarded to the office", w.Code, w.Body)
	}
	if w := serve(g, "/signer/xml/projects/team-shared/obj"); w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "CREDENTIALS_MISSING") {
		t.Errorf("workload request without credentials for a Delegated Project = %d %s, want 401 CREDENTIALS_MISSING", w.Code, w.Body)
	}
}

// The Request log names the Principal the Service resolved from Credentials
// it claimed, such as a signed URL's signer, rather than the Default
// principal the API gateway passed the request on as (#1353).
func TestRequestLogNamesClaimedSigner(t *testing.T) {
	g := credsGateway(t, config.IAMEnforce)
	for target, want := range map[string]string{
		"/signer/xml/obj?X-Goog-Signature=valid": credsSA,
		"/signer/xml/obj?X-Goog-Signature=bad":   credsDefault,
	} {
		g.log.Clear()
		if code, body := credsREST(g, target, ""); code != http.StatusOK {
			t.Fatalf("%s = %d %s", target, code, body)
		}
		es := g.log.Entries("signer")
		if len(es) != 1 || es[0].Principal != want {
			t.Errorf("%s logged %+v, want one entry naming %s", target, es, want)
		}
	}
}
