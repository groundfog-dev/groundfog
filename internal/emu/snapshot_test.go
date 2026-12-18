package emu

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestLinkAndCopyTree(t *testing.T) {
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "a", "b"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "a", "b", "f"), []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, tree := range map[string]func(string, string) error{"LinkTree": LinkTree, "CopyTree": CopyTree} {
		dst := filepath.Join(t.TempDir(), "out")
		if err := tree(src, dst); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if b, err := os.ReadFile(filepath.Join(dst, "a", "b", "f")); err != nil || string(b) != "data" {
			t.Errorf("%s: copied %q, %v", name, b, err)
		}
		if err := tree(filepath.Join(src, "missing"), dst); err != nil {
			t.Errorf("%s of a missing tree: %v", name, err)
		}
	}
	// A copy is independent of its source; CopyTree is for mutable files.
	dst := t.TempDir()
	if err := CopyTree(src, dst); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "a", "b", "f"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "a", "b", "f")); string(b) != "data" {
		t.Errorf("CopyTree copy changed with its source: %q", b)
	}
}

// A file removed after it was listed must be an error, not a silent gap:
// the Instance retries the save on it (#1478).
func TestTreeFileRemovedMidWalk(t *testing.T) {
	for name, tree := range map[string]func(string, string) error{"LinkTree": LinkTree, "CopyTree": CopyTree} {
		t.Run(name, func(t *testing.T) {
			src := t.TempDir()
			if err := os.WriteFile(filepath.Join(src, "f"), []byte("data"), 0o600); err != nil {
				t.Fatal(err)
			}
			testBeforeFile = func(p string) {
				if err := os.Remove(p); err != nil {
					t.Error(err)
				}
			}
			defer func() { testBeforeFile = nil }()
			if err := tree(src, filepath.Join(t.TempDir(), "out")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s of a file removed mid-walk: %v; want fs.ErrNotExist", name, err)
			}
		})
	}
}
