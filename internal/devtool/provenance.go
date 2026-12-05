package main

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// provenanceRepo is the repository whose releases provenance-bundle reads.
// Attestations made before the move to groundfog-dev stay stored under it
// (#1307).
const provenanceRepo = "linuxuser586/gcpemu"

// runProvenanceBundle writes a release's SLSA provenance, exported from its
// GitHub attestations, to a .intoto.jsonl file (#1318), so the release can
// carry it as an asset that verifies offline:
//
//	go run ./internal/devtool provenance-bundle v0.18.0 gcpemu.intoto.jsonl
//
// It needs an authenticated gh. Releases before v0.10.0 have no
// attestations, so it fails for them.
func runProvenanceBundle(args []string) error {
	if len(args) != 2 {
		return errors.New("usage: provenance-bundle <tag> <out.intoto.jsonl>")
	}
	tag, out := args[0], args[1]
	sums, err := gh("release", "download", tag, "-R", provenanceRepo, "-p", "SHA256SUMS", "-O", "-")
	if err != nil {
		return err
	}
	files, err := parseSums(sums)
	if err != nil {
		return fmt.Errorf("%s: %w", tag, err)
	}
	bundlesByDigest := map[string][]json.RawMessage{}
	for _, f := range files {
		digest := f.digest
		body, err := gh("api", fmt.Sprintf("repos/%s/attestations/sha256:%s?per_page=100", provenanceRepo, digest))
		if err != nil && strings.Contains(err.Error(), "HTTP 404") {
			// None: provenanceBundles names the binary.
			continue
		}
		if err != nil {
			return err
		}
		var page struct {
			Attestations []struct {
				Bundle json.RawMessage `json:"bundle"`
			} `json:"attestations"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return fmt.Errorf("attestations for sha256:%s: %w", digest, err)
		}
		for _, a := range page.Attestations {
			bundlesByDigest[digest] = append(bundlesByDigest[digest], a.Bundle)
		}
	}
	jsonl, err := provenanceBundles(sums, bundlesByDigest)
	if err != nil {
		return fmt.Errorf("%s: %w", tag, err)
	}
	return os.WriteFile(out, jsonl, 0o644)
}

// gh runs the GitHub CLI and returns its standard output.
func gh(args ...string) ([]byte, error) {
	cmd := exec.Command("gh", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("gh %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// slsaProvenance is the predicate type actions/attest-build-provenance
// records; the SBOM attestations on the same binaries carry another.
const slsaProvenance = "https://slsa.dev/provenance/v1"

// provenanceBundles picks a release's SLSA provenance out of the Sigstore
// bundles found for its binaries, keyed by sha256 digest, and returns it
// as .intoto.jsonl: one compact bundle a line, each once. Every binary in
// SHA256SUMS must be a subject of the provenance.
func provenanceBundles(sums []byte, bundlesByDigest map[string][]json.RawMessage) ([]byte, error) {
	files, err := parseSums(sums)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	seen := map[string]bool{}
	for _, f := range files {
		digest := f.digest
		covered := false
		for _, b := range bundlesByDigest[digest] {
			st, err := bundleStatement(b)
			if err != nil {
				return nil, err
			}
			if st.PredicateType != slsaProvenance || !st.covers(digest) {
				continue
			}
			covered = true
			var line bytes.Buffer
			if err := json.Compact(&line, b); err != nil {
				return nil, err
			}
			if seen[line.String()] {
				continue
			}
			seen[line.String()] = true
			out.Write(line.Bytes())
			out.WriteByte('\n')
		}
		if !covered {
			return nil, fmt.Errorf("%s (sha256:%s) has no SLSA provenance", f.name, digest)
		}
	}
	return out.Bytes(), nil
}

// summedFile is one line of SHA256SUMS.
type summedFile struct{ digest, name string }

// parseSums reads sha256sum's output, refusing a line it can't read.
func parseSums(sums []byte) ([]summedFile, error) {
	var files []summedFile
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		digest, name, ok := strings.Cut(sc.Text(), "  ")
		if !ok || len(digest) != 64 || name == "" {
			return nil, fmt.Errorf("SHA256SUMS: unreadable line %q", sc.Text())
		}
		files = append(files, summedFile{digest: digest, name: name})
	}
	return files, sc.Err()
}

// statement is the part of an in-toto statement provenanceBundles reads.
type statement struct {
	PredicateType string `json:"predicateType"`
	Subject       []struct {
		Digest map[string]string `json:"digest"`
	} `json:"subject"`
}

// covers reports whether the statement names a subject with this sha256.
func (st statement) covers(digest string) bool {
	for _, s := range st.Subject {
		if s.Digest["sha256"] == digest {
			return true
		}
	}
	return false
}

// bundleStatement decodes the in-toto statement a Sigstore bundle's DSSE
// envelope signs.
func bundleStatement(b json.RawMessage) (statement, error) {
	var env struct {
		DSSE struct {
			Payload string `json:"payload"`
		} `json:"dsseEnvelope"`
	}
	var st statement
	if err := json.Unmarshal(b, &env); err != nil {
		return st, fmt.Errorf("bundle: %w", err)
	}
	payload, err := base64.StdEncoding.DecodeString(env.DSSE.Payload)
	if err != nil {
		return st, fmt.Errorf("bundle payload: %w", err)
	}
	if err := json.Unmarshal(payload, &st); err != nil {
		return st, fmt.Errorf("bundle statement: %w", err)
	}
	return st, nil
}
