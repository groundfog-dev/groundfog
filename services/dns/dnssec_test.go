package dns_test

import (
	"bytes"
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	mdns "github.com/miekg/dns"
	dnsv1 "google.golang.org/api/dns/v1"

	"github.com/linuxuser586/gcpemu/emutest"
)

// signedZone creates a public zone with DNSSEC on and nonExistence ne
// ("" for the default).
func signedZone(t *testing.T, c *dnsv1.Service, name, dnsName, ne string) *dnsv1.ManagedZone {
	t.Helper()
	z, err := c.ManagedZones.Create(proj, &dnsv1.ManagedZone{Name: name, DnsName: dnsName, Description: "signed",
		DnssecConfig: &dnsv1.ManagedZoneDnsSecConfig{State: "on", NonExistence: ne}}).Do()
	if err != nil {
		t.Fatal(err)
	}
	return z
}

func TestDNSSECDefaults(t *testing.T) {
	inst := emutest.Start(t, []string{"dns"})
	c := newClient(t, inst.GatewayURL()+"/")
	signedZone(t, c, "signed", "polyappic.test.", "")
	z, err := c.ManagedZones.Get(proj, "signed").Do()
	if err != nil {
		t.Fatal(err)
	}
	d := z.DnssecConfig
	if d == nil || d.State != "on" || d.NonExistence != "nsec3" || d.Kind != "dns#managedZoneDnsSecConfig" {
		t.Fatalf("dnssecConfig = %+v", d)
	}
	got := map[string]string{}
	for _, k := range d.DefaultKeySpecs {
		if k.Kind != "dns#dnsKeySpec" {
			t.Errorf("key spec kind = %q", k.Kind)
		}
		got[k.KeyType] = k.Algorithm + "/" + strconv.FormatInt(k.KeyLength, 10)
	}
	want := map[string]string{"keySigning": "rsasha256/2048", "zoneSigning": "rsasha256/1024"}
	if len(got) != 2 || got["keySigning"] != want["keySigning"] || got["zoneSigning"] != want["zoneSigning"] {
		t.Fatalf("defaultKeySpecs = %v, want %v", got, want)
	}
}

