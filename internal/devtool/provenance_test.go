package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

const (
	digestA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	digestB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// twoSums is a release's SHA256SUMS with two binaries.
const twoSums = digestA + "  groundfog-linux-amd64\n" + digestB + "  groundfog-windows-amd64.exe\n"

// twoFiles is twoSums, parsed.
var twoFiles = []summedFile{{digest: digestA, name: "groundfog-linux-amd64"}, {digest: digestB, name: "groundfog-windows-amd64.exe"}}

// sigstoreBundle is a Sigstore bundle whose DSSE envelope holds an in-toto
// statement of predicateType over subjects, each "name=digest". Its
// verification material is a stand-in: provenanceBundles never reads it.
func sigstoreBundle(predicateType string, subjects ...string) json.RawMessage {
	var subj []string
	for _, s := range subjects {
		name, digest, _ := strings.Cut(s, "=")
		subj = append(subj, fmt.Sprintf(`{"name":%q,"digest":{"sha256":%q}}`, name, digest))
	}
	statement := fmt.Sprintf(`{"_type":"https://in-toto.io/Statement/v1","subject":[%s],"predicateType":%q,"predicate":{}}`,
		strings.Join(subj, ","), predicateType)
	return json.RawMessage(fmt.Sprintf(`{
  "mediaType": "application/vnd.dev.sigstore.bundle.v0.3+json",
  "verificationMaterial": {"certificate": {"rawBytes": "Y2VydA=="}},
  "dsseEnvelope": {"payload": %q, "payloadType": "application/vnd.in-toto+json", "signatures": [{"sig": "c2ln"}]}
}`, base64.StdEncoding.EncodeToString([]byte(statement))))
}

const (
	slsa = slsaProvenance
	spdx = "https://spdx.dev/Document/v2.3"
)

func TestProvenanceBundlesKeepsOnlyTheProvenance(t *testing.T) {
	prov := sigstoreBundle(slsa, "groundfog-linux-amd64="+digestA, "groundfog-windows-amd64.exe="+digestB)
	found := map[string][]json.RawMessage{
		digestA: {sigstoreBundle(spdx, "groundfog-linux-amd64="+digestA), prov},
		digestB: {prov, sigstoreBundle(spdx, "groundfog-windows-amd64.exe="+digestB)},
	}
	got, err := provenanceBundles(twoFiles, found)
	if err != nil {
		t.Fatal(err)
	}
	want := compactJSON(t, prov) + "\n"
	if string(got) != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func compactJSON(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// A provenance statement that leaves out a binary in SHA256SUMS would ship
// a bundle that cannot verify it, so it is refused.
func TestProvenanceBundlesRefusesAnUncoveredBinary(t *testing.T) {
	cases := map[string]map[string][]json.RawMessage{
		"no attestations": {
			digestA: {sigstoreBundle(slsa, "groundfog-linux-amd64="+digestA)},
		},
		"only an SBOM": {
			digestA: {sigstoreBundle(slsa, "groundfog-linux-amd64="+digestA)},
			digestB: {sigstoreBundle(spdx, "groundfog-windows-amd64.exe="+digestB)},
		},
		"provenance for another digest": {
			digestA: {sigstoreBundle(slsa, "groundfog-linux-amd64="+digestA)},
			digestB: {sigstoreBundle(slsa, "groundfog-linux-amd64="+digestA)},
		},
	}
	for name, found := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := provenanceBundles(twoFiles, found)
			if err == nil || !strings.Contains(err.Error(), "groundfog-windows-amd64.exe") {
				t.Errorf("err = %v, want one naming groundfog-windows-amd64.exe", err)
			}
		})
	}
}

func TestParseSums(t *testing.T) {
	files, err := parseSums([]byte(twoSums))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(files, twoFiles) {
		t.Errorf("got %v, want %v", files, twoFiles)
	}
}

// A line parseSums can't read would leave a binary unchecked, so it is
// refused rather than skipped.
func TestParseSumsRefusesAnUnreadableLine(t *testing.T) {
	for name, line := range map[string]string{
		"one space":    digestA + " groundfog-linux-amd64",
		"short digest": "abc123  groundfog-linux-amd64",
		"no name":      digestA + "  ",
		"blank line":   "",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseSums([]byte(twoSums + line + "\n")); err == nil {
				t.Errorf("parseSums accepted %q", line)
			}
		})
	}
}
