package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
)

// usedUpRuntime is a container runtime whose default address pools are
// used up: it refuses a network without a subnet, and one that overlaps
// another. It starts with a network on each of subnets.
type usedUpRuntime struct {
	mu   sync.Mutex
	nets map[string]string // name -> subnet
	// refusals are the messages that the next creates with a subnet are
	// refused with; "" lets one through.
	refusals []string
}

func newUsedUpRuntime(t *testing.T, subnets ...string) (*Client, *usedUpRuntime) {
	t.Helper()
	u := &usedUpRuntime{nets: map[string]string{}}
	for _, s := range subnets {
		u.nets["other-"+s] = s
	}
	srv := httptest.NewServer(u)
	t.Cleanup(srv.Close)
	cl, err := New("tcp://" + strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	cl.hostAddrs = func() ([]HostAddr, error) { return nil, nil }
	return cl, u
}

func (u *usedUpRuntime) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	u.mu.Lock()
	defer u.mu.Unlock()
	show := func(name string) map[string]any {
		return map[string]any{"Id": name, "Name": name, "IPAM": map[string]any{"Config": []map[string]string{{"Subnet": u.nets[name]}}}}
	}
	refuse := func(code int, msg string) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]string{"message": msg})
	}
	_, name, _ := strings.Cut(r.URL.Path, "/networks/")
	_, found := u.nets[name]
	switch {
	case r.Method == "POST" && name == "create":
		var body struct {
			Name string
			IPAM *struct{ Config []struct{ Subnet string } }
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.IPAM == nil {
			refuse(400, "all predefined address pools have been fully subnetted")
			return
		}
		if len(u.refusals) > 0 {
			msg := u.refusals[0]
			u.refusals = u.refusals[1:]
			if msg != "" {
				refuse(500, msg)
				return
			}
		}
		subnet := body.IPAM.Config[0].Subnet
		for _, s := range u.nets {
			if netip.MustParsePrefix(s).Overlaps(netip.MustParsePrefix(subnet)) {
				refuse(403, "Pool overlaps with other one on this address space")
				return
			}
		}
		u.nets[body.Name] = subnet
		_ = json.NewEncoder(w).Encode(map[string]string{"Id": body.Name})
	case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/networks"):
		out := []map[string]any{}
		for n := range u.nets {
			out = append(out, show(n))
		}
		_ = json.NewEncoder(w).Encode(out)
	case r.Method == "GET" && found:
		_ = json.NewEncoder(w).Encode(show(name))
	case r.Method == "DELETE" && found:
		delete(u.nets, name)
	default:
		refuse(404, "not found")
	}
}

func hostAddr(iface, prefix string) HostAddr {
	return HostAddr{Interface: iface, Prefix: netip.MustParsePrefix(prefix)}
}

// TestOverflowRangeHostInterfaces: a /24 that overlaps the subnet of a host
// interface is skipped, and once only such ones are left, the error says
// what is used up, what is in the way and what to do (#1439).
func TestOverflowRangeHostInterfaces(t *testing.T) {
	// Free: 198.19.254.0/23, half of it an interface's.
	cl, u := newUsedUpRuntime(t, "198.18.0.0/16", "198.19.0.0/17", "198.19.128.0/18", "198.19.192.0/19",
		"198.19.224.0/20", "198.19.240.0/21", "198.19.248.0/22", "198.19.252.0/23")
	cl.hostAddrs = func() ([]HostAddr, error) {
		return []HostAddr{
			hostAddr("eth0", "192.168.1.5/24"),
			hostAddr("br-other", "198.19.252.1/23"), // a runtime network's bridge
			hostAddr("lab0", "198.19.255.7/25"),
		}, nil
	}
	ctx := context.Background()
	if _, err := cl.CreateNetwork(ctx, NetworkSpec{Name: "a"}); err != nil {
		t.Fatal(err)
	}
	if u.nets["a"] != "198.19.254.0/24" {
		t.Errorf("a is on %s; want 198.19.254.0/24, the only /24 that no interface holds", u.nets["a"])
	}
	_, err := cl.CreateNetwork(ctx, NetworkSpec{Name: "b"})
	if err == nil {
		t.Fatalf("b is on %s; want an error, not a /24 that an interface holds", u.nets["b"])
	}
	for _, want := range []string{"address pools are used up", "Overflow range 198.18.0.0/15", "lab0 (198.19.255.7/25)", "`groundfog prune`"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q: %v", want, err)
		}
	}
	for _, not := range []string{"br-other", "eth0"} {
		if strings.Contains(err.Error(), not) {
			t.Errorf("error names %s, which is not in the way: %v", not, err)
		}
	}
}

