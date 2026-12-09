package dns

import (
	"fmt"
	"slices"

	mdns "github.com/miekg/dns"
	dnsv1 "google.golang.org/api/dns/v1"

	"github.com/linuxuser586/gcpemu/internal/apierr"
)

// DNSSEC configuration (#1387): a public zone with dnssecConfig.state "on"
// has one key-signing and one zone-signing key (dnskeys.go) and is signed
// online when answers are sent (sign.go, ADR 0100).

const (
	kindDnssecConfig = "dns#managedZoneDnsSecConfig"
	kindKeySpec      = "dns#dnsKeySpec"

	keySigning  = "keySigning"
	zoneSigning = "zoneSigning"

	dnssecOn       = "on"
	dnssecOff      = "off"
	dnssecTransfer = "transfer"

	nonExistNSEC  = "nsec"
	nonExistNSEC3 = "nsec3"
)

// algorithm is a DNSSEC signing algorithm Cloud DNS offers, with the key
// lengths it allows for each key type.
type algorithm struct {
	num       uint8
	kskLength []int64
	zskLength []int64
}

var algorithms = map[string]algorithm{
	"rsasha256":       {mdns.RSASHA256, []int64{2048}, []int64{1024, 2048}},
	"rsasha512":       {mdns.RSASHA512, []int64{2048}, []int64{1024, 2048}},
	"ecdsap256sha256": {mdns.ECDSAP256SHA256, []int64{256}, []int64{256}},
	"ecdsap384sha384": {mdns.ECDSAP384SHA384, []int64{384}, []int64{384}},
}

// defaultKeySpecs are the key specs of a zone that turns DNSSEC on without
// naming any.
func defaultKeySpecs() []*dnsv1.DnsKeySpec {
	return []*dnsv1.DnsKeySpec{
		{Kind: kindKeySpec, KeyType: keySigning, Algorithm: "rsasha256", KeyLength: 2048},
		{Kind: kindKeySpec, KeyType: zoneSigning, Algorithm: "rsasha256", KeyLength: 1024},
	}
}

// dnssecEnabled reports whether z is signed.
func dnssecEnabled(z *dnsv1.ManagedZone) bool {
	return z != nil && z.DnssecConfig != nil && z.DnssecConfig.State == dnssecOn
}

const dnssecField = "entity.managedZone.dnssecConfig"

// normalizeDnssec validates z's dnssecConfig and fills its defaults.
func normalizeDnssec(z *dnsv1.ManagedZone) error {
	d := z.DnssecConfig
	if d == nil {
		return nil
	}
	d.Kind = kindDnssecConfig
	switch d.State {
	case "", dnssecOff:
	case dnssecOn:
		if z.Visibility == visibilityPriv || z.ForwardingConfig != nil || z.PeeringConfig != nil {
			return apierr.InvalidArgument("Invalid value for '%s.state': DNSSEC cannot be turned on for a private zone.", dnssecField)
		}
	case dnssecTransfer:
		return apierr.InvalidArgument("Invalid value for '%s.state': '%s' is not supported by the emulator.", dnssecField, d.State)
	default:
		return errInvalid(dnssecField+".state", d.State)
	}
	switch d.NonExistence {
	case "":
		if d.State == dnssecOn {
			d.NonExistence = nonExistNSEC3
		}
	case nonExistNSEC, nonExistNSEC3:
	default:
		return errInvalid(dnssecField+".nonExistence", d.NonExistence)
	}
	if len(d.DefaultKeySpecs) == 0 {
		if d.State == dnssecOn {
			d.DefaultKeySpecs = defaultKeySpecs()
		}
		return nil
	}
	return validateKeySpecs(d.DefaultKeySpecs)
}

// validateKeySpecs requires one complete key-signing and one complete
// zone-signing spec, each with an algorithm and length Cloud DNS allows.
func validateKeySpecs(specs []*dnsv1.DnsKeySpec) error {
	seen := map[string]bool{}
	for i, k := range specs {
		f := fmt.Sprintf("%s.defaultKeySpecs[%d]", dnssecField, i)
		if k == nil {
			return errRequired(f)
		}
		k.Kind = kindKeySpec
		switch {
		case k.KeyType != keySigning && k.KeyType != zoneSigning:
			return errInvalid(f+".keyType", k.KeyType)
		case seen[k.KeyType]:
			return errInvalid(f+".keyType", k.KeyType)
		case k.Algorithm == "":
			return errInvalid(f+".algorithm", k.Algorithm)
		case k.KeyLength == 0:
			return errInvalid(f+".keyLength", k.KeyLength)
		}
		seen[k.KeyType] = true
		a, ok := algorithms[k.Algorithm]
		if !ok {
			return errInvalid(f+".algorithm", k.Algorithm)
		}
		lengths := a.zskLength
		if k.KeyType == keySigning {
			lengths = a.kskLength
		}
		if !slices.Contains(lengths, k.KeyLength) {
			return errInvalid(f+".keyLength", k.KeyLength)
		}
	}
	if !seen[keySigning] || !seen[zoneSigning] {
		return apierr.InvalidArgument("Invalid value for '%s.defaultKeySpecs': one keySigning and one zoneSigning key spec are required.", dnssecField)
	}
	return nil
}

// inheritDnssec returns the dnssecConfig a patch or update sets: in, with
// old's state where in leaves it out, and with old's key specs and
// nonExistence where in leaves them out and both have DNSSEC on, so that
// repeating "state: on" alone keeps them.
func inheritDnssec(old, in *dnsv1.ManagedZoneDnsSecConfig) *dnsv1.ManagedZoneDnsSecConfig {
	if in == nil || old == nil {
		return in
	}
	cp := *in
	if cp.State == "" {
		cp.State = old.State
	}
	if cp.State != dnssecOn || old.State != dnssecOn {
		return &cp
	}
	if len(cp.DefaultKeySpecs) == 0 {
		cp.DefaultKeySpecs = old.DefaultKeySpecs
	}
	if cp.NonExistence == "" {
		cp.NonExistence = old.NonExistence
	}
	return &cp
}

// checkDnssecChange rejects a change to a signed zone's key specs or
// nonExistence. old and nz are already normalized.
func checkDnssecChange(old, nz *dnsv1.ManagedZone) error {
	if !dnssecEnabled(old) || !dnssecEnabled(nz) {
		return nil
	}
	o, n := old.DnssecConfig, nz.DnssecConfig
	if n.NonExistence != o.NonExistence {
		return apierr.InvalidArgument("Invalid value for '%s.nonExistence': it cannot be changed while DNSSEC is on.", dnssecField)
	}
	if !sameKeySpecs(o.DefaultKeySpecs, n.DefaultKeySpecs) {
		return apierr.InvalidArgument("Invalid value for '%s.defaultKeySpecs': they cannot be changed while DNSSEC is on.", dnssecField)
	}
	return nil
}

// sameKeySpecs compares two validated key spec lists by key type.
func sameKeySpecs(a, b []*dnsv1.DnsKeySpec) bool {
	spec := func(l []*dnsv1.DnsKeySpec) map[string]string {
		m := map[string]string{}
		for _, k := range l {
			m[k.KeyType] = fmt.Sprintf("%s/%d", k.Algorithm, k.KeyLength)
		}
		return m
	}
	sa, sb := spec(a), spec(b)
	return len(sa) == len(sb) && sa[keySigning] == sb[keySigning] && sa[zoneSigning] == sb[zoneSigning]
}
