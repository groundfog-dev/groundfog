// Package frontend is the emulator's "Google front end": a TLS terminator
// that lets unmodified clients reach emulated services by their real
// hostnames (storage.googleapis.com, pubsub.googleapis.com,
// LOCATION-docker.pkg.dev, ...) over HTTPS, HTTP/2 and gRPC (FR-INT-007,
// FR-CORE-043).
//
// # Design
//
// The Google front end is a TCP listener in the emulator process (Service
// endpoint "frontend", dynamic port unless --port frontend=N). For each
// connection it completes a TLS handshake with a certificate issued by the
// instance's local CA (env.CA) for the requested SNI, offering ALPN "h2"
// and "http/1.1", then passes the decrypted byte stream unchanged to:
//
//   - the Artifact Registry listener for LOCATION-docker.pkg.dev, or
//   - the API gateway for every other name, in process (SetGateway), so
//     the API gateway knows the client used HTTPS and services render
//     https links (#440).
//
// Both backends speak HTTP/1.1 and prior-knowledge h2c, so whichever
// protocol the client negotiated works end to end, including gRPC,
// streaming and trailers, and the Host / :authority header arrives
// untouched; the gateway's host routing (emu.Router Mount hosts) then
// picks the service. Only names the emulator serves get a certificate:
// the gateway's mounted hosts and LOCATION-docker.pkg.dev. A connection
// without SNI (a client dialing an IP address, such as kube-apiserver
// calling an admission webhook) gets a certificate for "localhost" and
// every IP address of the host, which includes the container networks'
// gateway addresses.
//
// Port 443 is reached from containers through small TCP relays rather
// than by binding it on the host (which needs root): the GKE node agent
// listens on 169.254.169.254:443 in every node, and the host-mode
// container (internal/hostmode) listens on its own address. Both resolve
// the served names to themselves with the DNS Relay in this package.
//
// A second listener, the workload Service endpoint ("frontend-workload"),
// serves the same names to the Workload front-end relays of GKE nodes and
// the Cloud Build agent (ADR 0092).
// Every connection on it is a Workload caller's: the API gateway marks its
// requests so, and registry hostnames go to the registry's workload Service
// endpoint ("ar-workload"). Host mode and kube-apiserver's webhook calls
// keep the "frontend" endpoint, which carries Host clients' traffic.
package frontend

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	goruntime "runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/linuxuser586/gcpemu/internal/emu"
)

// Endpoint is the Google front end's name in emu.Endpoints (and netplane.Addr).
const Endpoint = "frontend"

// WorkloadEndpoint is the name of the Google front end's workload Service
// endpoint, which marks every connection as a Workload caller's (ADR 0092).
const WorkloadEndpoint = "frontend-workload"

// RegistryWorkloadEndpoint is the name of Artifact Registry's workload
// Service endpoint, to which WorkloadEndpoint sends registry hostnames.
const RegistryWorkloadEndpoint = "ar-workload"

// registrySuffix marks Artifact Registry Docker hosts (LOCATION-docker.pkg.dev).
const registrySuffix = "-docker.pkg.dev"

// Normalize lower-cases a DNS name and strips the trailing dot.
func Normalize(name string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
}

// IsRegistryHost reports whether name is an Artifact Registry Docker host,
// LOCATION-docker.pkg.dev.
func IsRegistryHost(name string) bool {
	n := Normalize(name)
	loc, ok := strings.CutSuffix(n, registrySuffix)
	return ok && loc != "" && !strings.Contains(loc, ".")
}

// Serves reports whether name is served by the frontend given the
// gateway's mounted hosts.
func Serves(hosts []string, name string) bool {
	n := Normalize(name)
	if IsRegistryHost(n) {
		return true
	}
	for _, h := range hosts {
		if h == n {
			return true
		}
	}
	return false
}

// Frontend is the TLS-terminating front end.
type Frontend struct {
	env   *emu.Env
	hosts func() []string
	// containerized is emu.Env.Containerized, which relayable asks,
	// replaced in tests.
	containerized func(ctx context.Context) bool
	// goos, listen, relayRuntime, newRelay and relayRetry are how
	// StartLAN binds the --gfe-bind addresses and relays those it may
	// not (lanrelay.go), replaced in tests.
	goos         string
	listen       func(network, addr string) (net.Listener, error)
	relayRuntime func(ctx context.Context) (vm bool, err error)
	newRelay     func() lanRelay
	relayRetry   []time.Duration
	// serveGateway serves a connection in the API gateway (SetGateway),
	// a Workload caller's when workload is set.
	serveGateway func(ctx context.Context, c net.Conn, workload bool) error
	// ctx is cancelled by Close, abandoning hand-offs not yet accepted.
	ctx    context.Context
	cancel context.CancelFunc

	mu        sync.Mutex
	ln        net.Listener
	wln       net.Listener // the workload Service endpoint
	conns     map[net.Conn]struct{}
	lan       []*http.Server // --gfe-bind listeners and the relay's ingress (lan.go)
	lanAddrs  []string       // the --gfe-bind addresses served, directly or relayed
	relay     lanRelay       // the LAN front-end relay, once it serves
	relayStop context.CancelFunc
	relayDone chan struct{}
	closed    bool
	wg        sync.WaitGroup
}

