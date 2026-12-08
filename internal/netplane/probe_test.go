package netplane

import "testing"

// TestProbeName: the VM relay probe's endpoint name resolves to the host
// port it listens on, as an Offered port's does, but is never an Offered
// port's own name, so the probe cannot take over or withdraw a real offer
// at the same address (#1381).
func TestProbeName(t *testing.T) {
	k := offerKey{addr: "10.89.0.2", port: 43122}
	n := probeName(k.addr, k.port)
	if got := offerTarget(n); got != "127.0.0.1:43122" {
		t.Fatalf("offerTarget(%q) = %q", n, got)
	}
	for _, udp := range []bool{false, true} {
		k.udp = udp
		if n == k.relayName() {
			t.Fatalf("the probe's name %q is an Offered port's", n)
		}
	}
}
