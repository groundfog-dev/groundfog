package cli

import (
	"net/netip"
	"strings"
	"testing"

	emuruntime "groundfog.dev/internal/runtime"
)

// A groundfog network left in 100.64.0.0/10, where the Overflow range was
// until ADR 0106, is flagged only while the host has an address of its own
// in that range, such as Tailscale's: not its bridge's, nor that of the
// emulator's container on it (#1439).
func TestReportOldOverflowNetworks(t *testing.T) {
	groundfog := map[string]string{emuruntime.LabelInstance: "i1"}
	nets := []emuruntime.Network{
		{Name: "groundfog-i1-svc", Subnet: "100.65.7.0/24", Labels: groundfog},
		{Name: "groundfog-i1-ext", Subnet: "198.18.7.0/24", Labels: groundfog},
		{Name: "groundfog-i1-vpc", Subnet: "10.0.0.0/24", Labels: groundfog},
		{Name: "compose_default", Subnet: "100.66.0.0/24"},
		{Name: "none"},
	}
	addr := func(iface, prefix string) emuruntime.HostAddr {
		return emuruntime.HostAddr{Interface: iface, Prefix: netip.MustParsePrefix(prefix)}
	}
	own := []emuruntime.HostAddr{
		addr("eth0", "192.168.1.5/24"),
		addr("br-1", "100.65.7.1/24"),
		addr("eth1", "100.65.7.2/24"),
		addr("br-2", "100.66.0.1/24"),
	}

	var out strings.Builder
	reportOldOverflowNetworks(&out, nets, own)
	if got := out.String(); got != "" {
		t.Errorf("no address of the host's own in 100.64.0.0/10:\n%s", got)
	}

	reportOldOverflowNetworks(&out, nets, append(own, addr("tailscale0", "100.84.122.89/32")))
	got := out.String()
	if strings.Count(got, "[WARN]") != 1 {
		t.Errorf("want one warning:\n%s", got)
	}
	for _, want := range []string{"groundfog-i1-svc", "100.65.7.0/24", "tailscale0 (100.84.122.89/32)", "may be unable to reach", "until it is recreated"} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
}
