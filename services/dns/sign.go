package dns

import (
	"crypto"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	mdns "github.com/miekg/dns"
)

// Online signing (ADR 0100, #1387). A signed zone's answers carry RRSIGs
// and proofs of non-existence only when the query sets the DO bit. A
// record set's signature is made when an answer first needs it and kept
// until the record set changes or too little of its validity is left;
// proofs of non-existence are made for each answer.

const (
	sigValidity = 21 * 24 * time.Hour
	sigRefresh  = 1533600 * time.Second // re-sign once less validity than this remains
	sigBackdate = time.Hour             // inception, before now
)

// zoneSec is a signed zone's signing state in the query index.
type zoneSec struct {
	ksk, zsk signingKey
	nsec3    bool
	salt     string // hex
	cache    *sigCache
}

// signingKey is one DNSSEC key of a signed zone, ready to sign with.
type signingKey struct {
	rr     *mdns.DNSKEY
	tag    uint16
	signer crypto.Signer
}

// sigCache holds a zone's record set signatures by the record set they
// cover. It lives across index rebuilds while the zone's DNSSEC keys stay
// the same. Old versions of record sets are not tracked, so it is emptied
// when it reaches maxCachedSigs.
type sigCache struct {
	mu sync.Mutex
	m  map[string]*mdns.RRSIG
}

const maxCachedSigs = 4096

// newZoneSec loads a zone's DNSSEC keys; nil if it has no usable KSK and ZSK.
func newZoneSec(origin string, keys []*keyRec, nsec3 bool, salt string, cache *sigCache) *zoneSec {
	sec := &zoneSec{nsec3: nsec3, salt: salt, cache: cache}
	for _, k := range keys {
		sg, err := k.signer(origin)
		if err != nil {
			return nil
		}
		rr := k.dnskey(origin)
		sk := signingKey{rr: rr, tag: rr.KeyTag(), signer: sg}
		if k.Key.Type == keySigning {
			sec.ksk = sk
		} else {
			sec.zsk = sk
		}
	}
	if sec.ksk.rr == nil || sec.zsk.rr == nil {
		return nil
	}
	return sec
}

// cacheID names a zone's signature cache: new DNSSEC keys start afresh.
func cacheID(zk string, keys []*keyRec) string {
	id := zk
	for _, k := range keys {
		id += "/" + k.Key.Id
	}
	return id
}

// sign returns the RRSIG over set, a record set of one owner and type: by
// the KSK for the DNSKEY set and by the ZSK otherwise. The RRSIG's owner
// is set's, and a set owned by a wildcard gets the label count of a
// wildcard expansion. With cache, the signature is kept for the next
// answer with the same record set; proofs of non-existence, made for one
// answer, are not kept.
func (z *zoneIdx) sign(set []mdns.RR, now time.Time, cache bool) *mdns.RRSIG {
	sec := z.sec
	h := set[0].Header()
	key := sec.zsk
	if h.Rrtype == mdns.TypeDNSKEY {
		key = sec.ksk
	}
	var ck string
	if cache {
		ck = sigCacheKey(set)
		sec.cache.mu.Lock()
		sig := sec.cache.m[ck]
		sec.cache.mu.Unlock()
		if sig != nil && time.Unix(int64(sig.Expiration), 0).Sub(now) >= sigRefresh {
			return mdns.Copy(sig).(*mdns.RRSIG)
		}
	}
	sig := &mdns.RRSIG{
		Hdr:        mdns.RR_Header{Ttl: h.Ttl},
		Algorithm:  key.rr.Algorithm,
		KeyTag:     key.tag,
		SignerName: z.origin,
		Inception:  uint32(now.Add(-sigBackdate).Unix()),
		Expiration: uint32(now.Add(sigValidity).Unix()),
	}
	if err := sig.Sign(key.signer, set); err != nil {
		return nil
	}
	if cache {
		sec.cache.mu.Lock()
		if len(sec.cache.m) >= maxCachedSigs {
			clear(sec.cache.m)
		}
		sec.cache.m[ck] = sig
		sec.cache.mu.Unlock()
	}
	return mdns.Copy(sig).(*mdns.RRSIG)
}

