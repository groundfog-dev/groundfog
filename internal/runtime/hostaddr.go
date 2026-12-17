package runtime

import (
	"net"
	"net/netip"
	"slices"
)

// HostAddr is an address of a host interface, with its subnet's length.
type HostAddr struct {
	Interface string
	Prefix    netip.Prefix
}

func (a HostAddr) String() string { return a.Interface + " (" + a.Prefix.String() + ")" }

// HostAddrs returns the addresses of this host's interfaces. In a
// container they are the container's, and on a VM runtime they are not the
// ones the runtime's networks share a host with.
func HostAddrs() ([]HostAddr, error) {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []HostAddr
	for _, ifi := range ifs {
		addrs, err := ifi.Addrs()
		if err != nil {
			continue // gone since it was listed
		}
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(n.IP)
			ones, bits := n.Mask.Size()
			if ip = ip.Unmap(); ok && bits == ip.BitLen() {
				out = append(out, HostAddr{Interface: ifi.Name, Prefix: netip.PrefixFrom(ip, ones)})
			}
		}
	}
	return out, nil
}

// OutsideNetworks returns the addrs that no runtime network put on the
// host. A network's bridge, and the emulator's own interface on it, have
// the network's whole subnet; subnets are those of the runtime's networks.
func OutsideNetworks(addrs []HostAddr, subnets []netip.Prefix) []HostAddr {
	return slices.DeleteFunc(slices.Clone(addrs), func(a HostAddr) bool {
		return slices.Contains(subnets, a.Prefix.Masked())
	})
}
