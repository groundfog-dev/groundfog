package ar_test

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/google/go-containerregistry/pkg/v1/remote"

	"github.com/linuxuser586/gcpemu/emutest"
	"github.com/linuxuser586/gcpemu/internal/config"
	"github.com/linuxuser586/gcpemu/internal/emu"
)

// FR-AR-003, ADR 0092: on the loopback listener a request without
// credentials, or with the owner token, is the Default principal at every
// IAM level, as on the API gateway; credentials that fail are refused
// only under enforce. The --ar-bind listener (and LANHandler, which
// --gfe-bind serves) takes neither, at any level (ADR 0011).
func TestRegistryDefaultPrincipalByListener(t *testing.T) {
	for _, mode := range []string{config.IAMOff, config.IAMAudit, config.IAMEnforce} {
		t.Run(mode, func(t *testing.T) {
			e := start(t, emutest.WithIAMMode(mode), emutest.WithConfig(func(c *config.Config) { c.ARBind = []string{"127.0.0.1"} }))
			e.createRepo(testLoc, "images")
			img, _ := random.Image(128, 1)
			if err := remote.Write(e.ref(testProject+"/images/app:v1"), img, remote.WithAuth(&authn.Basic{Username: "oauth2accesstoken", Password: e.accessToken()})); err != nil {
				t.Fatalf("push with an access token: %v", err)
			}
			lan := e.inst.Endpoint("ar-lan")
			hc := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: e.inst.Internal().Env.CA.Pool()}}}
			listeners := []struct {
				name string
				base string
				lan  bool
			}{
				{"loopback", "http://" + e.registry(), false},
				{"ar-bind", "https://" + lan, true},
			}
			creds := []struct {
				name string
				set  func(*http.Request)
				// ok on loopback; every credential is refused on a LAN listener.
				ok bool
			}{
				{"none", func(*http.Request) {}, true},
				{"bearer owner", func(r *http.Request) { r.Header.Set("Authorization", "Bearer owner") }, true},
				{"basic owner", func(r *http.Request) { r.SetBasicAuth("oauth2accesstoken", "owner") }, true},
				{"unknown bearer", func(r *http.Request) { r.Header.Set("Authorization", "Bearer not-a-token") }, mode != config.IAMEnforce},
				{"unknown basic", func(r *http.Request) { r.SetBasicAuth("oauth2accesstoken", "not-a-token") }, mode != config.IAMEnforce},
			}
			for _, l := range listeners {
				for _, c := range creds {
					req, _ := http.NewRequest(http.MethodGet, l.base+"/v2/"+testProject+"/images/app/manifests/v1", nil)
					req.Header.Set("Accept", "application/vnd.docker.distribution.manifest.v2+json")
					c.set(req)
					resp, err := hc.Do(req)
					if err != nil {
						t.Fatal(err)
					}
					resp.Body.Close()
					want := http.StatusUnauthorized
					if c.ok && !l.lan {
						want = http.StatusOK
					}
					if resp.StatusCode != want {
						t.Errorf("%s, %s: manifest = %d, want %d", l.name, c.name, resp.StatusCode, want)
					}
				}
				// The token endpoint hands a caller without credentials the
				// owner token on loopback, and nothing on a LAN listener.
				resp, err := hc.Get(l.base + "/v2/token?scope=repository:" + testProject + "/images/app:pull")
				if err != nil {
					t.Fatal(err)
				}
				var tok struct{ Token, AccessToken string }
				_ = json.NewDecoder(resp.Body).Decode(&tok)
				resp.Body.Close()
				if l.lan {
					if resp.StatusCode != http.StatusUnauthorized {
						t.Errorf("%s: token without credentials = %d, want 401", l.name, resp.StatusCode)
					}
				} else if resp.StatusCode != http.StatusOK || tok.Token != "owner" {
					t.Errorf("%s: token without credentials = %d %+v, want 200 owner", l.name, resp.StatusCode, tok)
				}
				// So does the password grant with the owner token.
				form := url.Values{"grant_type": {"password"}, "username": {"oauth2accesstoken"}, "password": {"owner"}}
				if resp, err = hc.PostForm(l.base+"/v2/token", form); err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				want := http.StatusOK
				if l.lan {
					want = http.StatusUnauthorized
				}
				if resp.StatusCode != want {
					t.Errorf("%s: password grant with owner = %d, want %d", l.name, resp.StatusCode, want)
				}
			}
		})
	}
}