func TestDNSSECRejected(t *testing.T) {
	inst := emutest.Start(t, []string{"dns"})
	c := newClient(t, inst.GatewayURL()+"/")
	on := func(specs ...*dnsv1.DnsKeySpec) *dnsv1.ManagedZoneDnsSecConfig {
		return &dnsv1.ManagedZoneDnsSecConfig{State: "on", DefaultKeySpecs: specs}
	}
	ksk := func(alg string, n int64) *dnsv1.DnsKeySpec {
		return &dnsv1.DnsKeySpec{KeyType: "keySigning", Algorithm: alg, KeyLength: n}
	}
	zsk := func(alg string, n int64) *dnsv1.DnsKeySpec {
		return &dnsv1.DnsKeySpec{KeyType: "zoneSigning", Algorithm: alg, KeyLength: n}
	}
	net := &dnsv1.ManagedZonePrivateVisibilityConfig{Networks: []*dnsv1.ManagedZonePrivateVisibilityConfigNetwork{
		{NetworkUrl: "projects/" + proj + "/global/networks/default"}}}
	for _, tc := range []struct {
		name string
		z    dnsv1.ManagedZone
	}{
		{"rsasha1", dnsv1.ManagedZone{DnssecConfig: on(ksk("rsasha1", 2048), zsk("rsasha1", 1024))}},
		{"unknown algorithm", dnsv1.ManagedZone{DnssecConfig: on(ksk("ed25519", 256), zsk("ed25519", 256))}},
		{"short KSK", dnsv1.ManagedZone{DnssecConfig: on(ksk("rsasha256", 1024), zsk("rsasha256", 1024))}},
		{"ZSK 512", dnsv1.ManagedZone{DnssecConfig: on(ksk("rsasha512", 2048), zsk("rsasha512", 512))}},
		{"ecdsa length", dnsv1.ManagedZone{DnssecConfig: on(ksk("ecdsap256sha256", 384), zsk("ecdsap256sha256", 256))}},
		{"KSK only", dnsv1.ManagedZone{DnssecConfig: on(ksk("rsasha256", 2048))}},
		{"no length", dnsv1.ManagedZone{DnssecConfig: on(ksk("rsasha256", 2048), zsk("rsasha256", 0))}},
		{"no algorithm", dnsv1.ManagedZone{DnssecConfig: on(ksk("", 2048), zsk("rsasha256", 1024))}},
		{"bad nonExistence", dnsv1.ManagedZone{DnssecConfig: &dnsv1.ManagedZoneDnsSecConfig{State: "on", NonExistence: "nsec5"}}},
		{"transfer", dnsv1.ManagedZone{DnssecConfig: &dnsv1.ManagedZoneDnsSecConfig{State: "transfer"}}},
		{"private", dnsv1.ManagedZone{Visibility: "private", PrivateVisibilityConfig: net, DnssecConfig: on()}},
		{"peering", dnsv1.ManagedZone{Visibility: "private", PrivateVisibilityConfig: net, DnssecConfig: on(),
			PeeringConfig: &dnsv1.ManagedZonePeeringConfig{TargetNetwork: &dnsv1.ManagedZonePeeringConfigTargetNetwork{NetworkUrl: "projects/" + proj + "/global/networks/other"}}}},
		{"forwarding", dnsv1.ManagedZone{Visibility: "private", PrivateVisibilityConfig: net, DnssecConfig: on(),
			ForwardingConfig: &dnsv1.ManagedZoneForwardingConfig{TargetNameServers: []*dnsv1.ManagedZoneForwardingConfigNameServerTarget{{Ipv4Address: "10.0.0.1"}}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			z := tc.z
			z.Name, z.DnsName, z.Description = "rejected", "rejected.test.", "x"
			_, err := c.ManagedZones.Create(proj, &z).Do()
			wantErr(t, err, 400, "invalid")
		})
	}

	// While DNSSEC is on, its key specs and nonExistence cannot change.
	signedZone(t, c, "signed", "polyappic.test.", "nsec3")
	_, err := c.ManagedZones.Patch(proj, "signed", &dnsv1.ManagedZone{DnssecConfig: &dnsv1.ManagedZoneDnsSecConfig{State: "on", NonExistence: "nsec"}}).Do()
	wantErr(t, err, 400, "invalid")
	_, err = c.ManagedZones.Patch(proj, "signed", &dnsv1.ManagedZone{DnssecConfig: on(ksk("ecdsap256sha256", 256), zsk("ecdsap256sha256", 256))}).Do()
	wantErr(t, err, 400, "invalid")
	// A patch that leaves out state keeps it.
	_, err = c.ManagedZones.Patch(proj, "signed", &dnsv1.ManagedZone{DnssecConfig: &dnsv1.ManagedZoneDnsSecConfig{NonExistence: "nsec"}}).Do()
	wantErr(t, err, 400, "invalid")
	if keys := keysByType(t, c, "signed"); len(keys) != 2 {
		t.Fatalf("keys after a rejected patch = %v", keys)
	}
	// Repeating them unchanged, as Terraform does, is fine.
	if _, err := c.ManagedZones.Patch(proj, "signed", &dnsv1.ManagedZone{Description: "again", DnssecConfig: &dnsv1.ManagedZoneDnsSecConfig{State: "on", NonExistence: "nsec3",
		DefaultKeySpecs: []*dnsv1.DnsKeySpec{ksk("rsasha256", 2048), zsk("rsasha256", 1024)}}}).Do(); err != nil {
		t.Fatalf("unchanged config: %v", err)
	}

	// DS record sets belong in public zones only.
	if _, err := c.ManagedZones.Create(proj, &dnsv1.ManagedZone{Name: "inside", DnsName: "inside.test.", Description: "x",
		Visibility: "private", PrivateVisibilityConfig: net}).Do(); err != nil {
		t.Fatal(err)
	}
	ds := rrset("child.inside.test.", "DS", 300, "12345 8 2 "+strings.Repeat("ab", 32))
	_, err = c.Changes.Create(proj, "inside", &dnsv1.Change{Additions: []*dnsv1.ResourceRecordSet{ds}}).Do()
	wantErr(t, err, 400, "invalid")
}

// dnskey rebuilds the DNSKEY record a dnsKeys resource describes.
func dnskey(t *testing.T, origin string, k *dnsv1.DnsKey) *mdns.DNSKEY {
	t.Helper()
	algs := map[string]uint8{"rsasha256": 8, "rsasha512": 10, "ecdsap256sha256": 13, "ecdsap384sha384": 14}
	flags := map[string]uint16{"keySigning": 257, "zoneSigning": 256}
	if algs[k.Algorithm] == 0 || flags[k.Type] == 0 {
		t.Fatalf("key %s: algorithm %q type %q", k.Id, k.Algorithm, k.Type)
	}
	return &mdns.DNSKEY{Hdr: mdns.RR_Header{Name: origin, Rrtype: mdns.TypeDNSKEY, Class: mdns.ClassINET},
		Flags: flags[k.Type], Protocol: 3, Algorithm: algs[k.Algorithm], PublicKey: k.PublicKey}
}

// keysByType lists a zone's keys and returns them by type.
func keysByType(t *testing.T, c *dnsv1.Service, zone string) map[string]*dnsv1.DnsKey {
	t.Helper()
	l, err := c.DnsKeys.List(proj, zone).Do()
	if err != nil {
		t.Fatal(err)
	}
	if l.Kind != "dns#dnsKeysListResponse" || l.NextPageToken != "" {
		t.Fatalf("list = %+v", l)
	}
	out := map[string]*dnsv1.DnsKey{}
	for _, k := range l.DnsKeys {
		out[k.Type] = k
	}
	if len(out) != len(l.DnsKeys) {
		t.Fatalf("keys = %+v", l.DnsKeys)
	}
	return out
}

func TestDNSKeysAPI(t *testing.T) {
	inst := emutest.Start(t, []string{"dns"})
	c := newClient(t, inst.GatewayURL()+"/")
	signedZone(t, c, "signed", "polyappic.test.", "")
	keys := keysByType(t, c, "signed")
	ksk, zsk := keys["keySigning"], keys["zoneSigning"]
	if len(keys) != 2 || ksk == nil || zsk == nil {
		t.Fatalf("keys = %v", keys)
	}
	if ksk.Id != "0" || zsk.Id != "1" {
		t.Errorf("ids = %q, %q; want 0, 1", ksk.Id, zsk.Id)
	}
	for _, k := range []*dnsv1.DnsKey{ksk, zsk} {
		if k.Kind != "dns#dnsKey" || k.Algorithm != "rsasha256" || !k.IsActive || k.PublicKey == "" {
			t.Errorf("key = %+v", k)
		}
		if _, err := time.Parse(time.RFC3339, k.CreationTime); err != nil {
			t.Errorf("creationTime %q: %v", k.CreationTime, err)
		}
		if want := dnskey(t, "polyappic.test.", k).KeyTag(); k.KeyTag != int64(want) {
			t.Errorf("key %s keyTag = %d, want %d", k.Id, k.KeyTag, want)
		}
	}
	if ksk.KeyLength != 2048 || zsk.KeyLength != 1024 {
		t.Errorf("key lengths = %d, %d", ksk.KeyLength, zsk.KeyLength)
	}
	if len(zsk.Digests) != 0 {
		t.Errorf("ZSK digests = %+v", zsk.Digests)
	}
	ds := dnskey(t, "polyappic.test.", ksk).ToDS(mdns.SHA256)
	if len(ksk.Digests) != 1 || ksk.Digests[0].Type != "sha256" || !strings.EqualFold(ksk.Digests[0].Digest, ds.Digest) {
		t.Fatalf("KSK digests = %+v, want sha256 %s", ksk.Digests, ds.Digest)
	}

	// digestType chooses the digests, in order.
	g, err := c.DnsKeys.Get(proj, "signed", "0").DigestType("sha1,sha384").Do()
	if err != nil {
		t.Fatal(err)
	}
	k := dnskey(t, "polyappic.test.", g)
	if len(g.Digests) != 2 || g.Digests[0].Type != "sha1" || g.Digests[1].Type != "sha384" ||
		!strings.EqualFold(g.Digests[0].Digest, k.ToDS(mdns.SHA1).Digest) || !strings.EqualFold(g.Digests[1].Digest, k.ToDS(mdns.SHA384).Digest) {
		t.Fatalf("digests = %+v", g.Digests)
	}
	l, err := c.DnsKeys.List(proj, "signed").DigestType("sha1,sha384").Do()
	if err != nil || len(l.DnsKeys) != 2 {
		t.Fatalf("list with digestType: %v %+v", err, l)
	}
	_, err = c.DnsKeys.Get(proj, "signed", "0").DigestType("md5").Do()
	wantErr(t, err, 400, "invalid")
	_, err = c.DnsKeys.Get(proj, "signed", "7").Do()
	wantErr(t, err, 404, "notFound")

	// An unsigned zone has no keys.
	if _, err := c.ManagedZones.Create(proj, &dnsv1.ManagedZone{Name: "plain", DnsName: "plain.test.", Description: "x"}).Do(); err != nil {
		t.Fatal(err)
	}
	if keys := keysByType(t, c, "plain"); len(keys) != 0 {
		t.Fatalf("unsigned zone keys = %v", keys)
	}
}

func TestDNSKeysLifecycle(t *testing.T) {
	inst := emutest.Start(t, []string{"dns"})
	c := newClient(t, inst.GatewayURL()+"/")
	signedZone(t, c, "signed", "polyappic.test.", "")
	first := keysByType(t, c, "signed")

	// rrsets.list shows only the record sets the user made.
	rl, err := c.ResourceRecordSets.List(proj, "signed").Do()
	if err != nil {
		t.Fatal(err)
	}
	for _, rs := range rl.Rrsets {
		if rs.Type != "SOA" && rs.Type != "NS" {
			t.Errorf("rrsets.list shows %s %s", rs.Name, rs.Type)
		}
	}

	setState := func(state string) {
		t.Helper()
		if _, err := c.ManagedZones.Patch(proj, "signed", &dnsv1.ManagedZone{DnssecConfig: &dnsv1.ManagedZoneDnsSecConfig{State: state}}).Do(); err != nil {
			t.Fatalf("state %s: %v", state, err)
		}
	}
	setState("off")
	if keys := keysByType(t, c, "signed"); len(keys) != 0 {
		t.Fatalf("keys after off = %v", keys)
	}
	setState("on")
	second := keysByType(t, c, "signed")
	if second["keySigning"].Id != "2" || second["zoneSigning"].Id != "3" {
		t.Fatalf("ids after re-enable = %q, %q; want 2, 3", second["keySigning"].Id, second["zoneSigning"].Id)
	}
	if second["keySigning"].PublicKey == first["keySigning"].PublicKey {
		t.Fatal("re-enabling DNSSEC kept the old KSK")
	}

	// Deleting the zone deletes its keys: a new zone of the same name has
	// only its own.
	if err := c.ManagedZones.Delete(proj, "signed").Do(); err != nil {
		t.Fatal(err)
	}
	signedZone(t, c, "signed", "polyappic.test.", "")
	third := keysByType(t, c, "signed")
	if len(third) != 2 || third["keySigning"].Id != "0" {
		l, _ := c.DnsKeys.List(proj, "signed").Do()
		t.Fatalf("keys of the new zone = %+v", l.DnsKeys)
	}
}

// queryDO queries with EDNS0 (4096 bytes) and the DO bit set as do says.
func queryDO(t *testing.T, addr, proto, name string, qtype uint16, do bool) *mdns.Msg {
	t.Helper()
	m := new(mdns.Msg)
	m.SetQuestion(name, qtype)
	m.SetEdns0(4096, do)
	cl := &mdns.Client{Net: proto, Timeout: 5 * time.Second}
	r, _, err := cl.Exchange(m, addr)
	if err != nil {
		t.Fatalf("%s %s %s: %v", proto, name, mdns.TypeToString[qtype], err)
	}
	if r.AuthenticatedData {
		t.Errorf("%s %s: AD set", name, mdns.TypeToString[qtype])
	}
	return r
}

type rrsetKey struct {
	name string
	typ  uint16
}

// rrsets groups a section's records other than RRSIGs into record sets,
// and its RRSIGs by the record set they cover.
func rrsets(section []mdns.RR) (map[rrsetKey][]mdns.RR, map[rrsetKey][]*mdns.RRSIG) {
	sets, sigs := map[rrsetKey][]mdns.RR{}, map[rrsetKey][]*mdns.RRSIG{}
	for _, rr := range section {
		n := strings.ToLower(rr.Header().Name)
		if s, ok := rr.(*mdns.RRSIG); ok {
			k := rrsetKey{n, s.TypeCovered}
			sigs[k] = append(sigs[k], s)
			continue
		}
		k := rrsetKey{n, rr.Header().Rrtype}
		sets[k] = append(sets[k], rr)
	}
	return sets, sigs
}

// verifySection checks that every record set in section, except those of
// the types in unsigned, has an RRSIG that verifies, now, against one of
// keys, and returns the key tags that signed each.
func verifySection(t *testing.T, what string, section []mdns.RR, keys []*mdns.DNSKEY, unsigned ...uint16) map[rrsetKey]uint16 {
	t.Helper()
	sets, sigs := rrsets(section)
	out := map[rrsetKey]uint16{}
	for k, set := range sets {
		if slices.Contains(unsigned, k.typ) {
			continue
		}
		ok := false
		for _, sig := range sigs[k] {
			for _, key := range keys {
				if sig.KeyTag == key.KeyTag() && sig.Verify(key, set) == nil && sig.ValidityPeriod(time.Now()) {
					ok, out[k] = true, key.KeyTag()
				}
			}
		}
		if !ok {
			t.Errorf("%s: %s %s has no valid signature (sigs %v)", what, k.name, mdns.TypeToString[k.typ], sigs[k])
		}
	}
	return out
}

func hasType(section []mdns.RR, typ ...uint16) bool {
	for _, rr := range section {
		if slices.Contains(typ, rr.Header().Rrtype) {
			return true
		}
	}
	return false
}

// zoneKeys returns a signed zone's KSK and ZSK as DNSKEY records, from
// the dnsKeys API.
func zoneKeys(t *testing.T, c *dnsv1.Service, zone, origin string) (ksk, zsk *mdns.DNSKEY) {
	t.Helper()
	keys := keysByType(t, c, zone)
	return dnskey(t, origin, keys["keySigning"]), dnskey(t, origin, keys["zoneSigning"])
}

func TestDNSSECSignedAnswers(t *testing.T) {
	inst := emutest.Start(t, []string{"dns"})
	c := newClient(t, inst.GatewayURL()+"/")
	addr := inst.Endpoint("dns")
	signedZone(t, c, "signed", "polyappic.test.", "")
	if _, err := c.Changes.Create(proj, "signed", &dnsv1.Change{Additions: []*dnsv1.ResourceRecordSet{
		rrset("www.polyappic.test.", "A", 300, "192.0.2.1", "192.0.2.2"),
	}}).Do(); err != nil {
		t.Fatal(err)
	}
	ksk, zsk := zoneKeys(t, c, "signed", "polyappic.test.")

	for _, proto := range []string{"udp", "tcp"} {
		r := queryDO(t, addr, proto, "www.polyappic.test.", mdns.TypeA, true)
		if r.Rcode != mdns.RcodeSuccess || !hasType(r.Answer, mdns.TypeA) {
			t.Fatalf("%s www A = %v", proto, r)
		}
		if opt := r.IsEdns0(); opt == nil || !opt.Do() {
			t.Errorf("%s: response DO bit clear", proto)
		}
		if signers := verifySection(t, proto+" www A", r.Answer, []*mdns.DNSKEY{zsk}); len(signers) != 1 {
			t.Errorf("%s: signed sets = %v", proto, signers)
		}
	}

	// The DNSKEY set is signed by the KSK, whose DS matches dnsKeys.
	r := queryDO(t, addr, "tcp", "polyappic.test.", mdns.TypeDNSKEY, true)
	var served []*mdns.DNSKEY
	for _, rr := range r.Answer {
		if k, ok := rr.(*mdns.DNSKEY); ok {
			served = append(served, k)
		}
	}
	if len(served) != 2 {
		t.Fatalf("DNSKEY answer = %v", r.Answer)
	}
	signers := verifySection(t, "DNSKEY", r.Answer, []*mdns.DNSKEY{ksk})
	if signers[rrsetKey{"polyappic.test.", mdns.TypeDNSKEY}] != ksk.KeyTag() {
		t.Fatalf("DNSKEY signed by %v, want KSK %d", signers, ksk.KeyTag())
	}
	for _, k := range served {
		if k.Flags == 257 && k.ToDS(mdns.SHA256).Digest != ksk.ToDS(mdns.SHA256).Digest {
			t.Fatalf("served KSK %v does not match dnsKeys", k)
		}
	}

	// Without DO: no signatures, the DO bit clear, the keys still served.
	for _, q := range []struct {
		name string
		typ  uint16
	}{{"www.polyappic.test.", mdns.TypeA}, {"nope.polyappic.test.", mdns.TypeA}, {"www.polyappic.test.", mdns.TypeTXT}, {"polyappic.test.", mdns.TypeDNSKEY}} {
		r := queryDO(t, addr, "udp", q.name, q.typ, false)
		if opt := r.IsEdns0(); opt == nil || opt.Do() {
			t.Errorf("%s: response OPT = %v", q.name, opt)
		}
		if hasType(append(r.Answer, r.Ns...), mdns.TypeRRSIG, mdns.TypeNSEC, mdns.TypeNSEC3) {
			t.Errorf("%s %s without DO: %v", q.name, mdns.TypeToString[q.typ], r)
		}
	}
	if r := queryDO(t, addr, "udp", "polyappic.test.", mdns.TypeDNSKEY, false); len(r.Answer) != 2 {
		t.Errorf("DNSKEY without DO = %v", r.Answer)
	}
}

// canonicalLess orders names as RFC 4034 6.1 does: label by label from
// the root, each label's octets compared with letters in lower case.
func canonicalLess(a, b string) bool {
	labels := func(n string) [][]byte {
		buf := make([]byte, 256)
		end, err := mdns.PackDomainName(mdns.Fqdn(n), buf, 0, nil, false)
		if err != nil {
			panic(err)
		}
		var out [][]byte
		for off := 0; off < end && buf[off] != 0; off += int(buf[off]) + 1 {
			out = append([][]byte{bytes.ToLower(buf[off+1 : off+1+int(buf[off])])}, out...)
		}
		return out
	}
	la, lb := labels(a), labels(b)
	for i := 0; i < len(la) && i < len(lb); i++ {
		if c := bytes.Compare(la[i], lb[i]); c != 0 {
			return c < 0
		}
	}
	return len(la) < len(lb)
}

// nsecCovers reports whether an NSEC record proves name does not exist.
func nsecCovers(n *mdns.NSEC, name string) bool {
	return canonicalLess(n.Hdr.Name, name) && canonicalLess(name, n.NextDomain)
}

// proofs is the NSEC or NSEC3 records of a response's authority section.
type proofs []mdns.RR

func (p proofs) covers(name string) bool {
	for _, rr := range p {
		switch v := rr.(type) {
		case *mdns.NSEC:
			if nsecCovers(v, name) {
				return true
			}
		case *mdns.NSEC3:
			// miekg's Cover counts the owner's own hash as covered.
			if v.Cover(name) && !v.Match(name) {
				return true
			}
		}
	}
	return false
}

// matches returns the bitmap of the record matching name, and whether one does.
func (p proofs) matches(name string) ([]uint16, bool) {
	for _, rr := range p {
		switch v := rr.(type) {
		case *mdns.NSEC:
			if strings.EqualFold(v.Hdr.Name, name) {
				return v.TypeBitMap, true
			}
		case *mdns.NSEC3:
			if v.Match(name) {
				return v.TypeBitMap, true
			}
		}
	}
	return nil, false
}

func TestDNSSECDenial(t *testing.T) {
	inst := emutest.Start(t, []string{"dns"})
	c := newClient(t, inst.GatewayURL()+"/")
	addr := inst.Endpoint("dns")
	// Names in each zone besides the apex; ent.<origin> is an empty
	// non-terminal and wild.<origin> holds only a wildcard.
	existing := []string{"", "www.", "x.ent.", "ent.", "*.wild.", "wild."}
	for _, ne := range []string{"nsec", "nsec3"} {
		t.Run(ne, func(t *testing.T) {
			origin := ne + ".polyappic.test."
			signedZone(t, c, ne, origin, ne)
			if _, err := c.Changes.Create(proj, ne, &dnsv1.Change{Additions: []*dnsv1.ResourceRecordSet{
				rrset("www."+origin, "A", 300, "192.0.2.1"),
				rrset("x.ent."+origin, "A", 300, "192.0.2.2"),
				rrset("*.wild."+origin, "A", 300, "192.0.2.3"),
			}}).Do(); err != nil {
				t.Fatal(err)
			}
			_, zsk := zoneKeys(t, c, ne, origin)
			ask := func(name string, qtype uint16, rcode int) (*mdns.Msg, proofs) {
				t.Helper()
				r := queryDO(t, addr, "tcp", name+origin, qtype, true)
				if r.Rcode != rcode {
					t.Fatalf("%s %s: rcode %s, want %s", name, mdns.TypeToString[qtype], mdns.RcodeToString[r.Rcode], mdns.RcodeToString[rcode])
				}
				what := name + " " + mdns.TypeToString[qtype]
				verifySection(t, what+" answer", r.Answer, []*mdns.DNSKEY{zsk})
				verifySection(t, what+" authority", r.Ns, []*mdns.DNSKEY{zsk})
				var p proofs
				for _, rr := range r.Ns {
					if rr.Header().Rrtype == mdns.TypeNSEC || rr.Header().Rrtype == mdns.TypeNSEC3 {
						p = append(p, rr)
					}
				}
				// Minimally covering: no proof denies a name that exists.
				for _, e := range existing {
					if p.covers(e + origin) {
						t.Errorf("%s: a proof covers %q, which exists", what, e+origin)
					}
				}
				return r, p
			}
			mustCover := func(what string, p proofs, names ...string) {
				t.Helper()
				for _, n := range names {
					if !p.covers(n + origin) {
						t.Errorf("%s: nothing covers %q in %v", what, n+origin, p)
					}
				}
			}
			mustMatch := func(what string, p proofs, name string, has, hasNot uint16) {
				t.Helper()
				bitmap, ok := p.matches(name + origin)
				if !ok {
					t.Errorf("%s: nothing matches %q in %v", what, name+origin, p)
					return
				}
				if (has != 0 && !slices.Contains(bitmap, has)) || slices.Contains(bitmap, hasNot) {
					t.Errorf("%s: bitmap of %q = %v", what, name+origin, bitmap)
				}
			}

			// NXDOMAIN: the name and the wildcard at its closest encloser
			// don't exist (NSEC3: and the closest encloser does).
			_, p := ask("no.such.", mdns.TypeA, mdns.RcodeNameError)
			if ne == "nsec" {
				mustCover("NXDOMAIN", p, "no.such.", "*.")
			} else {
				// The next closer name, below the closest encloser.
				mustCover("NXDOMAIN", p, "such.", "*.")
				mustMatch("NXDOMAIN", p, "", mdns.TypeSOA, 0)
			}

			// NODATA at a name with data, and at an empty non-terminal.
			_, p = ask("www.", mdns.TypeTXT, mdns.RcodeSuccess)
			mustMatch("NODATA", p, "www.", mdns.TypeA, mdns.TypeTXT)
			_, p = ask("ent.", mdns.TypeA, mdns.RcodeSuccess)
			mustMatch("ENT NODATA", p, "ent.", 0, mdns.TypeA)

			// Wildcard answer: the RRSIG shows the expansion, and the
			// name itself does not exist.
			r, p := ask("foo.wild.", mdns.TypeA, mdns.RcodeSuccess)
			for _, rr := range r.Answer {
				if sig, ok := rr.(*mdns.RRSIG); ok && int(sig.Labels) != mdns.CountLabel(origin)+1 {
					t.Errorf("wildcard RRSIG labels = %d", sig.Labels)
				}
			}
			if !hasType(r.Answer, mdns.TypeA) {
				t.Fatalf("wildcard answer = %v", r)
			}
			mustCover("wildcard answer", p, "foo.wild.")

			// Wildcard NODATA: both proofs.
			_, p = ask("foo.wild.", mdns.TypeTXT, mdns.RcodeSuccess)
			mustCover("wildcard NODATA", p, "foo.wild.")
			mustMatch("wildcard NODATA", p, "*.wild.", mdns.TypeA, mdns.TypeTXT)
			if ne == "nsec3" {
				mustMatch("wildcard NODATA", p, "wild.", 0, mdns.TypeA)
			}
		})
	}
}

// dnskeys returns the DNSKEY records in a section.
func dnskeys(section []mdns.RR) []*mdns.DNSKEY {
	var out []*mdns.DNSKEY
	for _, rr := range section {
		if k, ok := rr.(*mdns.DNSKEY); ok {
			out = append(out, k)
		}
	}
	return out
}

// dsRecord is the DS rrdata a zone's KSK gives its parent, from dnsKeys
// the way Terraform's google_dns_keys builds ds_record.
func dsRecord(t *testing.T, c *dnsv1.Service, zone string) string {
	t.Helper()
	ksk := keysByType(t, c, zone)["keySigning"]
	digestTypes := map[string]int{"sha1": 1, "sha256": 2, "sha384": 4}
	algs := map[string]int{"rsasha256": 8, "rsasha512": 10, "ecdsap256sha256": 13, "ecdsap384sha384": 14}
	d := ksk.Digests[0]
	return strconv.FormatInt(ksk.KeyTag, 10) + " " + strconv.Itoa(algs[ksk.Algorithm]) + " " + strconv.Itoa(digestTypes[d.Type]) + " " + d.Digest
}

func TestDNSSECChain(t *testing.T) {
	inst := emutest.Start(t, []string{"dns"})
	c := newClient(t, inst.GatewayURL()+"/")
	addr := inst.Endpoint("dns")
	signedZone(t, c, "parent", "polyappic.test.", "")
	signedZone(t, c, "child", "mail.polyappic.test.", "nsec")
	if _, err := c.Changes.Create(proj, "child", &dnsv1.Change{Additions: []*dnsv1.ResourceRecordSet{
		rrset("smtp.mail.polyappic.test.", "A", 300, "192.0.2.25"),
	}}).Do(); err != nil {
		t.Fatal(err)
	}
	// The user publishes the child's delegation and DS in the parent.
	if _, err := c.Changes.Create(proj, "parent", &dnsv1.Change{Additions: []*dnsv1.ResourceRecordSet{
		rrset("mail.polyappic.test.", "NS", 300, "ns-cloud-a1.googledomains.com."),
		rrset("mail.polyappic.test.", "DS", 300, dsRecord(t, c, "child")),
	}}).Do(); err != nil {
		t.Fatal(err)
	}

	// The trust anchor: the parent's KSK, from its dnsKeys.
	anchor, _ := zoneKeys(t, c, "parent", "polyappic.test.")
	r := queryDO(t, addr, "tcp", "polyappic.test.", mdns.TypeDNSKEY, true)
	verifySection(t, "parent DNSKEY", r.Answer, []*mdns.DNSKEY{anchor})
	parentKeys := dnskeys(r.Answer)

	// The child's DS comes from the parent, signed by the parent.
	r = queryDO(t, addr, "tcp", "mail.polyappic.test.", mdns.TypeDS, true)
	verifySection(t, "child DS", r.Answer, parentKeys)
	var ds *mdns.DS
	for _, rr := range r.Answer {
		if d, ok := rr.(*mdns.DS); ok {
			ds = d
		}
	}
	if ds == nil {
		t.Fatalf("DS answer = %v", r)
	}
	for _, rr := range r.Answer {
		if sig, ok := rr.(*mdns.RRSIG); ok && sig.SignerName != "polyappic.test." {
			t.Fatalf("DS signed by %s", sig.SignerName)
		}
	}

	// The child's DNSKEY set is signed by the key the DS names.
	r = queryDO(t, addr, "tcp", "mail.polyappic.test.", mdns.TypeDNSKEY, true)
	var childKSK *mdns.DNSKEY
	for _, k := range dnskeys(r.Answer) {
		if k.Flags == 257 && strings.EqualFold(k.ToDS(ds.DigestType).Digest, ds.Digest) && k.KeyTag() == ds.KeyTag {
			childKSK = k
		}
	}
	if childKSK == nil {
		t.Fatalf("no child KSK matches DS %v in %v", ds, r.Answer)
	}
	verifySection(t, "child DNSKEY", r.Answer, []*mdns.DNSKEY{childKSK})
	childKeys := dnskeys(r.Answer)

	// And a record in the child verifies against the child's keys.
	r = queryDO(t, addr, "tcp", "smtp.mail.polyappic.test.", mdns.TypeA, true)
	if signers := verifySection(t, "child A", r.Answer, childKeys); len(signers) != 1 {
		t.Fatalf("child A = %v", r)
	}

	// Without DO, the parent still answers the DS query.
	if r := queryDO(t, addr, "udp", "mail.polyappic.test.", mdns.TypeDS, false); !hasType(r.Answer, mdns.TypeDS) {
		t.Fatalf("DS without DO = %v", r)
	}
}

func TestDNSSECReferral(t *testing.T) {
	inst := emutest.Start(t, []string{"dns"})
	c := newClient(t, inst.GatewayURL()+"/")
	addr := inst.Endpoint("dns")
	for _, ne := range []string{"nsec", "nsec3"} {
		t.Run(ne, func(t *testing.T) {
			origin := ne + ".polyappic.test."
			signedZone(t, c, ne, origin, ne)
			if _, err := c.Changes.Create(proj, ne, &dnsv1.Change{Additions: []*dnsv1.ResourceRecordSet{
				rrset("secure."+origin, "NS", 300, "ns1.example.net."),
				rrset("secure."+origin, "DS", 300, "12345 13 2 "+strings.Repeat("AB", 32)),
				rrset("insecure."+origin, "NS", 300, "ns1.example.net."),
			}}).Do(); err != nil {
				t.Fatal(err)
			}
			_, zsk := zoneKeys(t, c, ne, origin)

			// A signed delegation: the DS and its RRSIG; the NS set is not signed.
			r := queryDO(t, addr, "tcp", "host.secure."+origin, mdns.TypeA, true)
			if !hasType(r.Ns, mdns.TypeNS) || !hasType(r.Ns, mdns.TypeDS) {
				t.Fatalf("secure referral = %v", r)
			}
			if signers := verifySection(t, "secure referral", r.Ns, []*mdns.DNSKEY{zsk}, mdns.TypeNS); len(signers) != 1 {
				t.Fatalf("secure referral signed sets = %v", signers)
			}

			// An insecure one: a signed proof that there is no DS.
			r = queryDO(t, addr, "tcp", "host.insecure."+origin, mdns.TypeA, true)
			if !hasType(r.Ns, mdns.TypeNS) || hasType(r.Ns, mdns.TypeDS) {
				t.Fatalf("insecure referral = %v", r)
			}
			verifySection(t, "insecure referral", r.Ns, []*mdns.DNSKEY{zsk}, mdns.TypeNS)
			var p proofs
			for _, rr := range r.Ns {
				if rr.Header().Rrtype == mdns.TypeNSEC || rr.Header().Rrtype == mdns.TypeNSEC3 {
					p = append(p, rr)
				}
			}
			bitmap, ok := p.matches("insecure." + origin)
			if !ok || !slices.Contains(bitmap, mdns.TypeNS) || slices.Contains(bitmap, mdns.TypeDS) || slices.Contains(bitmap, mdns.TypeSOA) {
				t.Fatalf("no-DS proof = %v", p)
			}
		})
	}
}

func TestDNSSECPersistentRestart(t *testing.T) {
	dir := t.TempDir()
	start := func() *emutest.Instance {
		return emutest.Start(t, []string{"dns"}, emutest.WithTestDataDir(t, dir))
	}
	inst := start()
	c := newClient(t, inst.GatewayURL()+"/")
	signedZone(t, c, "signed", "polyappic.test.", "")
	before := keysByType(t, c, "signed")
	ksk, _ := zoneKeys(t, c, "signed", "polyappic.test.")
	if err := inst.Close(context.Background()); err != nil {
		t.Fatal(err)
	}

	inst = start()
	c = newClient(t, inst.GatewayURL()+"/")
	after := keysByType(t, c, "signed")
	for typ, k := range before {
		if a := after[typ]; a == nil || a.Id != k.Id || a.KeyTag != k.KeyTag || a.PublicKey != k.PublicKey {
			t.Fatalf("%s after restart = %+v, want %+v", typ, a, k)
		}
	}
	// The restarted Instance signs with the same KSK.
	r := queryDO(t, inst.Endpoint("dns"), "tcp", "polyappic.test.", mdns.TypeDNSKEY, true)
	verifySection(t, "DNSKEY after restart", r.Answer, []*mdns.DNSKEY{ksk})

	// Turning DNSSEC off takes the keys out of DNSKEY answers.
	if _, err := c.ManagedZones.Patch(proj, "signed", &dnsv1.ManagedZone{DnssecConfig: &dnsv1.ManagedZoneDnsSecConfig{State: "off"}}).Do(); err != nil {
		t.Fatal(err)
	}
	r = queryDO(t, inst.Endpoint("dns"), "tcp", "polyappic.test.", mdns.TypeDNSKEY, true)
	if r.Rcode != mdns.RcodeSuccess || len(r.Answer) != 0 || hasType(r.Ns, mdns.TypeRRSIG, mdns.TypeNSEC, mdns.TypeNSEC3) {
		t.Fatalf("DNSKEY after off = %v", r)
	}
}

func TestDNSSECSignatureReuse(t *testing.T) {
	inst := emutest.Start(t, []string{"dns"})
	c := newClient(t, inst.GatewayURL()+"/")
	addr := inst.Endpoint("dns")
	specs := []*dnsv1.DnsKeySpec{
		{KeyType: "keySigning", Algorithm: "ecdsap256sha256", KeyLength: 256},
		{KeyType: "zoneSigning", Algorithm: "ecdsap256sha256", KeyLength: 256},
	}
	if _, err := c.ManagedZones.Create(proj, &dnsv1.ManagedZone{Name: "ec", DnsName: "ec.polyappic.test.", Description: "x",
		DnssecConfig: &dnsv1.ManagedZoneDnsSecConfig{State: "on", DefaultKeySpecs: specs}}).Do(); err != nil {
		t.Fatal(err)
	}
	www := rrset("www.ec.polyappic.test.", "A", 300, "192.0.2.1")
	if _, err := c.Changes.Create(proj, "ec", &dnsv1.Change{Additions: []*dnsv1.ResourceRecordSet{www}}).Do(); err != nil {
		t.Fatal(err)
	}
	_, zsk := zoneKeys(t, c, "ec", "ec.polyappic.test.")
	sig := func() *mdns.RRSIG {
		t.Helper()
		r := queryDO(t, addr, "tcp", "www.ec.polyappic.test.", mdns.TypeA, true)
		verifySection(t, "www A", r.Answer, []*mdns.DNSKEY{zsk})
		for _, rr := range r.Answer {
			if s, ok := rr.(*mdns.RRSIG); ok {
				return s
			}
		}
		t.Fatalf("no RRSIG in %v", r)
		return nil
	}
	first := sig()
	now := time.Now()
	inception, expiration := time.Unix(int64(first.Inception), 0), time.Unix(int64(first.Expiration), 0)
	if d := now.Add(-time.Hour).Sub(inception); d < -time.Minute || d > time.Minute {
		t.Errorf("inception %v, want an hour before %v", inception, now)
	}
	if d := expiration.Sub(inception); d != 21*24*time.Hour+time.Hour {
		t.Errorf("validity = %v", d)
	}
	// ECDSA signatures differ each time they are made: the same one again
	// means it was kept.
	if again := sig(); again.Signature != first.Signature {
		t.Error("an unchanged record set was signed again")
	}
	// A changed record set is signed afresh.
	if _, err := c.Changes.Create(proj, "ec", &dnsv1.Change{Deletions: []*dnsv1.ResourceRecordSet{www},
		Additions: []*dnsv1.ResourceRecordSet{rrset("www.ec.polyappic.test.", "A", 300, "192.0.2.2")}}).Do(); err != nil {
		t.Fatal(err)
	}
	if changed := sig(); changed.Signature == first.Signature {
		t.Error("a changed record set kept its old signature")
	}
}
