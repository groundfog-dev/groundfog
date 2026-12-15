package vmrelay

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestControlSessionState: the relay records when its Control session
// last connected, how often it has reconnected, and whether a reconnect
// loop runs, through a drop and a reconnect.
func TestControlSessionState(t *testing.T) {
	l := listenLoopback(t)
	a := newRelayAgent()
	go a.serve(l)
	t.Cleanup(func() { l.Close() })
	ctrl := l.Addr().String()
	var mu sync.Mutex
	gone := false
	before := time.Now()
	r := connect(t, ctrl, func(context.Context) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if gone {
			return "", errors.New("no such container")
		}
		return ctrl, nil
	}, nil)
	st := r.ControlSession()
	if !st.Live || st.Reconnecting || st.Reconnects != 0 || st.DownFor != 0 {
		t.Fatalf("after start: %+v", st)
	}
	if st.Up < 0 || st.Up > time.Since(before) {
		t.Fatalf("after start: up %v, want within %v", st.Up, time.Since(before))
	}

	// While the control port cannot be found, the reconnect loop runs.
	mu.Lock()
	gone = true
	mu.Unlock()
	dropAgentSession(t, r, a)
	waitFor(t, "the reconnect loop to run", func() bool { return r.ControlSession().Reconnecting })
	time.Sleep(100 * time.Millisecond)
	st = r.ControlSession()
	if st.Live || st.DownFor < 100*time.Millisecond || st.ReconnectingFor < 100*time.Millisecond {
		t.Fatalf("while down: %+v", st)
	}

	mu.Lock()
	gone = false
	mu.Unlock()
	waitFor(t, "the session to come back", func() bool {
		st := r.ControlSession()
		return st.Live && !st.Reconnecting
	})
	st = r.ControlSession()
	if st.Reconnects != 1 || st.DownFor != 0 || st.Up > time.Second {
		t.Fatalf("after the reconnect: %+v", st)
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// otherLoopback is a loopback address other than 127.0.0.1 that this host
// binds, which stands in for the relay's address on the services network:
// in process the agent shares the host's loopback, and the probe's offer
// would otherwise collide with its own host listener.
func otherLoopback(t *testing.T) string {
	t.Helper()
	for _, ip := range []string{"127.0.0.2", "::1"} {
		if l, err := net.Listen("tcp", net.JoinHostPort(ip, "0")); err == nil {
			l.Close()
			return ip
		}
	}
	t.Skip("no loopback address besides 127.0.0.1")
	return ""
}

// probeName is the tests' endpoint name scheme for the probe's offer.
func probeName(_ string, port int) string { return "probe:" + strconv.Itoa(port) }

// probeTargets resolves the probe's names as offerTarget does, to the
// host's 127.0.0.1, or to override when it is set.
func probeTargets(override string, others map[string]string) func(string) string {
	return func(name string) string {
		if port, ok := strings.CutPrefix(name, "probe:"); ok {
			if override != "" {
				return override
			}
			return net.JoinHostPort("127.0.0.1", port)
		}
		return others[name]
	}
}

// probeRelay starts an in-process agent and relay whose address is
// another loopback address, with endpoints resolved by target.
func probeRelay(t *testing.T, l net.Listener, a *relayAgent, target func(string) string) *Relay {
	t.Helper()
	r := startOn(t, l, a, nil)
	r.ip = otherLoopback(t)
	r.target = target
	return r
}

func listenLoopback(t *testing.T) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// assertProbeGone fails if the agent still listens for a probe, or the
// host still accepts on the probe's port.
func assertProbeGone(t *testing.T, a *relayAgent, res ProbeResult) {
	t.Helper()
	a.mu.Lock()
	for name := range a.listeners {
		if strings.HasPrefix(name, "probe:") {
			t.Errorf("the agent still listens for %s", name)
		}
	}
	a.mu.Unlock()
	if res.Port == 0 {
		return
	}
	if c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(res.Port)), time.Second); err == nil {
		c.Close()
		t.Errorf("the host still accepts on the probe's port %d", res.Port)
	}
}

