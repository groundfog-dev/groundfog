package vmrelay

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"time"
)

// errNoSession is in an error when there was no Control session and
// connecting one failed.
var errNoSession = errors.New("no Control session")

// refusal is the agent's "ERR" answer to a request.
type refusal string

func (e refusal) Error() string { return string(e) }

// SessionState is the Control session as a probe finds it, before it
// opens anything: opening a stream connects a session when there is none.
type SessionState struct {
	// Live: a session was up.
	Live bool `json:"live"`
	// Up is how long the live session has been up.
	Up time.Duration `json:"up,omitempty"`
	// DownFor is how long since the last session ended, when none is up.
	DownFor time.Duration `json:"downFor,omitempty"`
	// Reconnecting: a reconnect loop runs, and has for ReconnectingFor.
	Reconnecting    bool          `json:"reconnecting,omitempty"`
	ReconnectingFor time.Duration `json:"reconnectingFor,omitempty"`
	// Reconnects is how many sessions connected after the relay started.
	Reconnects int `json:"reconnects"`
}

// ControlSession reports the Control session's state.
func (r *Relay) ControlSession() SessionState {
	now := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	st := SessionState{Reconnects: r.reconnects, Reconnecting: r.reconnecting}
	if r.sess != nil && !r.sess.IsClosed() {
		st.Live, st.Up = true, now.Sub(r.connected)
	} else if !r.downSince.IsZero() {
		st.DownFor = now.Sub(r.downSince)
	}
	if r.reconnecting {
		st.ReconnectingFor = now.Sub(r.reconnectSince)
	}
	return st
}

// Hop is the hop of the inward path a probe failed at.
type Hop string

const (
	// HopNone: the probe round-tripped.
	HopNone Hop = ""
	// HopSession: there was no Control session, and connecting failed.
	HopSession Hop = "session"
	// HopStream: a stream did not open, or its handshake failed or timed
	// out.
	HopStream Hop = "stream"
	// HopHostDial: the agent handed the connection in, and the host's
	// dial failed.
	HopHostDial Hop = "host-dial"
	// HopEcho: every handshake worked, but the bytes did not come back.
	HopEcho Hop = "echo"
)

// ProbeResult is what Probe found.
type ProbeResult struct {
	// Before is the Control session as the probe found it.
	Before SessionState
	// Hop is where the probe failed, with Err; HopNone when it did not.
	Hop Hop
	Err error
	// RoundTrip is how long the dial and the echo took.
	RoundTrip time.Duration
	// Port is the host port the probe listened on and offered, 0 when
	// it got none.
	Port int
}

// probeTries bounds the host ports a probe tries when the one it got is
// taken inside the VM.
const probeTries = 3

var probeMsg = []byte("groundfog-vmrelay-probe\n")

