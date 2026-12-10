package lb

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	computev1 "google.golang.org/api/compute/v1"

	"github.com/linuxuser586/gcpemu/internal/edgeagent"
	"github.com/linuxuser586/gcpemu/internal/emu"
	"github.com/linuxuser586/gcpemu/internal/runtime"
)

// The Edge relay's route-sync pass holds the edge's lock (and a forwarding
// rule's listener opening holds the data plane's) through container
// runtime and HTTP calls that can take seconds under load. Relayed
// connections, relay dials and health-check probes must not wait on
// either (#1393).

const (
	// lockHeld is how long a test keeps a lock, as a slow pass would.
	lockHeld = 3 * time.Second
	// unblocked is how soon the relayed paths must answer meanwhile.
	unblocked = 100 * time.Millisecond

	relayKey   = "34.120.0.1:80"
	relayAlias = "172.20.255.254:80"
)

// fakeRelay stands in for the Edge relay container: every dial reaches a
// relay port that accepts any request.
type fakeRelay struct{ emu.Containers }

func (fakeRelay) DialContext(context.Context, string, string) (net.Conn, error) {
	c, s := net.Pipe()
	go func() {
		defer s.Close()
		if _, err := bufio.NewReader(s).ReadString('\n'); err != nil {
			return
		}
		_, _ = io.WriteString(s, "OK\n")
		_, _ = io.Copy(io.Discard, s)
	}()
	return c, nil
}

func (fakeRelay) Runtime(context.Context) (*runtime.Manager, error) {
	return nil, errors.New("no runtime in this test")
}

// relayTestEdge returns a data plane whose Edge relay runs, relays the pod
// range 10.4.0.0/14 and maps forwarding rule relayKey to relayAlias, and
// a channel of the connections the rule's listener receives.
func relayTestEdge(t *testing.T) (*dataplane, *edge, chan net.Conn) {
	t.Helper()
	s := &Service{env: &emu.Env{Containers: fakeRelay{}}}
	s.opts.Store(&Options{})
	d := &dataplane{s: s, listeners: map[string]*listener{}, lan: map[string]*lanBinding{}}
	e := newEdge(d)
	d.edge = e
	_, pods, _ := net.ParseCIDR("10.4.0.0/14")

	got := make(chan net.Conn, 1)
	l := &listener{key: relayKey, addr: relayAlias, mode: "edge"}
	l.serve = func(ln net.Listener) {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			got <- c
		}
	}
	d.mu.Lock()
	d.listeners[relayKey] = l
	d.publishRelaysLocked()
	d.mu.Unlock()

	e.mu.Lock()
	e.id, e.ip, e.token = "edge", "172.20.0.2", "token"
	e.pods = []*net.IPNet{pods}
	e.alias[relayKey] = "172.20.255.254"
	e.ports[relayKey] = 80
	e.byAlias[relayAlias] = relayKey
	e.publishLocked()
	e.mu.Unlock()

	t.Cleanup(func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		for _, l := range d.listeners {
			l.close()
		}
	})
	return d, e, got
}

// hold locks mu and releases it after lockHeld; the returned channel
// closes on release.
func hold(t *testing.T, mu *sync.Mutex) <-chan struct{} {
	t.Helper()
	mu.Lock()
	released := make(chan struct{})
	go func() {
		time.Sleep(lockHeld)
		mu.Unlock()
		close(released)
	}()
	t.Cleanup(func() { <-released })
	return released
}

// relayConn opens a connection to the edge ingress as the Edge relay does
// for a client of the forwarding rule: a PROXY v2 header to relayAlias.
func relayConn(t *testing.T, ingress net.Addr) net.Conn {
	t.Helper()
	c, err := net.Dial("tcp", ingress.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	dst, _ := net.ResolveTCPAddr("tcp", relayAlias)
	if err := edgeagent.WriteProxyV2(c, &net.TCPAddr{IP: net.ParseIP("203.0.113.7"), Port: 40000}, dst); err != nil {
		t.Fatal(err)
	}
	return c
}

// TestRelayedAcceptWhileLocked: a relayed connection reaches its
// forwarding rule's listener while a slow pass holds the edge's lock or
// the data plane's.
func TestRelayedAcceptWhileLocked(t *testing.T) {
	for _, tc := range []struct {
		name string
		mu   func(*dataplane) *sync.Mutex
	}{
		{"edge lock", func(d *dataplane) *sync.Mutex { return &d.edge.mu }},
		{"data plane lock", func(d *dataplane) *sync.Mutex { return &d.mu }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, e, got := relayTestEdge(t)
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { ln.Close() })
			go e.serveIngress(ln)

			hold(t, tc.mu(d))
			start := time.Now()
			relayConn(t, ln.Addr())
			select {
			case c := <-got:
				c.Close()
				if waited := time.Since(start); waited > unblocked {
					t.Fatalf("relayed connection reached its listener after %v while the %s was held for %v; want within %v", waited.Round(time.Millisecond), tc.name, lockHeld, unblocked)
				}
			case <-time.After(lockHeld + 2*time.Second):
				t.Fatal("relayed connection never reached its listener")
			}
		})
	}
}

