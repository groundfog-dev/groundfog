package dns

import (
	"bytes"
	"encoding/base32"

	mdns "github.com/miekg/dns"
)

// Names next to a name, for minimally covering NSEC and NSEC3 records
// (RFC 4470, RFC 7129): the successor and predecessor of a name in the
// canonical order of RFC 4034 6.1, and the hashes next to an NSEC3 hash.

const maxNameLen = 255 // octets of a name in wire form
const maxLabelLen = 63

// wireLabels returns the labels of an absolute name as raw octets.
func wireLabels(name string) [][]byte {
	buf := make([]byte, maxNameLen+1)
	n, err := mdns.PackDomainName(mdns.Fqdn(name), buf, 0, nil, false)
	if err != nil {
		return nil
	}
	var out [][]byte
	for off := 0; off < n && buf[off] != 0; off += int(buf[off]) + 1 {
		out = append(out, bytes.Clone(buf[off+1:off+1+int(buf[off])]))
	}
	return out
}

// wireLen is the length in wire form of a name made of labels.
func wireLen(labels [][]byte) int {
	n := 1
	for _, l := range labels {
		n += len(l) + 1
	}
	return n
}

// nameOf returns labels as a name in presentation form.
func nameOf(labels [][]byte) string {
	var wire []byte
	for _, l := range labels {
		wire = append(wire, byte(len(l)))
		wire = append(wire, l...)
	}
	wire = append(wire, 0)
	s, _, err := mdns.UnpackDomainName(wire, 0)
	if err != nil {
		return "."
	}
	return s
}

// successor returns the first name after name: its child "\000", or, for
// a name too long for one, name with a zero octet added to its first label.
func successor(name string) string {
	labels := wireLabels(name)
	if len(labels) == 0 {
		return name
	}
	if wireLen(labels)+2 <= maxNameLen {
		return nameOf(append([][]byte{{0}}, labels...))
	}
	if len(labels[0]) < maxLabelLen && wireLen(labels)+1 <= maxNameLen {
		labels[0] = append(labels[0], 0)
		return nameOf(labels)
	}
	return name
}

// predecessor returns a name just before name, after every name that can
// sort between it and name in practice: the first label made one smaller
// (its last octet dropped if zero, or decremented and the label filled
// with 0xff), then 0xff labels prepended up to the name length limit.
// A decrement that would land on an upper-case letter goes below 'A', as
// canonical order compares letters in lower case.
//
// Two names have no such predecessor short of an existing name: one whose
// first label is a lone zero octet (its predecessor is its parent, which
// exists), and one already at the length limit. For them the result does
// not sort before name, so the NSEC covers nothing and a validator finds
// the answer bogus rather than trusting a false proof.
func predecessor(name string) string {
	labels := wireLabels(name)
	if len(labels) == 0 {
		return name
	}
	first := labels[0]
	if last := first[len(first)-1]; last == 0 {
		first = first[:len(first)-1]
	} else {
		last--
		if last >= 'A' && last <= 'Z' {
			last = 'A' - 1
		}
		first[len(first)-1] = last
		for len(first) < maxLabelLen && wireLen(labels)+1 <= maxNameLen {
			first = append(first, 0xff)
			labels[0] = first
		}
	}
	if len(first) == 0 {
		labels = labels[1:]
	} else {
		labels[0] = first
	}
	for room := maxNameLen - wireLen(labels); room >= 2; room = maxNameLen - wireLen(labels) {
		labels = append([][]byte{bytes.Repeat([]byte{0xff}, min(maxLabelLen, room-1))}, labels...)
	}
	return nameOf(labels)
}

var b32hex = base32.HexEncoding.WithPadding(base32.NoPadding)

// hashAdd returns an NSEC3 hash, in upper-case base32hex, plus d (1 or
// -1), wrapping around.
func hashAdd(h string, d int) string {
	b, err := b32hex.DecodeString(h)
	if err != nil {
		return h
	}
	for i := len(b) - 1; i >= 0; i-- {
		if d > 0 {
			b[i]++
			if b[i] != 0 {
				break
			}
		} else {
			b[i]--
			if b[i] != 0xff {
				break
			}
		}
	}
	return b32hex.EncodeToString(b)
}