// TestProbeHealthy: with a live Control session, the probe round-trips
// through the agent's own offer, reports the session as it found it, and
// leaves no offer or listener behind.
func TestProbeHealthy(t *testing.T) {
	a := newRelayAgent()
	r := probeRelay(t, listenLoopback(t), a, probeTargets("", nil))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res := r.Probe(ctx, probeName)
	if res.Hop != HopNone || res.Err != nil {
		t.Fatalf("hop %q: %v", res.Hop, res.Err)
	}
	// RoundTrip may be 0: on Windows Go's monotonic clock moves only at the
	// timer tick, and a loopback round trip can finish inside one.
	if !res.Before.Live || res.RoundTrip < 0 || res.Port == 0 {
		t.Fatalf("result %+v", res)
	}
	assertProbeGone(t, a, res)
}

func probeWithin(t *testing.T, r *Relay, budget time.Duration) ProbeResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	start := time.Now()
	res := r.Probe(ctx, probeName)
	if took := time.Since(start); took > budget+100*time.Millisecond {
		t.Fatalf("the probe took %v, over its %v budget", took, budget)
	}
	return res
}

// TestProbeNoSession: with the Control session gone and the control port
// refusing, the probe fails at the session hop within its budget.
func TestProbeNoSession(t *testing.T) {
	l := listenLoopback(t)
	a := newRelayAgent()
	r := probeRelay(t, l, a, probeTargets("", nil))
	l.Close()
	waitFor(t, "the session to drop", func() bool { return !r.ControlSession().Live })
	res := probeWithin(t, r, 5*time.Second)
	if res.Hop != HopSession || res.Err == nil || res.Before.Live {
		t.Fatalf("result %+v", res)
	}
	assertProbeGone(t, a, res)
}

// TestProbeRestoresSession: when the session is down and the reconnect
// loop has not restored it, the probe's own connection does: the probe
// round-trips, and reports the session as down before it.
func TestProbeRestoresSession(t *testing.T) {
	l := listenLoopback(t)
	a := newRelayAgent()
	go a.serve(l)
	t.Cleanup(func() { l.Close() })
	ctrl := l.Addr().String()
	var mu sync.Mutex
	gone := false
	// The lookup hangs while gone rather than failing: a failed attempt
	// drops the session, which would close the probe's.
	r := connect(t, ctrl, func(ctx context.Context) (string, error) {
		mu.Lock()
		g := gone
		mu.Unlock()
		if g {
			<-ctx.Done()
			return "", ctx.Err()
		}
		return ctrl, nil
	}, nil)
	r.ip, r.target = otherLoopback(t), probeTargets("", nil)
	mu.Lock()
	gone = true
	mu.Unlock()
	dropAgentSession(t, r, a)
	waitFor(t, "the reconnect loop to run", func() bool { return r.ControlSession().Reconnecting })
	time.Sleep(50 * time.Millisecond)

	res := probeWithin(t, r, 5*time.Second)
	if res.Hop != HopNone {
		t.Fatalf("hop %q: %v", res.Hop, res.Err)
	}
	if res.Before.Live || res.Before.DownFor < 50*time.Millisecond || !res.Before.Reconnecting {
		t.Fatalf("before: %+v", res.Before)
	}
	if !r.ControlSession().Live {
		t.Fatal("no session after the probe")
	}
	assertProbeGone(t, a, res)
}

// TestProbeStalledSession: on a session that carries nothing, the
// probe's stream does not open in time.
func TestProbeStalledSession(t *testing.T) {
	inner := listenLoopback(t)
	l := &freezeListener{Listener: inner}
	a := newRelayAgent()
	r := probeRelay(t, l, a, probeTargets("", nil))
	cut := l.freeze()
	defer cut()
	res := probeWithin(t, r, time.Second)
	if res.Hop != HopStream || res.Err == nil || !res.Before.Live {
		t.Fatalf("result %+v", res)
	}
}