// TestEdgeDialWhileLocked: a relay dial returns while a slow pass holds
// the edge's lock.
func TestEdgeDialWhileLocked(t *testing.T) {
	d, e, _ := relayTestEdge(t)
	hold(t, &e.mu)
	start := time.Now()
	c, err := d.dialContext(context.Background(), "tcp", "10.4.0.5:8080")
	if err != nil {
		t.Fatalf("dial through the Edge relay: %v", err)
	}
	c.Close()
	if waited := time.Since(start); waited > unblocked {
		t.Fatalf("dial through the Edge relay returned after %v while the edge lock was held for %v; want within %v", waited.Round(time.Millisecond), lockHeld, unblocked)
	}
}

// TestHealthChecksWhileEdgeLocked: endpoints behind the Edge relay stay
// HEALTHY while a slow pass holds the edge's lock longer than the health
// check's timeoutSec, and the load balancer still picks them.
func TestHealthChecksWhileEdgeLocked(t *testing.T) {
	d, e, _ := relayTestEdge(t)
	b := &backendSvc{d: d}
	b.cfg.Store(&computev1.BackendService{LocalityLbPolicy: "ROUND_ROBIN"})
	var eps []*endpoint
	for _, a := range []string{"10.4.0.5", "10.4.0.6"} {
		ep := &endpoint{ip: a, port: 8080, addr: a + ":8080"}
		ep.health.Store(int32(stateHealthy))
		eps = append(eps, ep)
	}
	b.eps.Store(&eps)
	hc := &computev1.HealthCheck{CheckIntervalSec: 1, TimeoutSec: 1, HealthyThreshold: 1, UnhealthyThreshold: 1,
		TcpHealthCheck: &computev1.TCPHealthCheck{Port: 8080}}

	released := hold(t, &e.mu)
	for probing := true; probing; {
		b.probeAll(context.Background(), hc, false)
		for _, ep := range eps {
			if ep.state() != stateHealthy {
				t.Fatalf("endpoint %s is %v while the edge lock is held; want HEALTHY", ep.addr, ep.state())
			}
		}
		if b.pick(httptest.NewRequest("GET", "/", nil), &reqState{clientIP: "203.0.113.7"}, nil) == nil {
			t.Fatal("no endpoint picked while the edge lock is held (failed_to_pick_backend)")
		}
		select {
		case <-released:
			probing = false
		default:
		}
	}
}

// TestEdgeDialAfterStop: once the Edge relay is forgotten or stopped, a
// relay dial fails as it does when none ever ran.
func TestEdgeDialAfterStop(t *testing.T) {
	for _, tc := range []struct {
		name string
		stop func(*edge)
	}{
		{"forgotten", func(e *edge) {
			e.mu.Lock()
			e.forgetContainerLocked()
			e.mu.Unlock()
		}},
		{"stopped", func(e *edge) { e.close(context.Background()) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, e, _ := relayTestEdge(t)
			tc.stop(e)
			c, err := e.dial(context.Background(), "10.4.0.5:8080")
			if err == nil {
				c.Close()
				t.Fatal("dial through a stopped Edge relay succeeded")
			}
			if !strings.Contains(err.Error(), "lb-edge relay is not running") {
				t.Fatalf("dial through a stopped Edge relay: %v; want lb-edge relay is not running", err)
			}
		})
	}
}

// TestRelayedAcceptBeforeIndexPublished: a connection relayed to a
// listener the relay index does not hold yet (a reconcile replaced it, or
// claimed an --lb-bind address for the LAN load balancing relay, and has
// not published the index) still reaches the listener now serving.
func TestRelayedAcceptBeforeIndexPublished(t *testing.T) {
	serveInto := func(got chan net.Conn) func(net.Listener) {
		return func(ln net.Listener) {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				got <- c
			}
		}
	}
	for _, tc := range []struct {
		name string
		// change swaps in a listener for the connection without
		// publishing the relay index, and returns its connections.
		change func(d *dataplane, e *edge) chan net.Conn
	}{
		{"replaced listener", func(d *dataplane, e *edge) chan net.Conn {
			got := make(chan net.Conn, 1)
			d.mu.Lock()
			defer d.mu.Unlock()
			d.listeners[relayKey].close()
			d.listeners[relayKey] = &listener{key: relayKey, addr: relayAlias, mode: "edge", serve: serveInto(got)}
			return got
		}},
		{"--lb-bind address", func(d *dataplane, e *edge) chan net.Conn {
			got := make(chan net.Conn, 1)
			e.mu.Lock()
			delete(e.byAlias, relayAlias)
			e.publishLocked()
			e.mu.Unlock()
			d.mu.Lock()
			defer d.mu.Unlock()
			l := &listener{key: "192.168.1.20:80", addr: "192.168.1.20:80", serve: serveInto(got)}
			d.lan[relayAlias] = &lanBinding{key: l.key, l: l, relay: true}
			return got
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, e, _ := relayTestEdge(t)
			got := tc.change(d, e)
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { ln.Close() })
			go e.serveIngress(ln)
			relayConn(t, ln.Addr())
			select {
			case c := <-got:
				c.Close()
			case <-time.After(2 * time.Second):
				t.Fatal("relayed connection never reached the listener now serving")
			}
		})
	}
}
