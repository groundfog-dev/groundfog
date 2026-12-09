package dns

import (
	"crypto"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	mdns "github.com/miekg/dns"
	dnsv1 "google.golang.org/api/dns/v1"

	"github.com/linuxuser586/gcpemu/internal/apierr"
	"github.com/linuxuser586/gcpemu/internal/store"
)

// DNSSEC keys (#1387). Turning DNSSEC on generates one key-signing key
// (KSK) and one zone-signing key (ZSK); turning it off deletes them. They
// are kept in their own namespace with their private halves, so a
// Persistent Instance signs with the same DNSSEC keys, and its DS stays
// right, across restarts. No API returns a private half.

const (
	kindDNSKey     = "dns#dnsKey"
	kindDNSKeyList = "dns#dnsKeysListResponse"

	flagsKSK = 257
	flagsZSK = 256
)

// keyRec is a stored DNSSEC key: the dnsKeys resource without digests,
// and the private key in BIND's private-key format.
type keyRec struct {
	Key     *dnsv1.DnsKey `json:"key"`
	Private string        `json:"private"`
}

// dnskey returns the key's DNSKEY record at origin.
func (k *keyRec) dnskey(origin string) *mdns.DNSKEY {
	flags := uint16(flagsZSK)
	if k.Key.Type == keySigning {
		flags = flagsKSK
	}
	return &mdns.DNSKEY{
		Hdr:   mdns.RR_Header{Name: origin, Rrtype: mdns.TypeDNSKEY, Class: mdns.ClassINET, Ttl: defaultApexTTL},
		Flags: flags, Protocol: 3, Algorithm: algorithms[k.Key.Algorithm].num, PublicKey: k.Key.PublicKey,
	}
}

// signer returns the key's private half.
func (k *keyRec) signer(origin string) (crypto.Signer, error) {
	p, err := k.dnskey(origin).NewPrivateKey(k.Private)
	if err != nil {
		return nil, err
	}
	sg, ok := p.(crypto.Signer)
	if !ok {
		return nil, fmt.Errorf("dnssec key %s: %T is not a signer", k.Key.Id, p)
	}
	return sg, nil
}

// generateKeys makes a zone's KSK and ZSK as its key specs say. They get
// their ids when they are stored (enableDNSSEC).
func generateKeys(origin string, specs []*dnsv1.DnsKeySpec, now time.Time) ([]*keyRec, error) {
	var out []*keyRec
	for _, typ := range []string{keySigning, zoneSigning} {
		var spec *dnsv1.DnsKeySpec
		for _, k := range specs {
			if k.KeyType == typ {
				spec = k
			}
		}
		if spec == nil {
			return nil, fmt.Errorf("dnssec: no %s key spec", typ)
		}
		k := &keyRec{Key: &dnsv1.DnsKey{
			Kind: kindDNSKey, Type: typ,
			Algorithm: spec.Algorithm, KeyLength: spec.KeyLength, IsActive: true, CreationTime: rfc3339(now),
		}}
		rr := k.dnskey(origin)
		priv, err := rr.Generate(int(spec.KeyLength))
		if err != nil {
			return nil, fmt.Errorf("dnssec: generate %s: %w", typ, err)
		}
		k.Key.PublicKey = rr.PublicKey
		k.Key.KeyTag = int64(rr.KeyTag())
		k.Private = rr.PrivateKeyString(priv)
		out = append(out, k)
	}
	return out, nil
}

// newSalt returns a zone's NSEC3 salt: 8 random bytes, in hex.
func newSalt() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return strings.ToUpper(hex.EncodeToString(b))
}

func keyKey(zk, id string) string {
	n, _ := strconv.ParseInt(id, 10, 64)
	return seqKey(zk, n)
}

// enableDNSSEC stores a zone's new DNSSEC keys, numbered from zr's next
// key id, and gives it a new NSEC3 salt. zr is stored by the caller.
func enableDNSSEC(tx store.Tx, zk string, zr *zoneRec, keys []*keyRec) error {
	for _, k := range keys {
		k.Key.Id = strconv.FormatInt(zr.NextKeyID, 10)
		zr.NextKeyID++
		if err := store.PutJSON(tx, nsKeys, keyKey(zk, k.Key.Id), k); err != nil {
			return err
		}
	}
	zr.Salt = newSalt()
	return nil
}