// sigCacheKey identifies a record set by its owner, type, TTL and data.
func sigCacheKey(set []mdns.RR) string {
	lines := make([]string, len(set))
	for i, rr := range set {
		lines[i] = strings.ToLower(rr.String())
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// signSection returns the RRSIGs over each record set in section. Records
// owned by qname that came from wildcard are signed as the wildcard's.
func (z *zoneIdx) signSection(section []mdns.RR, qname, wildcard string, now time.Time) []mdns.RR {
	return z.signSets(section, qname, wildcard, now, true)
}

// signProofs returns the RRSIGs over proofs of non-existence, uncached.
func (z *zoneIdx) signProofs(proofs []mdns.RR, now time.Time) []mdns.RR {
	return z.signSets(proofs, "", "", now, false)
}

func (z *zoneIdx) signSets(section []mdns.RR, qname, wildcard string, now time.Time, cache bool) []mdns.RR {
	type key struct {
		name string
		typ  uint16
	}
	var order []key
	sets := map[key][]mdns.RR{}
	for _, rr := range section {
		if rr.Header().Rrtype == mdns.TypeRRSIG {
			continue
		}
		k := key{strings.ToLower(rr.Header().Name), rr.Header().Rrtype}
		if sets[k] == nil {
			order = append(order, k)
		}
		sets[k] = append(sets[k], rr)
	}
	var out []mdns.RR
	for _, k := range order {
		set := sets[k]
		owner := set[0].Header().Name
		if wildcard != "" && k.name == qname {
			set = copyRRs(set, wildcard)
		}
		if sig := z.sign(set, now, cache); sig != nil {
			sig.Hdr.Name = owner
			out = append(out, sig)
		}
	}
	return out
}

// signResult adds signatures and proofs of non-existence to a lookup in a
// signed zone for a query with the DO bit set.
func (z *zoneIdx) signResult(r *lookupResult, qname string, now time.Time) {
	if r.referral {
		// The NS set and glue of a delegation are not signed; the
		// child's DS set is, or a proof that it has none.
		if set := z.names[r.deleg][mdns.TypeDS]; set != nil {
			ds := copyRRs(set.records(), "")
			r.ns = append(r.ns, ds...)
			r.ns = append(r.ns, z.signSection(ds, qname, "", now)...)
		} else {
			proof := []mdns.RR{z.match(r.deleg)}
			r.ns = append(r.ns, proof...)
			r.ns = append(r.ns, z.signProofs(proof, now)...)
		}
		return
	}
	r.answer = append(r.answer, z.signSection(r.answer, qname, r.wild, now)...)
	r.extra = append(r.extra, z.signSection(r.extra, qname, "", now)...)
	proofs := z.proofs(r, qname)
	r.ns = append(r.ns, z.signSection(r.ns, qname, "", now)...)
	r.ns = append(r.ns, proofs...)
	r.ns = append(r.ns, z.signProofs(proofs, now)...)
}

// proofs returns the NSEC or NSEC3 records an answer needs: that qname or
// a wildcard does not exist, or that qname has no data of the type asked.
func (z *zoneIdx) proofs(r *lookupResult, qname string) []mdns.RR {
	var out []mdns.RR
	add := func(rr mdns.RR) {
		for _, o := range out {
			if strings.EqualFold(o.Header().Name, rr.Header().Name) {
				return
			}
		}
		out = append(out, rr)
	}
	// noName proves qname does not exist below its closest encloser: with
	// NSEC3, the next closer name's hash is covered, and with encloser the
	// closest encloser's matched as well; with NSEC, qname is covered.
	noName := func(encloser bool) {
		if !z.sec.nsec3 {
			add(z.cover(qname))
			return
		}
		if encloser {
			add(z.match(r.ce))
		}
		add(z.cover(nextCloser(qname, r.ce)))
	}
	switch {
	case r.rcode == mdns.RcodeNameError:
		noName(true)
		add(z.cover("*." + r.ce))
	case r.rcode != mdns.RcodeSuccess:
	case len(r.answer) == 0 && r.wild != "":
		noName(true)
		add(z.match(r.wild))
	case len(r.answer) == 0:
		add(z.match(qname))
	case r.wild != "":
		// The RRSIG's label count shows the closest encloser.
		noName(false)
	}
	return out
}

// nextCloser returns the name one label longer than ce on the way to qname.
func nextCloser(qname, ce string) string {
	n := qname
	for parent(n) != ce && parent(n) != "" {
		n = parent(n)
	}
	return n
}

// types returns the types of the record sets at name, in order.
func (z *zoneIdx) types(name string) []uint16 {
	var out []uint16
	for t := range z.names[name] {
		out = append(out, t)
	}
	slices.Sort(out)
	return out
}

// denialTTL is the TTL of a proof of non-existence: the lesser of the SOA's
// TTL and its minimum (RFC 9077).
func (z *zoneIdx) denialTTL() uint32 {
	if z.soa == nil {
		return defaultApexTTL
	}
	return min(z.soa.Hdr.Ttl, z.soa.Minttl)
}

// match returns the NSEC or NSEC3 record of a name that exists, or is an
// empty non-terminal, listing the types it has.
func (z *zoneIdx) match(name string) mdns.RR {
	types := z.types(name)
	if !z.sec.nsec3 {
		bitmap := append(types, mdns.TypeRRSIG, mdns.TypeNSEC)
		slices.Sort(bitmap)
		return &mdns.NSEC{Hdr: z.denialHdr(name, mdns.TypeNSEC), NextDomain: successor(name), TypeBitMap: slices.Compact(bitmap)}
	}
	insecure := name != z.origin && z.names[name][mdns.TypeNS] != nil && z.names[name][mdns.TypeDS] == nil
	if len(types) > 0 && !insecure {
		types = append(types, mdns.TypeRRSIG)
		slices.Sort(types)
	}
	h := z.hash(name)
	return z.nsec3(h, hashAdd(h, 1), types)
}

// cover returns a minimally covering NSEC or NSEC3 record for a name that
// does not exist: it covers that name, or its hash, and nothing else.
func (z *zoneIdx) cover(name string) mdns.RR {
	if !z.sec.nsec3 {
		return &mdns.NSEC{Hdr: z.denialHdr(predecessor(name), mdns.TypeNSEC), NextDomain: successor(name),
			TypeBitMap: []uint16{mdns.TypeRRSIG, mdns.TypeNSEC}}
	}
	h := z.hash(name)
	return z.nsec3(hashAdd(h, -1), hashAdd(h, 1), nil)
}

func (z *zoneIdx) denialHdr(owner string, typ uint16) mdns.RR_Header {
	return mdns.RR_Header{Name: owner, Rrtype: typ, Class: mdns.ClassINET, Ttl: z.denialTTL()}
}

// NSEC3 parameters, as Cloud DNS publishes them: SHA-1, one extra
// iteration, no opt-out, and an 8-byte salt fixed per zone.
const nsec3Iterations = 1

func (z *zoneIdx) hash(name string) string {
	return mdns.HashName(name, mdns.SHA1, nsec3Iterations, z.sec.salt)
}

func (z *zoneIdx) nsec3(ownerHash, nextHash string, types []uint16) *mdns.NSEC3 {
	return &mdns.NSEC3{
		Hdr:  z.denialHdr(strings.ToLower(ownerHash)+"."+z.origin, mdns.TypeNSEC3),
		Hash: mdns.SHA1, Iterations: nsec3Iterations,
		SaltLength: uint8(len(z.sec.salt) / 2), Salt: z.sec.salt,
		HashLength: 20, NextDomain: nextHash, TypeBitMap: types,
	}
}