// Probe tests the inward path end to end, as a VPC workload's connection
// to an Offered port takes it: it listens on a host port, has the relay
// offer that port at the relay's own address under the endpoint name
// name(ip, port) gives, which the relay's Target must resolve to the
// host port on 127.0.0.1, and dials that address through the relay. The
// relay dials its own offer inside the VM, which hands the connection
// back in over the Control session to the host's listener, and the
// bytes written come back. Looping through the relay itself tests the Control
// session and nothing else: no container to create, nothing that a VPC
// workload's network adds. TCP only.
//
// It records the session's state before it opens anything, and keeps a
// fifth of ctx's time to withdraw its offer and close its listener,
// which it always does. It opens nothing but its own offer, listener and
// streams.
func (r *Relay) Probe(ctx context.Context, name func(ip string, port int) string) (res ProbeResult) {
	res.Before = r.ControlSession()
	steps := ctx
	if d, ok := ctx.Deadline(); ok {
		var cancel context.CancelFunc
		steps, cancel = context.WithDeadline(ctx, d.Add(-time.Until(d)/5))
		defer cancel()
	}
	l, n, err := r.probeOffer(steps, name)
	if err != nil {
		if n != "" {
			// The relay may have taken the offer and its answer been lost.
			r.withdrawLater(n)
		}
		res.Hop, res.Err = hopOf(err), fmt.Errorf("offer the probe's port: %w", err)
		return res
	}
	res.Port = l.Addr().(*net.TCPAddr).Port
	hostDial := make(chan error, 1)
	r.mu.Lock()
	if r.watch == nil {
		r.watch = map[string]chan error{}
	}
	r.watch[n] = hostDial
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.watch, n)
		r.mu.Unlock()
		l.Close()
		if err := r.Withdraw(ctx, n); err != nil {
			r.withdrawLater(n)
		}
	}()
	go echo(l)

	start := time.Now()
	addr := net.JoinHostPort(r.ip, strconv.Itoa(res.Port))
	c, err := r.DialContext(steps, "tcp", addr)
	if err != nil {
		res.Hop, res.Err = hopOf(err), err
		return res
	}
	defer c.Close()
	if d, ok := steps.Deadline(); ok {
		_ = c.SetDeadline(d)
	}
	stop := context.AfterFunc(steps, func() { c.Close() })
	defer stop()
	got := make([]byte, len(probeMsg))
	_, err = c.Write(probeMsg)
	if err == nil {
		_, err = io.ReadFull(c, got)
	}
	if err == nil && string(got) != string(probeMsg) {
		err = fmt.Errorf("got %q back, want %q", got, probeMsg)
	}
	if err != nil {
		select {
		case derr := <-hostDial:
			if derr != nil {
				res.Hop, res.Err = HopHostDial, fmt.Errorf("the host's dial of %s: %w", r.target(n), derr)
				return res
			}
		default:
		}
		if steps.Err() != nil {
			err = fmt.Errorf("timed out: %w", steps.Err())
		}
		res.Hop, res.Err = HopEcho, err
		return res
	}
	res.RoundTrip = time.Since(start)
	return res
}

// probeOffer listens on a host port and has the agent offer it at the
// relay's address, trying another port when the agent finds one taken.
// It returns the listener and the offer's endpoint name, and on failure
// the name of an offer the relay may hold despite it.
func (r *Relay) probeOffer(ctx context.Context, name func(string, int) string) (net.Listener, string, error) {
	var err error
	for range probeTries {
		var l net.Listener
		l, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, "", err
		}
		port := l.Addr().(*net.TCPAddr).Port
		n := name(r.ip, port)
		err = r.Offer(ctx, n, net.JoinHostPort(r.ip, strconv.Itoa(port)), false)
		if err == nil {
			return l, n, nil
		}
		l.Close()
		if _, taken := errors.AsType[refusal](err); !taken {
			return nil, n, err
		}
	}
	return nil, "", fmt.Errorf("%d ports taken inside the VM, the last with: %w", probeTries, err)
}

// leftoverWait bounds a withdraw of a probe offer after the probe.
const leftoverWait = 15 * time.Second

// withdrawLater withdraws the probe offer named n in the background, once
// the probe has returned: on failure it is kept for the next reconnect.
func (r *Relay) withdrawLater(n string) {
	r.mu.Lock()
	r.leftover = append(r.leftover, n)
	r.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), leftoverWait)
		defer cancel()
		r.withdrawLeftovers(ctx)
	}()
}

// withdrawLeftovers withdraws the probe offers an earlier withdraw failed
// for, keeping those it still cannot.
func (r *Relay) withdrawLeftovers(ctx context.Context) {
	r.mu.Lock()
	names := r.leftover
	r.leftover = nil
	r.mu.Unlock()
	var kept []string
	for _, n := range names {
		if err := r.Withdraw(ctx, n); err != nil {
			kept = append(kept, n)
		}
	}
	if len(kept) > 0 {
		r.mu.Lock()
		r.leftover = append(r.leftover, kept...)
		r.mu.Unlock()
	}
}

// hopOf is the hop an error from opening a stream failed at.
func hopOf(err error) Hop {
	if errors.Is(err, errNoSession) {
		return HopSession
	}
	return HopStream
}

// observe reports the host's dial of the named endpoint to a probe
// watching it.
func (r *Relay) observe(name string, err error) {
	r.mu.Lock()
	ch := r.watch[name]
	r.mu.Unlock()
	if ch != nil {
		select {
		case ch <- err:
		default:
		}
	}
}

// echo sends back what each connection on l sends, until l closes.
func echo(l net.Listener) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(10 * time.Second))
			_, _ = io.Copy(c, c)
		}()
	}
}
