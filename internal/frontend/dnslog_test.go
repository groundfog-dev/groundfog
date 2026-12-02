package frontend_test

import (
	"net"
	"strings"
	"testing"
	"time"

	mdns "github.com/miekg/dns"

	"github.com/linuxuser586/gcpemu/internal/frontend"
)

// serveDNS serves h on a loopback UDP port and returns its address.
func serveDNS(t *testing.T, h mdns.Handler) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	srv := &mdns.Server{PacketConn: pc, Handler: h, NotifyStartedFunc: func() { close(started) }}
	go func() { _ = srv.ActivateAndServe() }()
	<-started
	t.Cleanup(func() { _ = srv.Shutdown() })
	return pc.LocalAddr().String()
}

func lookup(t *testing.T, addr, name string) *mdns.Msg {
	t.Helper()
	m := new(mdns.Msg)
	m.SetQuestion(name, mdns.TypeA)
	r, _, err := (&mdns.Client{Timeout: 10 * time.Second}).Exchange(m, addr)
	if err != nil {
		t.Fatalf("query %s: %v", name, err)
	}
	return r
}

func TestDNSRelayLogsFailingUpstream(t *testing.T) {
	gone, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	upstream := gone.LocalAddr().String()
	gone.Close()
	out := &lockedBuffer{}
	clk := &relayLogClock{t: time.Unix(0, 0)}
	addr := serveDNS(t, &frontend.DNS{
		Upstreams: func(string) []string { return []string{upstream} },
		Log:       &frontend.UpstreamLog{Prefix: "gke-node: DNS relay", Out: out, Now: clk.Now},
	})
	if r := lookup(t, addr, "storage.googleapis.com."); r.Rcode != mdns.RcodeServerFailure {
		t.Errorf("rcode = %v, want SERVFAIL", r.Rcode)
	}
	lookup(t, addr, "pubsub.googleapis.com.")
	lines := waitForLines(t, out, 1)
	want := "gke-node: DNS relay: upstream " + upstream + ", asked for storage.googleapis.com, failed after 0s: "
	if len(lines) != 1 || !strings.HasPrefix(lines[0], want) {
		t.Errorf("lines = %q, want one starting %q", lines, want)
	}
}

func TestDNSRelayLogsSlowUpstreamThenRecovery(t *testing.T) {
	clk := &relayLogClock{t: time.Unix(0, 0)}
	upstream := serveDNS(t, mdns.HandlerFunc(func(w mdns.ResponseWriter, r *mdns.Msg) {
		if r.Question[0].Name == "slow.example.com." {
			clk.Advance(3 * time.Second)
		}
		m := new(mdns.Msg)
		m.SetReply(r)
		m.Answer = append(m.Answer, &mdns.A{Hdr: mdns.RR_Header{Name: r.Question[0].Name, Rrtype: mdns.TypeA, Class: mdns.ClassINET, Ttl: 5}, A: net.ParseIP("192.0.2.7")})
		_ = w.WriteMsg(m)
	}))
	out := &lockedBuffer{}
	addr := serveDNS(t, &frontend.DNS{
		Upstreams: func(string) []string { return []string{upstream} },
		Log:       &frontend.UpstreamLog{Prefix: "p", Out: out, Now: clk.Now},
	})
	if r := lookup(t, addr, "slow.example.com."); len(r.Answer) != 1 {
		t.Fatalf("slow answer = %v", r.Answer)
	}
	if r := lookup(t, addr, "fast.example.com."); len(r.Answer) != 1 {
		t.Fatalf("fast answer = %v", r.Answer)
	}
	lines := waitForLines(t, out, 2)
	if len(lines) != 2 || lines[0] != "p: upstream "+upstream+", asked for slow.example.com, was slow, took 3s" ||
		!strings.HasPrefix(lines[1], "p: upstream "+upstream+", asked for fast.example.com, reachable again, took 0s;") {
		t.Errorf("lines = %q", lines)
	}
}
