package gateway

import (
	"context"
	"net"
	"net/http"
	"sync"

	"github.com/linuxuser586/gcpemu/internal/emu"
)

// ServeFrontend serves c, a connection whose TLS the Google front end
// (internal/frontend) terminated, as plain HTTP/1.1 or prior-knowledge h2c
// like the API gateway's port. Requests on it arrive with X-Forwarded-Proto:
// https, so links services render (GCS session URIs, selfLink, mediaLink)
// use the scheme the client used (#440). The hand-off is in process: no
// listener exists that a client could reach to claim the marker, and a
// client-sent X-Forwarded-Proto on the API gateway's port is left as it
// was.
//
// A connection on the front end's workload Service endpoint is a Workload
// caller's (workload): its requests are marked emu.WithWorkloadCaller, and
// one without credentials is refused under enforce (ADR 0092).
//
// ServeFrontend returns once the API gateway has closed c, with
// net.ErrClosed after Shutdown, or with ctx's error if ctx ends before the
// API gateway accepts c.
func (g *Gateway) ServeFrontend(ctx context.Context, c net.Conn, workload bool) error {
	fc := &frontConn{Conn: c, workload: workload, done: make(chan struct{})}
	select {
	case g.front.conns <- fc:
	case <-g.front.closed:
		return net.ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
	<-fc.done
	return nil
}

// frontKey marks the context of a connection handed over by ServeFrontend.
type frontKey struct{}

// connContext marks connections from the Google front end, and those
// from its workload Service endpoint as a Workload caller's.
func connContext(ctx context.Context, c net.Conn) context.Context {
	fc, ok := c.(*frontConn)
	if !ok {
		return ctx
	}
	if fc.workload {
		ctx = emu.WithWorkloadCaller(ctx)
	}
	return context.WithValue(ctx, frontKey{}, true)
}

// markFrontend sets X-Forwarded-Proto: https on requests that came through
// the Google front end, replacing any value the client sent.
func markFrontend(r *http.Request) {
	if viaFrontend(r) {
		r.Header.Set("X-Forwarded-Proto", "https")
	}
}

// viaFrontend reports whether r came through the Google front end.
func viaFrontend(r *http.Request) bool {
	via, _ := r.Context().Value(frontKey{}).(bool)
	return via
}

// frontConn is a connection handed over by ServeFrontend; done is closed
// when the API gateway closes it.
type frontConn struct {
	net.Conn
	workload bool
	once     sync.Once
	done     chan struct{}
}

func (c *frontConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() { close(c.done) })
	return err
}

// handoff is the in-process listener ServeFrontend feeds.
type handoff struct {
	conns  chan net.Conn
	once   sync.Once
	closed chan struct{}
}

func newHandoff() *handoff {
	return &handoff{conns: make(chan net.Conn), closed: make(chan struct{})}
}

func (h *handoff) Accept() (net.Conn, error) {
	select {
	case c := <-h.conns:
		return c, nil
	case <-h.closed:
		return nil, net.ErrClosed
	}
}

func (h *handoff) Close() error {
	h.once.Do(func() { close(h.closed) })
	return nil
}

func (h *handoff) Addr() net.Addr { return frontAddr{} }

type frontAddr struct{}

func (frontAddr) Network() string { return "frontend" }
func (frontAddr) String() string  { return "frontend" }

// refuseNoCredentials decides a Workload caller's request without
// credentials that is forwarded to Linked Instances, where Auth.Check
// cannot see that it had none (emu.RefuseNoCredentials).
func (g *Gateway) refuseNoCredentials(r *http.Request, service, method string) error {
	return emu.RefuseNoCredentials(r.Context(), g.env.Auth.Mode(), g.env.Log, "service", service, "method", method)
}