// TestOverflowRangeHeldByInterface: one interface that covers the whole
// range leaves nothing to use.
func TestOverflowRangeHeldByInterface(t *testing.T) {
	cl, u := newUsedUpRuntime(t)
	cl.hostAddrs = func() ([]HostAddr, error) { return []HostAddr{hostAddr("utun4", "198.18.0.1/15")}, nil }
	_, err := cl.CreateNetwork(context.Background(), NetworkSpec{Name: "a", Pin: true})
	if err == nil || !strings.Contains(err.Error(), "utun4 (198.18.0.1/15)") || len(u.nets) != 0 {
		t.Errorf("networks %v, error %v; want none and an error that names utun4", u.nets, err)
	}
}

// TestOverflowRangeInterfacesUnreadable: the interface check is best
// effort, so failing to read the interfaces doesn't fail the creation.
func TestOverflowRangeInterfacesUnreadable(t *testing.T) {
	cl, u := newUsedUpRuntime(t)
	cl.hostAddrs = func() ([]HostAddr, error) { return nil, errors.New("no netlink") }
	if _, err := cl.CreateNetwork(context.Background(), NetworkSpec{Name: "a"}); err != nil || u.nets["a"] == "" {
		t.Errorf("networks %v, error %v; want a created", u.nets, err)
	}
}

// TestNoOverflow: a NoOverflow network fails once the pools are used up.
func TestNoOverflow(t *testing.T) {
	for _, pin := range []bool{false, true} {
		cl, u := newUsedUpRuntime(t)
		_, err := cl.CreateNetwork(context.Background(), NetworkSpec{Name: "a", Pin: pin, NoOverflow: true})
		if err == nil || !strings.Contains(err.Error(), "fully subnetted") || len(u.nets) != 0 {
			t.Errorf("pin %v: networks %v, error %v; want none and the runtime's error", pin, u.nets, err)
		}
	}
}

// TestOverflowRangeWarning: a Manager logs one warning for each network on
// the Overflow range, none for a pinned network's probe and none for a
// network elsewhere.
func TestOverflowRangeWarning(t *testing.T) {
	cl, u := newUsedUpRuntime(t)
	var buf bytes.Buffer
	m := &Manager{Client: cl, Log: slog.New(slog.NewJSONHandler(&buf, nil))}
	ctx := context.Background()
	for _, s := range []NetworkSpec{{Name: "plain"}, {Name: "pinned", Pin: true}, {Name: "fixed", Subnet: "10.9.0.0/24"}} {
		if _, err := m.CreateNetwork(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("log:\n%s\nwant one warning for plain and one for pinned", buf.String())
	}
	for i, name := range []string{"plain", "pinned"} {
		var l struct{ Level, Msg, Network, Subnet string }
		if err := json.Unmarshal([]byte(lines[i]), &l); err != nil {
			t.Fatal(err)
		}
		if l.Level != "WARN" || l.Network != name || l.Subnet != u.nets[name] ||
			!strings.Contains(l.Msg, "address pools are used up") || !strings.Contains(l.Msg, "`groundfog prune`") {
			t.Errorf("warning %d = %+v; want it to give %s, its subnet %s, the reason and the fix", i, l, name, u.nets[name])
		}
	}
}

// TestOverflowRangeTaken: when the runtime refuses a /24 that something
// groundfog can't see holds, in Docker's words or Podman's, the next one
// is tried, for a pinned network too.
func TestOverflowRangeTaken(t *testing.T) {
	for _, msg := range []string{
		"Pool overlaps with other one on this address space",
		"subnet 198.18.0.0/24 is already used on the host or by another config",
	} {
		for _, pin := range []bool{false, true} {
			cl, u := newUsedUpRuntime(t)
			u.refusals = []string{msg, "", msg} // a pinned network's probe is created in between
			if _, err := cl.CreateNetwork(context.Background(), NetworkSpec{Name: "a", Pin: pin}); err != nil || u.nets["a"] == "" {
				t.Errorf("%q, pin %v: networks %v, error %v; want a created", msg, pin, u.nets, err)
			}
		}
	}
}
