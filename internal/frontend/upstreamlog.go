package frontend

import (
	"fmt"
	"io"
	"os"
	"sync"
	"time"
)

// UpstreamLog writes a relay's upstream problems to stderr without
// flooding it (#1245). A call to the upstream that fails, or that takes
// longer than UpstreamSlow, is an upstream problem: the first one writes
// one full line; while problems continue at most one line every
// UpstreamLogEvery gives how many failed and how many were slow since the
// last line; the first fast success after them writes that the upstream is
// reachable again and how long the problems lasted. A nil *UpstreamLog
// logs nothing.
type UpstreamLog struct {
	// Prefix starts each line and names the relay, in the convention of
	// the binary it runs in (for example "gke-node: DNS relay").
	Prefix string
	// Out receives the lines; nil is os.Stderr.
	Out io.Writer
	// Now is the clock; nil is time.Now.
	Now func() time.Time

	mu sync.Mutex
	// since is when the call that was the first problem of the current
	// period started; zero while the upstream is healthy.
	since time.Time
	// last is when the last line was written.
	last time.Time
	// failed and slow count the problems since the last line, and first
	// describes the first of them.
	failed, slow int
	first        string
}

// UpstreamSlow is how long an upstream call may take before it is a
// problem.
const UpstreamSlow = 2 * time.Second

// UpstreamLogEvery is the least time between two lines while problems
// continue.
const UpstreamLogEvery = 30 * time.Second

// Start returns the time an upstream call starts, to pass to Done.
func (u *UpstreamLog) Start() time.Time {
	if u == nil {
		return time.Time{}
	}
	return u.now()
}

// Done records an upstream call that started at start and ended with err.
// name is what was asked for (a DNS name), or "".
func (u *UpstreamLog) Done(start time.Time, upstream, name string, err error) {
	if u == nil {
		return
	}
	// The clock is read under the lock so that concurrent calls see time
	// move forward.
	u.mu.Lock()
	defer u.mu.Unlock()
	now := u.now()
	took := now.Sub(start)
	if err == nil && took <= UpstreamSlow {
		if !u.since.IsZero() {
			u.printf("upstream %s%s reachable again, took %s; problems lasted %s, with %d failed and %d slow since the last line",
				upstream, askedFor(name), took.Round(time.Millisecond), now.Sub(u.since).Round(time.Second), u.failed, u.slow)
			u.since, u.failed, u.slow, u.first = time.Time{}, 0, 0, ""
		}
		return
	}
	what := describe(name, took, err)
	if u.since.IsZero() {
		u.since, u.last = start, now
		u.printf("upstream %s%s", upstream, what)
		return
	}
	if u.first == "" {
		u.first = what
	}
	if err != nil {
		u.failed++
	} else {
		u.slow++
	}
	if now.Sub(u.last) < UpstreamLogEvery {
		return
	}
	u.printf("upstream %s still has problems: %d failed, %d slow in the last %s; the first%s",
		upstream, u.failed, u.slow, now.Sub(u.last).Round(time.Second), u.first)
	u.last, u.failed, u.slow, u.first = now, 0, 0, ""
}

// describe returns "[, asked for NAME,] failed after TOOK: ERR" or
// "[, asked for NAME,] was slow, took TOOK".
func describe(name string, took time.Duration, err error) string {
	s := askedFor(name)
	took = took.Round(time.Millisecond)
	if err != nil {
		return fmt.Sprintf("%s failed after %s: %v", s, took, err)
	}
	return fmt.Sprintf("%s was slow, took %s", s, took)
}

// askedFor returns ", asked for NAME," or "" when name is "".
func askedFor(name string) string {
	if name == "" {
		return ""
	}
	return ", asked for " + name + ","
}

func (u *UpstreamLog) now() time.Time {
	if u.Now != nil {
		return u.Now()
	}
	return time.Now()
}

func (u *UpstreamLog) printf(format string, args ...any) {
	out := u.Out
	if out == nil {
		out = os.Stderr
	}
	fmt.Fprintf(out, u.Prefix+": "+format+"\n", args...)
}