// TestProbeLateOfferAnswer: when the relay takes the probe's offer but
// answers only after the probe gave up, the offer is withdrawn anyway.
func TestProbeLateOfferAnswer(t *testing.T) {
	a := newRelayAgent()
	a.listenTCP = func(network, addr string) (net.Listener, error) {
		l, err := net.Listen(network, addr)
		if host, _, _ := net.SplitHostPort(addr); host != "127.0.0.1" {
			time.Sleep(1500 * time.Millisecond)
		}
		return l, err
	}
	r := probeRelay(t, listenLoopback(t), a, probeTargets("", nil))
	res := probeWithin(t, r, time.Second)
	if res.Hop != HopStream || res.Err == nil {
		t.Fatalf("result %+v", res)
	}
	waitFor(t, "the probe's offer to be withdrawn", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		for name := range a.listeners {
			if strings.HasPrefix(name, "probe:") {
				return false
			}
		}
		return true
	})
}

// TestProbeHostDialFails: when the host's dial fails, the probe says so.
func TestProbeHostDialFails(t *testing.T) {
	a := newRelayAgent()
	r := probeRelay(t, listenLoopback(t), a, probeTargets("127.0.0.1:1", nil))
	res := probeWithin(t, r, 5*time.Second)
	if res.Hop != HopHostDial || res.Err == nil {
		t.Fatalf("result %+v", res)
	}
	assertProbeGone(t, a, res)
}

// TestProbeNoEcho: when the host's end answers nothing, the probe fails
// at the echo once its budget runs out, and still cleans up.
func TestProbeNoEcho(t *testing.T) {
	a := newRelayAgent()
	r := probeRelay(t, listenLoopback(t), a, probeTargets(silentTCP(t), nil))
	res := probeWithin(t, r, time.Second)
	if res.Hop != HopEcho || res.Err == nil {
		t.Fatalf("result %+v", res)
	}
	assertProbeGone(t, a, res)
}

// TestProbePortTaken: a port taken inside the VM moves the probe to
// another host port.
func TestProbePortTaken(t *testing.T) {
	a := newRelayAgent()
	refused := 0
	a.listenTCP = func(network, addr string) (net.Listener, error) {
		if host, _, _ := net.SplitHostPort(addr); host != "127.0.0.1" && refused == 0 {
			refused++
			return nil, errors.New("address already in use")
		}
		return net.Listen(network, addr)
	}
	r := probeRelay(t, listenLoopback(t), a, probeTargets("", nil))
	res := probeWithin(t, r, 5*time.Second)
	if res.Hop != HopNone || refused != 1 {
		t.Fatalf("hop %q after %d refusals: %v", res.Hop, refused, res.Err)
	}
	assertProbeGone(t, a, res)
}

// TestProbeLeavesOffersAlone: probing while an Offered port carries a
// connection leaves the connection and the offer as they were.
func TestProbeLeavesOffersAlone(t *testing.T) {
	host := echoTCP(t)
	a := newRelayAgent()
	r := probeRelay(t, listenLoopback(t), a, probeTargets("", map[string]string{"offer-tcp": host}))
	ctx := context.Background()
	held := listenLoopback(t)
	addr := held.Addr().String()
	held.Close()
	if err := r.Offer(ctx, "offer-tcp", addr, false); err != nil {
		t.Fatal(err)
	}
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Write([]byte("before ")); err != nil {
		t.Fatal(err)
	}

	if res := probeWithin(t, r, 5*time.Second); res.Hop != HopNone {
		t.Fatalf("hop %q: %v", res.Hop, res.Err)
	}

	if got := roundTrip(t, c, "after"); got != "re:before after" {
		t.Fatalf("the offer's connection across the probe: %q", got)
	}
	d, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("the offer is gone after the probe: %v", err)
	}
	if got := roundTrip(t, d, "again"); got != "re:again" {
		t.Fatalf("a new connection to the offer: %q", got)
	}
}
