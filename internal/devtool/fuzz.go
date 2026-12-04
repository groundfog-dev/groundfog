package main

import (
	"bytes"
	"cmp"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

// #1311: the Go fuzz tests on the parsers of untrusted input. `just
// fuzz` runs each one in turn for -fuzztime, which go test can do only
// one target at a time; their seed corpora run with every `go test`.
// A failure leaves its input in the package's testdata/fuzz/<Target>/,
// which, committed, keeps it as a seed.

// fuzzTarget is a fuzz test and the package directory it is in.
type fuzzTarget struct{ pkg, name string }

func (t fuzzTarget) String() string { return t.pkg + " " + t.name }

// fuzzFunc is a fuzz test's declaration.
var fuzzFunc = regexp.MustCompile(`(?m)^func (Fuzz\w*)\(\w+ \*testing\.F\) \{`)

// fuzzTargets returns the fuzz tests in fsys, a repository root, sorted.
// Files with a build constraint are left out: go test would need its tags.
func fuzzTargets(fsys fs.FS) ([]fuzzTarget, error) {
	var out []fuzzTarget
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); p != "." && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "testdata" || name == "vendor") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, "_test.go") {
			return nil
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		if bytes.Contains(b, []byte("\n//go:build ")) || bytes.HasPrefix(b, []byte("//go:build ")) {
			return nil
		}
		for _, m := range fuzzFunc.FindAllSubmatch(b, -1) {
			out = append(out, fuzzTarget{"./" + path.Dir(p), string(m[1])})
		}
		return nil
	})
	slices.SortFunc(out, func(a, b fuzzTarget) int { return cmp.Or(cmp.Compare(a.pkg, b.pkg), cmp.Compare(a.name, b.name)) })
	return out, err
}

// runFuzz fuzzes each target for -fuzztime, all of them whatever fails,
// and fails if any did.
func runFuzz(args []string) error {
	fl := flag.NewFlagSet("fuzz", flag.ContinueOnError)
	fuzztime := fl.Duration("fuzztime", 30*time.Second, "how long to fuzz each target")
	if err := fl.Parse(args); err != nil {
		return err
	}
	targets, err := fuzzTargets(os.DirFS("."))
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		return fmt.Errorf("no fuzz tests found; run it from the repository's root")
	}
	var failed []string
	for _, t := range targets {
		fmt.Printf("== %s, %s\n", t, *fuzztime)
		cmd := exec.Command("go", "test", "-run", "^$", "-fuzz", "^"+t.name+"$", "-fuzztime", fuzztime.String(), t.pkg)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			failed = append(failed, t.String())
		}
	}
	if len(failed) > 0 {
		fmt.Printf("fuzz: %d of %d failed; each failing input is in its package's testdata/fuzz/:\n  %s\n", len(failed), len(targets), strings.Join(failed, "\n  "))
		return errReported
	}
	return nil
}