// Under enforce, host tools pull and push without credentials as the
// Default principal, which IAM then checks as usual: a deny policy on it
// gets the Bearer challenge, so a client can log in and retry. Credentials
// that are sent but fail are refused.
func TestRegistryEnforceWithoutCredentials(t *testing.T) {
	e := start(t, emutest.WithIAMMode(config.IAMEnforce))
	e.createRepo(testLoc, "images")
	e.createRepo(testLoc, "locked")
	def := e.inst.Internal().Config.DefaultPrincipal

	// crane push and crane digest, no credentials.
	img, _ := random.Image(128, 1)
	ref := e.ref(testProject + "/images/app:v1")
	if err := remote.Write(ref, img); err != nil {
		t.Fatalf("push without credentials: %v", err)
	}
	e.inst.Internal().Log.Clear()
	if _, err := remote.Head(ref); err != nil {
		t.Fatalf("digest without credentials: %v", err)
	}
	var logged bool
	for _, en := range e.inst.Internal().Log.Entries("ar") {
		if strings.Contains(en.Method, "/manifests/v1") && en.Status == http.StatusOK {
			logged = true
			if en.Principal != def {
				t.Errorf("logged principal = %q, want %q", en.Principal, def)
			}
		}
	}
	if !logged {
		t.Error("manifest request not in the request log")
	}

	// By a real registry hostname, as the loopback Google front end pipes it.
	req, _ := http.NewRequest(http.MethodGet, "http://"+e.registry()+"/v2/"+testProject+"/images/app/manifests/v1", nil)
	req.Host = testLoc + "-docker.pkg.dev"
	req.Header.Set("Accept", "application/vnd.docker.distribution.manifest.v2+json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("pull by registry hostname without credentials = %d", resp.StatusCode)
	}

	// GET /v2/ still challenges, so clients fetch a token first.
	if resp, err = http.Get("http://" + e.registry() + "/v2/"); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || !strings.HasPrefix(resp.Header.Get("WWW-Authenticate"), "Bearer ") {
		t.Errorf("ping without credentials = %d %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
	}

	// A deny policy on the Default principal: challenged, not DENIED.
	parent := e.inst.GatewayURL() + "/iam/v2/policies/" + url.PathEscape("cloudresourcemanager.googleapis.com/projects/"+testProject) + "/denypolicies"
	body, _ := json.Marshal(map[string]any{"rules": []any{map[string]any{"denyRule": map[string]any{
		"deniedPrincipals":  []string{"principal://goog/subject/" + strings.TrimPrefix(def, "user:")},
		"deniedPermissions": []string{"artifactregistry.googleapis.com/repositories.uploadArtifacts"},
		"denialCondition":   map[string]any{"expression": `resource.name.endsWith("/repositories/locked")`},
	}}}})
	if resp, err = http.Post(parent+"?policyId=locked", "application/json", bytes.NewReader(body)); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create deny policy = %d", resp.StatusCode)
	}
	if resp, err = http.Post("http://"+e.registry()+"/v2/"+testProject+"/locked/app/blobs/uploads/", "", nil); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(resp.Header.Get("WWW-Authenticate"), `scope="repository:`+testProject+`/locked/app:push,pull"`) {
		t.Errorf("denied push without credentials = %d %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
	}
	// An empty Bearer token is no credentials, as on the gateway.
	for _, h := range []string{"Bearer ", "bearer"} {
		req, _ := http.NewRequest(http.MethodPost, "http://"+e.registry()+"/v2/"+testProject+"/locked/app/blobs/uploads/", nil)
		req.Header.Set("Authorization", h)
		if resp, err = http.DefaultClient.Do(req); err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized || !strings.HasPrefix(resp.Header.Get("WWW-Authenticate"), "Bearer ") {
			t.Errorf("denied push with Authorization %q = %d %q", h, resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
		}
	}
	if err := remote.Write(e.ref(testProject+"/locked/app:v1"), img); !isStatus(err, http.StatusUnauthorized) {
		t.Errorf("crane push to a denied repository = %v", err)
	}
	if err := remote.Write(e.ref(testProject+"/images/app:v2"), img); err != nil {
		t.Errorf("push elsewhere without credentials: %v", err)
	}

	// Credentials that fail are refused.
	k, _ := rsa.GenerateKey(rand.Reader, 2048)
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	stray, _ := json.Marshal(map[string]string{
		"type": "service_account", "client_email": "nobody@" + testProject + ".iam.gserviceaccount.com",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
	})
	for name, a := range map[string]authn.Authenticator{
		"unknown access token": &authn.Basic{Username: "oauth2accesstoken", Password: "not-a-token"},
		"unknown bearer":       &authn.Bearer{Token: "not-a-token"},
		"stray key":            &authn.Basic{Username: "_json_key", Password: string(stray)},
	} {
		if _, err := remote.Head(ref, remote.WithAuth(a)); !isStatus(err, http.StatusUnauthorized) {
			t.Errorf("%s: digest = %v, want 401", name, err)
		}
	}
	// And the owner token is the Default principal.
	if _, err := remote.Head(ref, remote.WithAuth(&authn.Basic{Username: "oauth2accesstoken", Password: "owner"})); err != nil {
		t.Errorf("digest as oauth2accesstoken:owner: %v", err)
	}
}

// accessToken is an access token for the Default principal from the
// emulator's IAM, which authenticates on every listener.
func (e *env) accessToken() string {
	e.t.Helper()
	svc, ok := e.inst.Internal().Env.Lookup("iam")
	if !ok {
		e.t.Fatal("iam service not running")
	}
	tok, _, err := svc.(emu.ServiceAccountKeys).AccessToken(e.ctx, emu.Principal(e.inst.Internal().Config.DefaultPrincipal))
	if err != nil {
		e.t.Fatal(err)
	}
	return tok
}

// The registry never mirrors itself: a mirror request (path form or ns)
// or a remote repository whose upstream is a loopback address on the
// registry's port would fetch from the loopback listener without
// credentials, as the Default principal (ADR 0092), and so read any
// repository past the caller's own IAM check.
func TestRegistryRefusesToMirrorItself(t *testing.T) {
	e := start(t, emutest.WithIAMMode(config.IAMEnforce))
	e.createRepo(testLoc, "images")
	img, _ := random.Image(128, 1)
	if err := remote.Write(e.ref(testProject+"/images/app:v1"), img); err != nil {
		t.Fatal(err)
	}
	svc, _ := e.inst.Internal().Env.Lookup("iam")
	nobody, _, err := svc.(emu.ServiceAccountKeys).AccessToken(e.ctx, "serviceAccount:nobody@"+testProject+".iam.gserviceaccount.com")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := strings.Cut(e.registry(), ":")
	get := func(path string) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, "http://"+e.registry()+path, nil)
		req.Header.Set("Authorization", "Bearer "+nobody)
		req.Header.Set("Accept", "application/vnd.docker.distribution.manifest.v2+json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := get("/v2/" + testProject + "/images/app/manifests/v1"); code != http.StatusForbidden {
		t.Fatalf("direct pull by an account without roles = %d, want 403", code)
	}
	for _, p := range []string{
		"/v2/127.0.0.1:" + port + "/" + testProject + "/images/app/manifests/v1",
		"/v2/localhost:" + port + "/" + testProject + "/images/app/manifests/v1",
		"/v2/" + testProject + "/images/app/manifests/v1?ns=localhost:" + port,
		"/v2/" + testProject + "/images/app/manifests/v1?ns=127.0.0.1:" + port,
	} {
		if code := get(p); code == http.StatusOK {
			t.Errorf("GET %s by an account without roles = 200", p)
		}
	}
	// A remote repository pointed at the registry itself serves nothing.
	if _, err := e.createModeRepo("loop", customRemote("http://127.0.0.1:"+port+"/"+testProject+"/images")); err != nil {
		t.Fatalf("create remote: %v", err)
	}
	if _, err := remote.Image(e.ref(testProject + "/loop/app:v1")); err == nil {
		t.Error("pull through a remote repository upstream of the registry itself succeeded")
	}
	// So does one that reaches it by an address selfHost can't recognise:
	// the registry's own upstream fetches are never the Default principal.
	if _, err := e.createModeRepo("loop2", customRemote("http://0.0.0.0:"+port+"/"+testProject+"/images")); err != nil {
		t.Fatalf("create remote: %v", err)
	}
	if _, err := remote.Image(e.ref(testProject + "/loop2/app:v1")); err == nil {
		t.Error("pull through a remote repository upstream of 0.0.0.0 succeeded")
	}
}
