// Package workload holds what the emulator gives the containers that run
// users' code as on GCP, GKE pods and Build steps, so that unmodified
// clients reach the Instance by real hostname as a service account: the
// metadata and registry proxies their Sidecar agents serve, the DNS
// answers that send Google hostnames to the Sidecar agent's :443 relay to
// the Google front end, and the names of the Instance CA bundle and its
// variables.
package workload

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/linuxuser586/gcpemu/internal/frontend"
)

// The Instance CA bundle in a workload container, and the system bundle
// it replaces.
const (
	CABundleKey      = "ca-certificates.crt"
	CABundleDir      = "/etc/gcpemu/certs"
	CABundlePath     = CABundleDir + "/" + CABundleKey
	SystemBundlePath = "/etc/ssl/certs/ca-certificates.crt"
)

// CAEnvVars are set to the bundle path in every workload container: Go
// and OpenSSL, Python requests and Node.js read them.
var CAEnvVars = []string{"SSL_CERT_FILE", "REQUESTS_CA_BUNDLE", "NODE_EXTRA_CA_CERTS"}

// MetadataHostEnv tells Google client libraries (Go, Python, Java, Node)
// that they run on GCE, so they use the metadata server without probing.
// On GCP the probe is reliable because machines report a Google DMI
// product name; emulated ones cannot, and a probe racing a still-starting
// DNS would make a process decide once and for all that it has no
// credentials.
const MetadataHostEnv = "GCE_METADATA_HOST"

// MetadataProxy forwards metadata requests to the emulator at
// base/md/<caller IP>/<path>, where the caller's address picks its
// identity. It does not add X-Forwarded-For (the metadata server rejects
// requests that carry it, like GCE's) and drops Authorization.
func MetadataProxy(base string) http.Handler {
	u, _ := url.Parse(base)
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			src, _, _ := net.SplitHostPort(pr.In.RemoteAddr)
			pr.Out.URL.Scheme = u.Scheme
			pr.Out.URL.Host = u.Host
			pr.Out.URL.Path = u.Path + "/md/" + src + pr.In.URL.Path
			pr.Out.URL.RawPath = ""
			pr.Out.Host = u.Host
			pr.Out.Header.Del("Authorization")
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			http.Error(w, "metadata server unavailable: "+err.Error(), http.StatusServiceUnavailable)
		},
	}
}

// RegistryProxy forwards registry requests to Artifact Registry at
// registry (host:port, plain HTTP), adding the access token token returns
// for the request when it carries no Authorization of its own. A request
// with neither is answered with a Basic challenge, never forwarded bare:
// Artifact Registry's loopback listener would take it as the Default
// principal (ADR 0093), so the workload would act with its rights instead
// of its service account's. A client with credentials of its own (a Build
// step's docker login) retries with them. Mirror pulls are the exception
// (mirrorRequest): they need no credentials, so a node still pulls its
// system images while its account has no token.
func RegistryProxy(registry string, token func(*http.Request) string) http.Handler {
	if registry == "" {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "Artifact Registry is not running", http.StatusServiceUnavailable)
		})
	}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = "http"
			pr.Out.URL.Host = registry
			pr.Out.Host = registry
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			tok := token(r)
			if tok == "" && mirrorRequest(r, registry) {
				rp.ServeHTTP(w, r)
				return
			}
			if tok == "" {
				w.Header().Set("Docker-Distribution-API-Version", "registry/2.0")
				w.Header().Set("WWW-Authenticate", `Basic realm="gcpemu"`)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"errors":[{"code":"UNAUTHORIZED","message":"no access token for the workload's service account"}]}`)
				return
			}
			r = r.Clone(r.Context())
			r.Header.Set("Authorization", "Bearer "+tok)
		}
		rp.ServeHTTP(w, r)
	})
}

// mirrorRequest reports whether Artifact Registry at registry serves r from
// its pull-through mirror, which needs no credentials at any IAM level:
// containerd's ns parameter, or the first path segment, names a registry
// other than an Artifact Registry host or the registry itself. The rule
// is services/ar's mirrorTarget, with its pkg.dev check (any
// *-docker.pkg.dev host). A loopback host is never a mirror request here:
// a pod picks its image's host, and the registry's loopback address,
// which the proxy doesn't know, would be served from a repository as the
// Default principal (ADR 0093). Mirroring a node's own loopback means
// nothing anyway.
func mirrorRequest(r *http.Request, registry string) bool {
	upstream := func(h string) bool { return !arHost(h) && !loopbackHost(h) && !strings.EqualFold(h, registry) }
	if ns := r.URL.Query().Get("ns"); ns != "" {
		return upstream(ns)
	}
	name, ok := strings.CutPrefix(r.URL.Path, "/v2/")
	seg, _, found := strings.Cut(name, "/")
	return ok && found && (strings.ContainsAny(seg, ".:") || seg == "localhost") && upstream(seg)
}

// arHost reports whether host[:port] is an Artifact Registry Docker host.
func arHost(host string) bool {
	return strings.HasSuffix(strings.ToLower(hostOnly(host)), "-docker.pkg.dev")
}

// loopbackHost reports whether host[:port] is localhost or a loopback
// address.
func loopbackHost(host string) bool {
	h := strings.ToLower(hostOnly(host))
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(strings.Trim(h, "[]"))
	return ip != nil && ip.IsLoopback()
}

func hostOnly(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return host
}

// TokenSource caches the access token served as JSON at URL, as the
// metadata server serves it.
type TokenSource struct {
	URL string

	mu  sync.Mutex
	tok string
	exp time.Time
}

// Token returns the cached token, fetching a new one shortly before it
// expires; "" when none can be had.
func (t *TokenSource) Token() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.tok != "" && time.Now().Before(t.exp) {
		return t.tok
	}
	resp, err := http.Get(t.URL)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var v struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&v) != nil {
		return ""
	}
	t.tok = v.AccessToken
	t.exp = time.Now().Add(time.Duration(max(v.ExpiresIn-60, 30)) * time.Second)
	return t.tok
}

// DNSAnswer returns the names a workload's DNS relay answers with addr,
// where its Sidecar agent serves: metadata.google.internal, and, when the
// Sidecar agent relays to the Google front end, the front end's hostnames and every
// LOCATION-docker.pkg.dev. Other names resolve as usual.
func DNSAnswer(frontendHosts []string, relaysFrontend bool, addr net.IP) func(string) net.IP {
	hosts := map[string]bool{}
	for _, h := range frontendHosts {
		hosts[frontend.Normalize(h)] = true
	}
	return func(name string) net.IP {
		switch {
		case name == "metadata.google.internal" || name == "metadata":
			return addr
		case relaysFrontend && (hosts[name] || frontend.IsRegistryHost(name)):
			return addr
		}
		return nil
	}
}
