package frontend

import (
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// startRelay serves Relay to target with opts and returns its
// address.
func startRelay(t *testing.T, target string, opts ...RelayOption) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() { _ = Relay(l, target, opts...) }()
	return l.Addr().String()
}

// echoServer accepts connections and echoes them.
func echoServer(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
		}
	}()
	return l.Addr().String()
}

// roundTrip sends "hi" through the relay at addr and reports whether it
// came back.
func roundTrip(t *testing.T, addr string) bool {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Write([]byte("hi")); err != nil {
		return false
	}
	buf := make([]byte, 2)
	_, err = io.ReadFull(c, buf)
	return err == nil && string(buf) == "hi"
}

// waitForLines waits up to 5s until out holds n lines and returns them.
func waitForLines(t *testing.T, out *syncBuffer, n int) []string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if lines := out.Lines(); len(lines) >= n || time.Now().After(deadline) {
			return lines
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRelayLogsUnreachableTarget(t *testing.T) {
	gone, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	target := gone.Addr().String()
	gone.Close()
	out := &syncBuffer{}
	clk := newFakeClock()
	addr := startRelay(t, target, RelayLog(&UpstreamLog{Prefix: "gke-node: Workload front-end relay", Out: out, Now: clk.Now}))
	if roundTrip(t, addr) {
		t.Fatal("relay to a closed port answered")
	}
	lines := waitForLines(t, out, 1)
	want := "gke-node: Workload front-end relay: upstream " + target + " failed after 0s: dial tcp " + target + ": "
	if len(lines) != 1 || !strings.HasPrefix(lines[0], want) {
		t.Errorf("lines = %q, want one starting %q", lines, want)
	}
}

func TestRelayLogsSlowDialThenRecovery(t *testing.T) {
	target := echoServer(t)
	out := &syncBuffer{}
	clk := newFakeClock()
	var slow sync.Mutex
	slowNext := true
	dial := func(network, addr string, timeout time.Duration) (net.Conn, error) {
		slow.Lock()
		if slowNext {
			clk.Advance(3 * time.Second)
			slowNext = false
		}
		slow.Unlock()
		return net.DialTimeout(network, addr, timeout)
	}
	addr := startRelay(t, target,
		RelayLog(&UpstreamLog{Prefix: "p", Out: out, Now: clk.Now}),
		func(o *relayOptions) { o.dial = dial })
	if !roundTrip(t, addr) {
		t.Fatal("slow dial: no echo")
	}
	if lines := waitForLines(t, out, 1); len(lines) != 1 || lines[0] != "p: upstream "+target+" was slow, took 3s" {
		t.Fatalf("after a slow dial, lines = %q", lines)
	}
	if !roundTrip(t, addr) {
		t.Fatal("fast dial: no echo")
	}
	lines := waitForLines(t, out, 2)
	if len(lines) != 2 || !strings.HasPrefix(lines[1], "p: upstream "+target+" reachable again, took 0s;") {
		t.Errorf("after a fast dial, lines = %q", lines)
	}
}

func TestRelayFastDialLogsNothing(t *testing.T) {
	target := echoServer(t)
	out := &syncBuffer{}
	addr := startRelay(t, target, RelayLog(&UpstreamLog{Prefix: "p", Out: out}))
	for range 3 {
		if !roundTrip(t, addr) {
			t.Fatal("no echo")
		}
	}
	if lines := out.Lines(); len(lines) != 0 {
		t.Errorf("logged %q for fast dials", lines)
	}
}
