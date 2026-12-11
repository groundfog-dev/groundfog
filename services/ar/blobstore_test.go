package ar

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBlobStoreRefusesBadDigest: the blob store itself refuses a digest
// that isn't sha256 and 64 hex digits, so no caller can turn one into a path
// outside blobs/ (code scanning alert #56), even one that skips parseDigest.
func TestBlobStoreRefusesBadDigest(t *testing.T) {
	dir := t.TempDir()
	b, err := newBlobStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	// A file a traversal would reach from blobs/sha256/<2 chars>/.
	secret := filepath.Join(dir, "secret")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	good, _, err := b.put(strings.NewReader("blob"), "")
	if err != nil {
		t.Fatal(err)
	}
	if !b.has(good) {
		t.Fatalf("has(%s) = false after put", good)
	}
	for _, d := range []string{
		"sha256:../secret", // blobs/sha256/../../secret = secret
		"sha256:" + strings.Repeat("0", 63) + "/",
		"sha256:" + strings.ToUpper(good[len("sha256:"):]),
		"sha512:" + good[len("sha256:"):],
		"sha256:",
		"",
	} {
		if b.has(d) {
			t.Errorf("has(%q) = true", d)
		}
		if got, err := b.read(d); err == nil {
			t.Errorf("read(%q) = %q, nil; want an error", d, got)
		}
		if f, err := b.open(d); err == nil {
			f.Close()
			t.Errorf("open(%q) succeeded", d)
		}
		b.remove(d)
	}
	if _, err := os.Stat(secret); err != nil {
		t.Errorf("remove of a bad digest touched %s: %v", secret, err)
	}
}