// New returns a frontend serving the names hosts returns (the gateway's
// mounted hosts) plus LOCATION-docker.pkg.dev.
func New(env *emu.Env, hosts func() []string) *Frontend {
	ctx, cancel := context.WithCancel(context.Background())
	f := &Frontend{env: env, hosts: hosts, conns: map[net.Conn]struct{}{}, containerized: env.Containerized,
		goos: goruntime.GOOS, listen: net.Listen, relayRetry: relayRetry, ctx: ctx, cancel: cancel}
	f.relayRuntime, f.newRelay = f.containerRuntime, f.containerRelay
	return f
}

// SetGateway makes the frontend hand API gateway connections to serve
// (Gateway.ServeFrontend) instead of dialing the "gateway" endpoint, where
// they look like direct plain-HTTP clients. Without it (tests building a
// Frontend alone) the frontend dials the endpoint. Call it before Start.
func (f *Frontend) SetGateway(serve func(ctx context.Context, c net.Conn, workload bool) error) {
	f.serveGateway = serve
}

// Hosts returns the exact hostnames served (registry hosts match by
// pattern; see IsRegistryHost).
func (f *Frontend) Hosts() []string {
	if f.hosts == nil {
		return nil
	}
	out := append([]string(nil), f.hosts()...)
	sort.Strings(out)
	return out
}

// Serves reports whether the frontend serves name.
func (f *Frontend) Serves(name string) bool { return Serves(f.Hosts(), name) }

// Start opens the listeners on the configured bind address and records the
// "frontend" and "frontend-workload" endpoints. A dynamic port comes from
// --port-range, except in a Containerized Instance, whose published range
// ports forwarding rules and LoadBalancer Services need (ADR 0012). The
// port is settled before the endpoint is recorded, so it never moves.
func (f *Frontend) Start() error {
	keeps := sync.OnceValue(f.keepsRange)
	listen := func(name string) (net.Listener, error) {
		port := f.env.Config.Port(name)
		l, err := f.env.ListenBind(port, port != 0 || !keeps())
		if err != nil {
			return nil, fmt.Errorf("Google front end listen %s: %w", net.JoinHostPort(f.env.Config.Bind, strconv.Itoa(port)), err)
		}
		return l, nil
	}
	l, err := listen(Endpoint)
	if err != nil {
		return err
	}
	wl, err := listen(WorkloadEndpoint)
	if err != nil {
		l.Close()
		return err
	}
	f.mu.Lock()
	f.ln, f.wln = l, wl
	f.mu.Unlock()
	f.env.Endpoints.Set(Endpoint, l.Addr().String())
	f.env.Endpoints.Set(WorkloadEndpoint, wl.Addr().String())
	f.wg.Add(2)
	go f.serve(l, false)
	go f.serve(wl, true)
	return nil
}

// keepsRange is emu.Env.KeepsPortRange, asked once per Start.
func (f *Frontend) keepsRange() bool { return f.env.KeepsPortRange(f.ctx) }

// Addr returns the listener address ("" before Start).
func (f *Frontend) Addr() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ln == nil {
		return ""
	}
	return f.ln.Addr().String()
}

// Close stops the listener and open connections, and the --gfe-bind
// listeners (StopLAN), allowing a relay left up to 30s to be removed. The
// Instance calls StopLAN first, with its Teardown's ctx.
func (f *Frontend) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	f.StopLAN(ctx)
	cancel()
	f.mu.Lock()
	f.closed = true
	f.cancel()
	if f.ln != nil {
		f.ln.Close()
	}
	if f.wln != nil {
		f.wln.Close()
	}
	for c := range f.conns {
		c.Close()
	}
	f.mu.Unlock()
	f.wg.Wait()
	return nil
}

func (f *Frontend) track(c net.Conn, add bool) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if add {
		if f.closed {
			return false
		}
		f.conns[c] = struct{}{}
	} else {
		delete(f.conns, c)
	}
	return true
}

// serve accepts connections on l, a Workload caller's when workload is set.
func (f *Frontend) serve(l net.Listener, workload bool) {
	defer f.wg.Done()
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		if !f.track(c, true) {
			c.Close()
			return
		}
		f.wg.Add(1)
		go func() {
			defer f.wg.Done()
			defer f.track(c, false)
			f.handle(c, workload)
		}()
	}
}

