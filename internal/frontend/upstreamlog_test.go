package frontend

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeClock is a clock tests move by hand.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock { return &fakeClock{t: time.Date(2026, 12, 2, 6, 0, 0, 0, time.UTC)} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// syncBuffer collects lines written from several goroutines.
type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) Lines() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := strings.Split(strings.TrimSuffix(s.b.String(), "\n"), "\n")
	if len(out) == 1 && out[0] == "" {
		return nil
	}
	return out
}

func newTestLog(prefix string) (*UpstreamLog, *fakeClock, *syncBuffer) {
	clk, out := newFakeClock(), &syncBuffer{}
	return &UpstreamLog{Prefix: prefix, Out: out, Now: clk.Now}, clk, out
}

// call records one upstream call that takes took and ends with err.
func call(u *UpstreamLog, clk *fakeClock, upstream, name string, took time.Duration, err error) {
	start := u.Start()
	clk.Advance(took)
	u.Done(start, upstream, name, err)
}

var errRefused = errors.New("connect: connection refused")

func TestUpstreamLogFirstFailureIsOneFullLine(t *testing.T) {
	u, clk, out := newTestLog("gke-node: Workload front-end relay")
	call(u, clk, "10.0.0.2:443", "", 10*time.Second, errRefused)
	call(u, clk, "10.0.0.2:443", "", 10*time.Second, errRefused)
	want := []string{"gke-node: Workload front-end relay: upstream 10.0.0.2:443 failed after 10s: connect: connection refused"}
	if got := out.Lines(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("lines = %q, want %q", got, want)
	}
}

func TestUpstreamLogRepeatsAtMostEvery30sWithCounts(t *testing.T) {
	u, clk, out := newTestLog("gke-node: Workload front-end relay")
	const up = "10.0.0.2:443"
	call(u, clk, up, "", 10*time.Second, errRefused) // t=10s: first line
	call(u, clk, up, "", 10*time.Second, errRefused) // t=20s
	call(u, clk, up, "", 3*time.Second, nil)         // t=23s: slow
	clk.Advance(20 * time.Second)
	call(u, clk, up, "", time.Second, errRefused) // t=44s: 34s after the first line
	call(u, clk, up, "", time.Second, errRefused) // t=45s: within 30s of the summary
	want := []string{
		"gke-node: Workload front-end relay: upstream 10.0.0.2:443 failed after 10s: connect: connection refused",
		"gke-node: Workload front-end relay: upstream 10.0.0.2:443 still has problems: 2 failed, 1 slow in the last 34s; the first failed after 10s: connect: connection refused",
	}
	if got := out.Lines(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("lines =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestUpstreamLogFastSuccessLogsNothing(t *testing.T) {
	u, clk, out := newTestLog("p")
	call(u, clk, "10.0.0.2:443", "", 1999*time.Millisecond, nil)
	if got := out.Lines(); len(got) != 0 {
		t.Errorf("lines = %q, want none", got)
	}
}

func TestUpstreamLogFirstSlowIsOneFullLine(t *testing.T) {
	u, clk, out := newTestLog("p")
	call(u, clk, "10.0.0.2:443", "", 2500*time.Millisecond, nil)
	want := []string{"p: upstream 10.0.0.2:443 was slow, took 2.5s"}
	if got := out.Lines(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("lines = %q, want %q", got, want)
	}
}

func TestUpstreamLogRecoveryIsOneLine(t *testing.T) {
	u, clk, out := newTestLog("p")
	const up = "10.0.0.2:443"
	call(u, clk, up, "", 10*time.Second, errRefused) // t=10s: first line
	call(u, clk, up, "", 3*time.Second, nil)         // t=13s: slow, not yet reported
	clk.Advance(time.Minute)
	call(u, clk, up, "", 5*time.Millisecond, nil) // t≈1m13s: reachable again
	call(u, clk, up, "", 5*time.Millisecond, nil)
	clk.Advance(time.Minute)
	call(u, clk, up, "", 5*time.Millisecond, nil)
	want := []string{
		"p: upstream 10.0.0.2:443 failed after 10s: connect: connection refused",
		"p: upstream 10.0.0.2:443 reachable again, took 5ms; problems lasted 1m13s, with 0 failed and 1 slow since the last line",
	}
	if got := out.Lines(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("lines =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// A new problem after recovery starts a new period with a full line.
	call(u, clk, up, "", time.Second, errRefused)
	if got := out.Lines(); len(got) != 3 || got[2] != "p: upstream 10.0.0.2:443 failed after 1s: connect: connection refused" {
		t.Errorf("after recovery, lines = %q", got)
	}
}
