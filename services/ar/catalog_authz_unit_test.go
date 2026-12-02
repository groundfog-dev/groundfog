package ar

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"cloud.google.com/go/artifactregistry/apiv1/artifactregistrypb"

	"google.golang.org/grpc/codes"

	"github.com/linuxuser586/gcpemu/internal/apierr"
	"github.com/linuxuser586/gcpemu/internal/config"
	"github.com/linuxuser586/gcpemu/internal/emu"
	"github.com/linuxuser586/gcpemu/internal/store"
)

// check is a permission on a resource.
type check struct{ perm, res string }

// grants is an IAM evaluator that allows exactly the granted checks and
// refuses the denied ones, as a Deny policy would. It counts every allow
// check.
type grants struct {
	mu     sync.Mutex
	allow  map[check]bool
	deny   map[check]bool
	checks map[check]int
}

func newGrants() *grants {
	return &grants{allow: map[check]bool{}, deny: map[check]bool{}, checks: map[check]int{}}
}

func (g *grants) grant(perm, res string) *grants  { g.allow[check{perm, res}] = true; return g }
func (g *grants) denyOn(perm, res string) *grants { g.deny[check{perm, res}] = true; return g }

func (g *grants) Allowed(_ context.Context, _ emu.Principal, perm, res string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.checks[check{perm, res}]++
	return g.allow[check{perm, res}]
}

func (g *grants) Denied(_ context.Context, _ emu.Principal, perm, res string) (string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.deny[check{perm, res}] {
		return "policies/locked", true
	}
	return "", false
}

// catalogFixture is a service holding images in three repositories of two
// projects, plus one in another location, checked by g at level mode.
type catalogFixture struct {
	s       *Service
	g       *grants
	denials []emu.Denial
}

var (
	repoA1 = repoRef{"proj-a", "us-central1", "one"}
	repoA2 = repoRef{"proj-a", "us-central1", "two"}
	repoB  = repoRef{"proj-b", "us-central1", "three"}
	repoA4 = repoRef{"proj-a", "europe-west1", "four"}
)