// TLSConfig returns the server TLS configuration (exported for tests and
// for in-process listeners that want the same certificates).
func (f *Frontend) TLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion:     tls.VersionTLS12,
		NextProtos:     []string{"h2", "http/1.1"},
		GetCertificate: f.certificate,
	}
}

// certificate issues (cached) certificates for served names.
func (f *Frontend) certificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	if f.env.CA == nil {
		return nil, errors.New("Google front end: no certificate authority")
	}
	name := Normalize(hello.ServerName)
	if name == "" {
		names := ipNames()
		// Containers reach the frontend at the VM relay's address, which
		// is not the host's (ADR 0005).
		if c := f.env.Containers; c != nil {
			if ip := c.RelayIP(); ip != "" {
				names = append(names, ip)
			}
		}
		return f.env.CA.ServerCert(names...)
	}
	if !f.Serves(name) {
		return nil, fmt.Errorf("Google front end: %s is not served by this emulator", name)
	}
	return f.env.CA.ServerCert(name)
}

// ipNames returns "localhost" and every IP address of the host.
func ipNames() []string {
	out := []string{"localhost", "127.0.0.1", "::1"}
	addrs, _ := net.InterfaceAddrs()
	seen := map[string]bool{"127.0.0.1": true, "::1": true}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			s := n.IP.String()
			if !seen[s] && !n.IP.IsLinkLocalUnicast() {
				seen[s] = true
				out = append(out, s)
			}
		}
	}
	sort.Strings(out[3:])
	return out
}

// registryAddr returns the Artifact Registry listener's address when it
// serves name, else "": its workload Service endpoint for a Workload caller.
func (f *Frontend) registryAddr(name string, workload bool) string {
	if !IsRegistryHost(name) {
		return ""
	}
	if workload {
		return f.env.Endpoints.Get(RegistryWorkloadEndpoint)
	}
	return f.env.Endpoints.Get("ar")
}

func (f *Frontend) handle(raw net.Conn, workload bool) {
	defer raw.Close()
	tc := tls.Server(raw, f.TLSConfig())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	err := tc.HandshakeContext(ctx)
	cancel()
	if err != nil {
		f.env.Log.Debug("Google front end: handshake failed", "remote", raw.RemoteAddr().String(), "err", err)
		return
	}
	target := f.registryAddr(tc.ConnectionState().ServerName, workload)
	switch {
	case target != "":
	case f.serveGateway != nil:
		if err := f.serveGateway(f.ctx, tc, workload); err != nil {
			f.env.Log.Debug("Google front end: API gateway not serving", "err", err)
		}
		return
	default:
		if target = f.env.Endpoints.Get("gateway"); target == "" {
			return
		}
	}
	up, err := net.DialTimeout("tcp", target, 5*time.Second)
	if err != nil {
		f.env.Log.Warn("Google front end: backend unreachable", "target", target, "err", err)
		return
	}
	if !f.track(up, true) {
		up.Close()
		return
	}
	defer f.track(up, false)
	Pipe(tc, up)
}

// Pipe copies between client and server in both directions. When the
// server side ends, the client gets a half-close and the connection is
// torn down shortly after; a client half-close is passed on and the
// server may keep answering.
func Pipe(client, server net.Conn) {
	up := make(chan struct{})
	go func() {
		_, _ = io.Copy(server, client)
		closeWrite(server)
		close(up)
	}()
	_, _ = io.Copy(client, server)
	closeWrite(client)
	select {
	case <-up:
	case <-time.After(5 * time.Second):
	}
	client.Close()
	server.Close()
}

func closeWrite(c net.Conn) {
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
}

// RelayOption changes how Relay logs or dials.
type RelayOption func(*relayOptions)

type relayOptions struct {
	log  *UpstreamLog
	dial func(network, addr string, timeout time.Duration) (net.Conn, error)
}

// RelayLog makes Relay write its upstream problems to u, whose Prefix
// names the relay in the convention of the binary it runs in. Without it
// they go to stderr, prefixed "relay".
func RelayLog(u *UpstreamLog) RelayOption {
	return func(o *relayOptions) { o.log = u }
}

// Relay accepts TCP connections on l and pipes each to target (used by
// the in-container 443 relays). A dial to target that fails or is slow is
// an upstream problem (UpstreamLog). It returns when l is closed.
func Relay(l net.Listener, target string, opts ...RelayOption) error {
	o := relayOptions{dial: net.DialTimeout}
	for _, opt := range opts {
		opt(&o)
	}
	if o.log == nil {
		o.log = &UpstreamLog{Prefix: "relay"}
	}
	for {
		c, err := l.Accept()
		if err != nil {
			return err
		}
		go func() {
			start := o.log.Start()
			u, err := o.dial("tcp", target, 10*time.Second)
			o.log.Done(start, target, "", err)
			if err != nil {
				c.Close()
				return
			}
			Pipe(c, u)
		}()
	}
}
