package main

import (
	"os"
	"strings"
	"testing"
)

// TestHomebrewFormula renders v0.20.0's formula from that release's
// SHA256SUMS and checks each platform gets its own binary and digest, and
// that the test block pins the version.
func TestHomebrewFormula(t *testing.T) {
	sums, err := os.ReadFile("testdata/v0.20.0.SHA256SUMS")
	if err != nil {
		t.Fatal(err)
	}
	f, err := homebrewFormula("v0.20.0", sums)
	if err != nil {
		t.Fatal(err)
	}
	files, err := parseSums(sums)
	if err != nil {
		t.Fatal(err)
	}
	digest := map[string]string{}
	for _, s := range files {
		digest[s.name] = s.digest
	}
	for _, b := range homebrewBinaries {
		want := "url \"https://github.com/groundfog-dev/groundfog/releases/download/v0.20.0/" + b + "\"\n      sha256 \"" + digest[b] + "\""
		if !strings.Contains(f, want) {
			t.Errorf("formula lacks\n%s", want)
		}
	}
	for _, want := range []string{`version "0.20.0"`, `class Groundfog < Formula`, `"groundfog v#{version}"`} {
		if !strings.Contains(f, want) {
			t.Errorf("formula lacks %s", want)
		}
	}
	if strings.Contains(f, "windows") {
		t.Error("formula names a Windows binary")
	}
}

// A pre-release must not become what brew install gives, and a release
// missing a platform's binary must not push a formula that breaks there.
func TestHomebrewFormulaRefuses(t *testing.T) {
	full := ""
	for _, b := range homebrewBinaries {
		full += digestA + "  " + b + "\n"
	}
	for name, c := range map[string]struct{ tag, sums string }{
		"pre-release":    {"v0.21.0-rc.1", full},
		"not a tag":      {"0.21.0", full},
		"missing binary": {"v0.21.0", strings.Replace(full, digestA+"  groundfog-linux-arm64\n", "", 1)},
		"bad sums":       {"v0.21.0", full + "junk\n"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := homebrewFormula(c.tag, []byte(c.sums)); err == nil {
				t.Errorf("homebrewFormula(%q) succeeded", c.tag)
			}
		})
	}
}
