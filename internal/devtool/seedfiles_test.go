package main

import (
	"regexp"
	"strings"
	"testing"
)

// directFileAccess matches a seed file's path reaching the file system
// other than through internal/emu's seed file helpers.
var directFileAccess = regexp.MustCompile(`\bos\.(ReadFile|Open|OpenFile|Stat|Lstat|WriteFile|Rename|MkdirAll|Create)\(|\bfilepath\.(WalkDir|Walk|Join)\(\s*baseDir\b|\bfilepath\.Join\(base,`)

// TestSeedFilesStayInTheirDirectory fails when a Service's seed code opens
// a path a seed file named other than through emu.ReadSeedFile,
// WriteSeedFile or OpenSeedDir, which keep it inside the seed file's
// directory (ADR 0102).
func TestSeedFilesStayInTheirDirectory(t *testing.T) {
	files := repoGlob(t, "services/*/seed.go", "services/*/seed_*.go")
	if len(files) < 10 {
		t.Fatalf("found %d seed files, want the Services' seed code", len(files))
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		for i, line := range strings.Split(readRepoFile(t, f), "\n") {
			if directFileAccess.MatchString(line) {
				t.Errorf("%s:%d opens a file directly, not through emu.ReadSeedFile, WriteSeedFile or OpenSeedDir: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
}