func newCatalogFixture(t *testing.T, mode string, g *grants) *catalogFixture {
	t.Helper()
	s := startedService(t)
	f := &catalogFixture{s: s, g: g}
	a := emu.NewPolicyAuthorizer(mode, slog.New(slog.NewTextHandler(io.Discard, nil)))
	a.Install(nil, g)
	a.OnDeny(func(d emu.Denial) { f.denials = append(f.denials, d) })
	s.env.Auth = a
	images := map[repoRef][]string{repoA1: {"app", "web"}, repoA2: {"db"}, repoB: {"api"}, repoA4: {"eu"}}
	err := s.env.Store.Update(func(tx store.Tx) error {
		for ref, imgs := range images {
			if err := putRepo(tx, ref, &artifactregistrypb.Repository{Format: artifactregistrypb.Repository_DOCKER}); err != nil {
				return err
			}
			for _, img := range imgs {
				if err := putManifest(tx, ref, img, &manifestRec{Digest: "sha256:" + strings.Repeat("a", 64)}); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// serve calls GET url on the registry as a signed-in service account.
func (f *catalogFixture) serve(url string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, url, nil)
	r.Header.Set("Authorization", "Bearer tok")
	r = r.WithContext(emu.WithPrincipal(r.Context(), "serviceAccount:sa@proj-a.iam.gserviceaccount.com"))
	w := httptest.NewRecorder()
	f.s.serveRegistry(w, r)
	return w
}

// get calls GET target on the catalog by the loopback address and returns
// the listed names and the Link header.
func (f *catalogFixture) get(t *testing.T, target string) ([]string, string) {
	t.Helper()
	w := f.serve("http://127.0.0.1:5000" + target)
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s = %d %s", target, w.Code, w.Body)
	}
	var body struct {
		Repositories []string `json:"repositories"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Repositories == nil {
		t.Fatalf("GET %s body %s: %v", target, w.Body, err)
	}
	return body.Repositories, w.Header().Get("Link")
}

func projectResource(p string) string { return crmRoot + p }

// Under enforce, a caller who holds no role sees an empty catalog, not 403.
func TestCatalogEnforceNoRoleIsEmpty(t *testing.T) {
	f := newCatalogFixture(t, config.IAMEnforce, newGrants())
	if got, _ := f.get(t, "/v2/_catalog"); len(got) != 0 {
		t.Errorf("catalog = %v, want []", got)
	}
}

// Under enforce, a repository is listed only when the caller may get its
// project and download from it; the project is checked once per request.
func TestCatalogEnforceNeedsProjectAndRepository(t *testing.T) {
	g := newGrants().
		grant(permProjectGet, projectResource("proj-a")).grant(permDownload, repoA1.resource()).
		// Download on proj-b's repository, but not get on proj-b.
		grant(permDownload, repoB.resource())
	f := newCatalogFixture(t, config.IAMEnforce, g)
	got, _ := f.get(t, "/v2/_catalog")
	if want := []string{"proj-a/one/app", "proj-a/one/web"}; !slices.Equal(got, want) {
		t.Errorf("catalog = %v, want %v", got, want)
	}
	if n := g.checks[check{permProjectGet, projectResource("proj-a")}]; n != 1 {
		t.Errorf("proj-a checked %d times, want once", n)
	}
}

// A Deny policy on downloadArtifacts hides the repository from a caller
// who otherwise holds it.
func TestCatalogEnforceDenyPolicyHides(t *testing.T) {
	g := newGrants().grant(permProjectGet, projectResource("proj-a")).
		grant(permDownload, repoA1.resource()).grant(permDownload, repoA2.resource())
	g.denyOn(permDownload, repoA2.resource())
	f := newCatalogFixture(t, config.IAMEnforce, g)
	got, _ := f.get(t, "/v2/_catalog")
	if want := []string{"proj-a/one/app", "proj-a/one/web"}; !slices.Equal(got, want) {
		t.Errorf("catalog = %v, want %v", got, want)
	}
}

// Under audit, and with IAM off, the catalog lists everything; audit logs
// a denial for each failed check.
func TestCatalogAuditAndOffListEverything(t *testing.T) {
	all := []string{"proj-a/four/eu", "proj-a/one/app", "proj-a/one/web", "proj-a/two/db", "proj-b/three/api"}
	for _, mode := range []string{config.IAMAudit, config.IAMOff} {
		f := newCatalogFixture(t, mode, newGrants())
		if got, _ := f.get(t, "/v2/_catalog"); !slices.Equal(got, all) {
			t.Errorf("%s: catalog = %v, want %v", mode, got, all)
		}
		var logged []string
		for _, d := range f.denials {
			logged = append(logged, d.Permission+" "+d.Resource)
		}
		slices.Sort(logged)
		var want []string
		if mode == config.IAMAudit {
			want = []string{
				permDownload + " " + repoA4.resource(), permDownload + " " + repoA1.resource(),
				permDownload + " " + repoB.resource(), permDownload + " " + repoA2.resource(),
				permProjectGet + " " + projectResource("proj-a"), permProjectGet + " " + projectResource("proj-b"),
			}
			slices.Sort(want)
		}
		if !slices.Equal(logged, want) {
			t.Errorf("%s: denials = %v, want %v", mode, logged, want)
		}
	}
}

// Paging counts only visible names: following Link with n=1 visits each
// visible name once, and never names a hidden one as last.
func TestCatalogPagesVisibleNames(t *testing.T) {
	g := newGrants().grant(permProjectGet, projectResource("proj-a")).grant(permProjectGet, projectResource("proj-b")).
		grant(permDownload, repoA1.resource()).grant(permDownload, repoB.resource())
	f := newCatalogFixture(t, config.IAMEnforce, g)
	var seen []string
	target := "/v2/_catalog?n=1"
	for range 10 {
		got, link := f.get(t, target)
		seen = append(seen, got...)
		if link == "" {
			break
		}
		next, ok := strings.CutPrefix(link, "<")
		next, _, _ = strings.Cut(next, ">")
		if !ok || !strings.Contains(next, "n=1") {
			t.Fatalf("Link = %q", link)
		}
		target = next
	}
	if want := []string{"proj-a/one/app", "proj-a/one/web", "proj-b/three/api"}; !slices.Equal(seen, want) {
		t.Errorf("paged = %v, want %v", seen, want)
	}
	if _, link := f.get(t, "/v2/_catalog?n=2"); link != `</v2/_catalog?n=2&last=proj-a/one/web>; rel="next"` {
		t.Errorf("n=2 Link = %q", link)
	}
}

// In Host mode only the hostname's location is listed, still filtered.
func TestCatalogHostModeFilters(t *testing.T) {
	g := newGrants().grant(permProjectGet, projectResource("proj-a")).grant(permDownload, repoA4.resource()).
		grant(permDownload, repoA1.resource())
	f := newCatalogFixture(t, config.IAMEnforce, g)
	w := f.serve("http://europe-west1-docker.pkg.dev/v2/_catalog")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `["proj-a/four/eu"]`) {
		t.Errorf("Host mode catalog = %d %s", w.Code, w.Body)
	}
}

// A failure other than a denial, such as an unreachable Linked Instance,
// is reported rather than shortening the list.
func TestCatalogReportsCheckFailure(t *testing.T) {
	f := newCatalogFixture(t, config.IAMEnforce, newGrants())
	f.s.env.Auth = checkErr{err: apierr.New(codes.Unavailable, "Linked Instance office is unreachable")}
	w := f.serve("http://127.0.0.1:5000/v2/_catalog")
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "office is unreachable") {
		t.Errorf("catalog = %d %s", w.Code, w.Body)
	}
}
