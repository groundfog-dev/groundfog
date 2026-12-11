package emu

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// ErrUploadedSeedFile refuses a file named by an uploaded seed file. An
// upload has no directory of its own, and the Instance's directory it
// used to resolve against holds the Admin token (ADR 0102).
var ErrUploadedSeedFile = errors.New("an uploaded seed file can't name files; start groundfog with --seed FILE, or POST /_emu/v1/seed?path=FILE, so that its paths resolve inside its directory")

// A seed file is Untrusted input: it may come from a repository someone
// else wrote. So every path it names resolves inside baseDir, the seed
// file's own directory, through an os.Root, which refuses absolute paths,
// ".." that leaves it and symlinks that lead out (ADR 0102). An empty
// baseDir is an uploaded seed file's, which may name no files.

// ReadSeedFile reads name, a path a seed file gave, inside baseDir.
func ReadSeedFile(baseDir, name string) ([]byte, error) {
	r, err := openSeedRoot(baseDir, name)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	b, err := r.ReadFile(filepath.FromSlash(name))
	return b, seedPathError(name, err)
}

// WriteSeedFile writes data to name, a path a seed file gave, inside
// baseDir, with mode 0600, creating its directories and replacing a file
// already there.
func WriteSeedFile(baseDir, name string, data []byte) error {
	r, err := openSeedRoot(baseDir, name)
	if err != nil {
		return err
	}
	defer r.Close()
	name = filepath.FromSlash(name)
	if err := r.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return seedPathError(name, err)
	}
	if st, err := r.Lstat(name); err == nil && st.Mode()&os.ModeSymlink != 0 {
		// Rename would replace the link itself, inside baseDir, but a
		// symlink there is how a seed's author points one outside.
		return fmt.Errorf("%s: is a symlink; %w", name, errOutsideSeedDir)
	}
	tmp := name + ".tmp"
	if err := r.WriteFile(tmp, data, 0o600); err != nil {
		return seedPathError(name, err)
	}
	return seedPathError(name, r.Rename(tmp, name))
}

// OpenSeedDir opens name, a directory a seed file gave, inside baseDir;
// the caller closes it.
func OpenSeedDir(baseDir, name string) (*os.Root, error) {
	r, err := openSeedRoot(baseDir, name)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	sub, err := r.OpenRoot(filepath.FromSlash(name))
	return sub, seedPathError(name, err)
}

var errOutsideSeedDir = errors.New("seed files may only name files inside the seed file's directory")

// openSeedRoot opens baseDir after refusing a name that can't lie in it.
func openSeedRoot(baseDir, name string) (*os.Root, error) {
	if baseDir == "" {
		return nil, fmt.Errorf("%s: %w", name, ErrUploadedSeedFile)
	}
	if filepath.IsAbs(name) || path.IsAbs(name) || !filepath.IsLocal(filepath.FromSlash(name)) {
		return nil, fmt.Errorf("%s: %w", name, errOutsideSeedDir)
	}
	r, err := os.OpenRoot(baseDir)
	if err != nil {
		return nil, fmt.Errorf("seed file's directory: %w", err)
	}
	return r, nil
}

// seedPathError names the path in err, and says why when os.Root refused
// it for leaving baseDir. os doesn't export that error, so its text is
// matched.
func seedPathError(name string, err error) error {
	if err == nil {
		return nil
	}
	if strings.Contains(err.Error(), "path escapes from parent") {
		return fmt.Errorf("%s: %w", name, errOutsideSeedDir)
	}
	return fmt.Errorf("%s: %w", name, err)
}
