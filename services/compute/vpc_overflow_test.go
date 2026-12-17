package compute

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"

	"groundfog.dev/internal/runtime"
)

// TestVPCNeverOnOverflowRange (#1439): with the runtime's address pools
// used up, a VPC whose Declared range overlaps another network goes
// straight to its Fallback range in 10.240.0.0/12, never to the Overflow
// range that the runtime client gives other networks.
func TestVPCNeverOnOverflowRange(t *testing.T) {
	type network struct{ Name, Subnet string }
	var mu sync.Mutex
	nets := []network{{"compose_default", "10.0.0.0/16"}}
	var asked []string // the subnet of every create; "" where the runtime picks
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		show := func(n network) map[string]any {
			return map[string]any{"Id": n.Name, "Name": n.Name, "IPAM": map[string]any{"Config": []map[string]string{{"Subnet": n.Subnet}}}}
		}
		refuse := func(code int, msg string) {
			w.WriteHeader(code)
			_ = json.NewEncoder(w).Encode(map[string]string{"message": msg})
		}
		_, name, _ := strings.Cut(r.URL.Path, "/networks/")
		switch {
		case r.Method == "POST" && name == "create":
			var body struct {
				Name string
				IPAM *struct{ Config []struct{ Subnet string } }
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.IPAM == nil {
				asked = append(asked, "")
				refuse(400, "all predefined address pools have been fully subnetted")
				return
			}
			subnet := body.IPAM.Config[0].Subnet
			asked = append(asked, subnet)
			for _, n := range nets {
				if netip.MustParsePrefix(n.Subnet).Overlaps(netip.MustParsePrefix(subnet)) {
					refuse(403, "Pool overlaps with other one on this address space")
					return
				}
			}
			nets = append(nets, network{body.Name, subnet})
			_ = json.NewEncoder(w).Encode(map[string]string{"Id": body.Name})
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/networks"):
			out := []map[string]any{}
			for _, n := range nets {
				out = append(out, show(n))
			}
			_ = json.NewEncoder(w).Encode(out)
		case r.Method == "GET" && name != "":
			for _, n := range nets {
				if n.Name == name {
					_ = json.NewEncoder(w).Encode(show(n))
					return
				}
			}
			refuse(404, "network not found")
		case r.Method == "DELETE":
			for i, n := range nets {
				if n.Name == name {
					nets = append(nets[:i], nets[i+1:]...)
					return
				}
			}
			refuse(404, "network not found")
		default:
			refuse(404, "page not found")
		}
	}))
	defer srv.Close()
	cl, err := runtime.New("tcp://" + strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	s, _ := natTestService(t, nil)
	n, err := s.createBridge(context.Background(), &runtime.Manager{Client: cl}, "groundfog-i1-vpc-a", "10.0.0.0/24", nil)
	if err != nil {
		t.Fatal(err)
	}
	if p := netip.MustParsePrefix(n.Subnet); !netip.MustParsePrefix("10.240.0.0/12").Contains(p.Addr()) {
		t.Errorf("the VPC is on %s; want a Fallback range in 10.240.0.0/12", p)
	}
	for _, a := range asked {
		if a != "" && !strings.HasPrefix(a, "10.") {
			t.Errorf("asked the runtime for %s; want no network on the Overflow range, not even a probe", a)
		}
	}
}
