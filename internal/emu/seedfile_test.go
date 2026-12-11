package emu

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// seedDirs makes a seed file's directory holding data.txt, beside a
// secret.txt that it must not reach, and a symlink inside that leads to it.
func seedDirs(t *testing.T) (dir, secret string) {
	t.Helper()
	top := t.TempDir()
	dir = filepath.Join(top, "seed")
	secret = filepath.Join(top, "secret.txt")
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	for p, b := range map[string]string{filepath.Join(dir, "data.txt"): "data", filepath.Join(dir, "sub", "x.txt"): "x", secret: "secret"} {
		if err := os.WriteFile(p, []byte(b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(secret, filepath.Join(dir, "link.txt")); err != nil {
		t.Fatal(err)
	}
	return dir, secret
}

// A seed file names files only inside its own directory (ADR 0102).
func TestReadSeedFile(t *testing.T) {
	dir, secret := seedDirs(t)
	for _, tc := range []struct{ name, want string }{
		{"data.txt", "data"},
		{"sub/x.txt", "x"},
		{"sub/../data.txt", "data"},
	} {
		if b, err := ReadSeedFile(dir, tc.name); err != nil || string(b) != tc.want {
			t.Errorf("ReadSeedFile(%q) = %q, %v; want %q", tc.name, b, err, tc.want)
		}
	}
	for _, name := range []string{secret, "../secret.txt", "sub/../../secret.txt", "link.txt"} {
		b, err := ReadSeedFile(dir, name)
		if err == nil {
			t.Errorf("ReadSeedFile(%q) = %q, want refused", name, b)
			continue
		}
		if !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), "seed file's directory") {
			t.Errorf("ReadSeedFile(%q): error %q doesn't name the path and the rule", name, err)
		}
	}
}

// An uploaded seed file has no directory, so it names no files: an
// Instance's directory holds its Admin token.
func TestReadSeedFileUploaded(t *testing.T) {
	_, err := ReadSeedFile("", "admin-token")
	if !errors.Is(err, ErrUploadedSeedFile) || !strings.Contains(err.Error(), "admin-token") {
		t.Errorf("ReadSeedFile(\"\", admin-token) = %v, want ErrUploadedSeedFile naming the path", err)
	}
}

// WriteSeedFile writes, and replaces, only inside the seed file's directory.
func TestWriteSeedFile(t *testing.T) {
	dir, secret := seedDirs(t)
	if err := WriteSeedFile(dir, "keys/sa.json", []byte("k1")); err != nil {
		t.Fatal(err)
	}
	if err := WriteSeedFile(dir, "keys/sa.json", []byte("k2")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "keys", "sa.json")); string(b) != "k2" {
		t.Errorf("keys/sa.json = %q, want k2", b)
	}
	// Windows does not enforce file modes (ADR 0008).
	if st, _ := os.Stat(filepath.Join(dir, "keys", "sa.json")); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", st.Mode().Perm())
	}
	for _, name := range []string{secret, "../secret.txt", "link.txt"} {
		if err := WriteSeedFile(dir, name, []byte("pwned")); err == nil {
			t.Errorf("WriteSeedFile(%q) succeeded, want refused", name)
		}
	}
	if b, _ := os.ReadFile(secret); string(b) != "secret" {
		t.Errorf("file outside the seed directory became %q", b)
	}
	if err := WriteSeedFile("", "sa.json", nil); !errors.Is(err, ErrUploadedSeedFile) {
		t.Errorf("WriteSeedFile(\"\") = %v, want ErrUploadedSeedFile", err)
	}
}

// OpenSeedDir walks a directory a seed file names, inside its own.
func TestOpenSeedDir(t *testing.T) {
	dir, _ := seedDirs(t)
	sub, err := OpenSeedDir(dir, "sub")
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	if b, err := sub.ReadFile("x.txt"); err != nil || string(b) != "x" {
		t.Errorf("sub/x.txt = %q, %v", b, err)
	}
	for _, name := range []string{"..", "/", "../seed"} {
		if r, err := OpenSeedDir(dir, name); err == nil {
			r.Close()
			t.Errorf("OpenSeedDir(%q) succeeded, want refused", name)
		}
	}
	if _, err := OpenSeedDir("", "sub"); !errors.Is(err, ErrUploadedSeedFile) {
		t.Errorf("OpenSeedDir(\"\") = %v, want ErrUploadedSeedFile", err)
	}
}
