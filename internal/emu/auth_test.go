package emu

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/linuxuser586/gcpemu/internal/apierr"
	"github.com/linuxuser586/gcpemu/internal/clock"
	"github.com/linuxuser586/gcpemu/internal/config"
	"github.com/linuxuser586/gcpemu/internal/store"
)

type denyAll struct{}

func (denyAll) Allowed(context.Context, Principal, string, string) bool { return false }

// TestAuthorizerModes is FR-IAM-004: off allows silently, audit allows
// and logs the permission real IAM would deny, enforce denies.
func TestAuthorizerModes(t *testing.T) {
	ctx := WithPrincipal(context.Background(), "user:eve@example.com")
	for _, mode := range []string{config.IAMOff, config.IAMAudit, config.IAMEnforce} {
		var log strings.Builder
		a := NewPolicyAuthorizer(mode, slog.New(slog.NewTextHandler(&log, nil)))
		a.Install(nil, denyAll{})
		err := a.Check(ctx, "storage.objects.get", "//storage.googleapis.com/projects/_/buckets/b")
		logged := strings.Contains(log.String(), "would deny") && strings.Contains(log.String(), "permission=storage.objects.get") &&
			strings.Contains(log.String(), "principal=user:eve@example.com") && strings.Contains(log.String(), "buckets/b")
		switch mode {
		case config.IAMOff:
			if err != nil || log.Len() != 0 {
				t.Errorf("off: %v, log %q", err, log.String())
			}
		case config.IAMAudit:
			if err != nil || !logged {
				t.Errorf("audit: %v, log %q", err, log.String())
			}
		case config.IAMEnforce:
			if e := apierr.From(err); err == nil || e.HTTP() != 403 || e.Reason != "IAM_PERMISSION_DENIED" {
				t.Errorf("enforce: %v", err)
			}
		}
	}
}

// TestEnsureProject is FR-CORE-020: projects are auto-created with a
// deterministic number unless --strict-projects requires them to be
// declared.
func TestEnsureProject(t *testing.T) {
	newEnv := func(strict bool, declared ...string) *Env {
		cfg := config.Defaults()
		cfg.StrictProjects, cfg.Projects = strict, declared
		return &Env{Config: &cfg, Store: store.NewMemory(), Clock: clock.Real{}}
	}
	e := newEnv(false)
	if err := e.EnsureProject("auto-created-1"); err != nil {
		t.Fatal(err)
	}
	if err := e.EnsureProject("Bad_ID"); apierr.From(err).HTTP() != 400 {
		t.Errorf("invalid ID: %v", err)
	}
	var rec struct{ ProjectNumber string }
	_ = e.Store.View(func(tx store.Tx) error { return store.GetJSON(tx, projectsNS, "auto-created-1", &rec) })
	var again struct{ ProjectNumber string }
	e2 := newEnv(false)
	_ = e2.EnsureProject("auto-created-1")
	_ = e2.Store.View(func(tx store.Tx) error { return store.GetJSON(tx, projectsNS, "auto-created-1", &again) })
	if rec.ProjectNumber == "" || rec.ProjectNumber != again.ProjectNumber {
		t.Errorf("project numbers %q, %q", rec.ProjectNumber, again.ProjectNumber)
	}

	s := newEnv(true, "declared-proj")
	if err := s.EnsureProject("declared-proj"); err != nil {
		t.Errorf("declared: %v", err)
	}
	err := s.EnsureProject("undeclared-proj")
	if e := apierr.From(err); err == nil || e.HTTP() != 404 || e.Reason != "PROJECT_NOT_FOUND" {
		t.Errorf("undeclared in strict mode: %v", err)
	}
}

// allButPublic allows every Principal but allUsers.
type allButPublic struct{}

func (allButPublic) Allowed(_ context.Context, p Principal, _, _ string) bool { return p != AllUsers }

// TestWorkloadCallerWithoutCredentials is ADR 0092: a Workload caller's
// request without credentials is the Default principal, whom IAM allows,
// yet under enforce Check refuses it as UNAUTHENTICATED with reason
// CREDENTIALS_MISSING. Audit allows it and logs the would-be refusal once
// per request; off allows it silently. A Workload caller that signed in,
// and a request without credentials from anyone else, are checked as usual.
func TestWorkloadCallerWithoutCredentials(t *testing.T) {
	const perm, res = "storage.buckets.list", "//cloudresourcemanager.googleapis.com/projects/p"
	missing := WithNoCredentials(WithWorkloadCaller(WithPrincipal(context.Background(), "user:dev@example.com")))
	for _, mode := range []string{config.IAMOff, config.IAMAudit, config.IAMEnforce} {
		var log strings.Builder
		a := NewPolicyAuthorizer(mode, slog.New(slog.NewTextHandler(&log, nil)))
		a.Install(nil, allButPublic{})
		err := a.Check(missing, perm, res)
		err2 := a.Check(missing, perm, res)
		logged := strings.Count(log.String(), "Workload caller sent no credentials")
		switch mode {
		case config.IAMOff:
			if err != nil || log.Len() != 0 {
				t.Errorf("off: %v, log %q", err, log.String())
			}
		case config.IAMAudit:
			if err != nil || err2 != nil || logged != 1 || !strings.Contains(log.String(), "permission="+perm) {
				t.Errorf("audit: %v %v, log %q", err, err2, log.String())
			}
		case config.IAMEnforce:
			e := apierr.From(err)
			if err == nil || e.HTTP() != 401 || e.Reason != "CREDENTIALS_MISSING" ||
				e.Message != "Request is missing required authentication credential. Expected OAuth 2 access token, login cookie or other valid authentication credential." {
				t.Errorf("enforce: %v", err)
			}
		}
	}
	a := NewPolicyAuthorizer(config.IAMEnforce, slog.New(slog.DiscardHandler))
	a.Install(nil, allButPublic{})
	if err := a.Check(WithWorkloadCaller(WithPrincipal(context.Background(), "serviceAccount:sa@p.iam.gserviceaccount.com")), perm, res); err != nil {
		t.Errorf("signed-in Workload caller: %v", err)
	}
	if err := a.Check(WithPrincipal(context.Background(), "user:dev@example.com"), perm, res); err != nil {
		t.Errorf("Host client without credentials: %v", err)
	}
}

// publicOnly grants perm to allUsers only, as a public bucket's policy does.
type publicOnly struct{ perm string }

func (e publicOnly) Allowed(_ context.Context, p Principal, perm, _ string) bool {
	return p == AllUsers && perm == e.perm
}

// TestWorkloadCallerReadsPublicData: as on GCP, a request without
// credentials may do what allUsers may, even under enforce (ADR 0092).
func TestWorkloadCallerReadsPublicData(t *testing.T) {
	ctx := WithNoCredentials(WithWorkloadCaller(WithPrincipal(context.Background(), "user:dev@example.com")))
	a := NewPolicyAuthorizer(config.IAMEnforce, slog.New(slog.DiscardHandler))
	a.Install(nil, publicOnly{"storage.objects.get"})
	if err := a.Check(ctx, "storage.objects.get", "//storage.googleapis.com/projects/_/buckets/pub/objects/o"); err != nil {
		t.Errorf("public read: %v", err)
	}
	if e := apierr.From(a.Check(ctx, "storage.objects.delete", "//storage.googleapis.com/projects/_/buckets/pub/objects/o")); e.Reason != "CREDENTIALS_MISSING" {
		t.Errorf("delete without credentials: %v", e)
	}
}