// deleteKeys removes every DNSSEC key of zone zk.
func deleteKeys(tx store.Tx, zk string) error {
	var keys []string
	tx.Scan(nsKeys, zk+"/", func(k string, _ []byte) bool { keys = append(keys, k); return true })
	for _, k := range keys {
		if err := tx.Delete(nsKeys, k); err != nil {
			return err
		}
	}
	return nil
}

// zoneKeys returns the stored DNSSEC keys of zone zk, by id.
func zoneKeys(tx store.Tx, zk string) []*keyRec {
	recs, _ := store.ListJSON[keyRec](tx, nsKeys, zk+"/")
	out := make([]*keyRec, len(recs))
	for i := range recs {
		out[i] = &recs[i]
	}
	return out
}

// digestTypes parses the digestType parameter: comma-separated sha1,
// sha256 or sha384, sha256 when absent.
func digestTypes(r *http.Request) ([]string, error) {
	v := r.URL.Query().Get("digestType")
	if v == "" {
		return []string{"sha256"}, nil
	}
	var out []string
	for _, d := range strings.Split(v, ",") {
		d = strings.TrimSpace(d)
		if _, ok := digestAlgs[d]; !ok {
			return nil, errInvalid("parameters.digestType", v)
		}
		out = append(out, d)
	}
	return out, nil
}

var digestAlgs = map[string]uint8{"sha1": mdns.SHA1, "sha256": mdns.SHA256, "sha384": mdns.SHA384}

// resource returns the dnsKeys resource of k: a KSK with its digests.
func (k *keyRec) resource(origin string, digests []string) *dnsv1.DnsKey {
	out := *k.Key
	if k.Key.Type == keySigning {
		rr := k.dnskey(origin)
		for _, d := range digests {
			out.Digests = append(out.Digests, &dnsv1.DnsKeyDigest{Type: d, Digest: rr.ToDS(digestAlgs[d]).Digest})
		}
	}
	return &out
}

func (s *Service) listDNSKeys(w http.ResponseWriter, r *http.Request) {
	zr, err := s.zoneFor(r, "dns.dnsKeys.list")
	if err != nil {
		apierr.Write(w, err)
		return
	}
	digests, err := digestTypes(r)
	if err != nil {
		apierr.Write(w, err)
		return
	}
	// Every key is on the first page: Terraform's google_dns_keys does
	// not follow nextPageToken.
	out := &dnsv1.DnsKeysListResponse{Kind: kindDNSKeyList, DnsKeys: []*dnsv1.DnsKey{}}
	_ = s.env.Store.View(func(tx store.Tx) error {
		for _, k := range zoneKeys(tx, zoneKey(zr.Project, zr.Zone.Name)) {
			out.DnsKeys = append(out.DnsKeys, k.resource(zr.Zone.DnsName, digests))
		}
		return nil
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Service) getDNSKey(w http.ResponseWriter, r *http.Request) {
	zr, err := s.zoneFor(r, "dns.dnsKeys.get")
	if err != nil {
		apierr.Write(w, err)
		return
	}
	digests, err := digestTypes(r)
	if err != nil {
		apierr.Write(w, err)
		return
	}
	id := r.PathValue("dnsKeyId")
	var k keyRec
	err = s.env.Store.View(func(tx store.Tx) error {
		if n, err := strconv.ParseInt(id, 10, 64); err != nil || n < 0 || strconv.FormatInt(n, 10) != id {
			return store.ErrNotFound
		}
		return store.GetJSON(tx, nsKeys, keyKey(zoneKey(zr.Project, zr.Zone.Name), id), &k)
	})
	if err != nil {
		apierr.Write(w, errNotFound("parameters.dnsKeyId", id))
		return
	}
	writeJSON(w, http.StatusOK, k.resource(zr.Zone.DnsName, digests))
}
