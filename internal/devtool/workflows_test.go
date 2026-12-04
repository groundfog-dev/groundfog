package main

import (
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// repoGlob returns the repository files matching patterns, as paths from
// the repository root that readRepoFile takes.
func repoGlob(t *testing.T, patterns ...string) []string {
	t.Helper()
	var files []string
	for _, pattern := range patterns {
		m, err := filepath.Glob(filepath.Join("../..", pattern))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range m {
			rel, err := filepath.Rel("../..", f)
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, filepath.ToSlash(rel))
		}
	}
	if len(files) == 0 {
		t.Fatalf("no files match %v", patterns)
	}
	return files
}

// workflowFiles are the workflows, whose token permissions ADR 0096 governs.
func workflowFiles(t *testing.T) []string {
	return repoGlob(t, ".github/workflows/*.yml", ".github/workflows/*.yaml")
}

// stepFiles are the workflows and the actions, composite or published,
// whose steps may use remote Actions (ADR 0096).
func stepFiles(t *testing.T) []string {
	return append(workflowFiles(t), repoGlob(t, ".github/actions/*/action.yml", "*/action.yml")...)
}

var (
	// usesLine is a step's uses: line, its reference and what follows it.
	usesLine = regexp.MustCompile(`^\s*(?:- )?uses:\s*(\S+)(.*)$`)
	// shaPinned is a remote Action at a full commit SHA, followed by the
	// release that SHA is, which Renovate reads and keeps up to date.
	shaPinned = regexp.MustCompile(`^[\w.-]+/[\w./-]+@[0-9a-f]{40}$`)
	// versionComment is the "# vX.Y.Z" after a pinned reference.
	versionComment = regexp.MustCompile(`^\s+# v\d+\.\d+\.\d+$`)
)

// TestWorkflowTokenReadOnly: every workflow sets its GITHUB_TOKEN's
// permissions at the top to none ({}) or to read-only scopes, so a job gets
// write access only where its own permissions block grants it (ADR 0096).
// Without the top-level block a job falls back to the repository default,
// which may be read-write.
func TestWorkflowTokenReadOnly(t *testing.T) {
	for _, file := range workflowFiles(t) {
		var doc struct {
			Permissions any `yaml:"permissions"`
		}
		if err := yaml.Unmarshal([]byte(readRepoFile(t, file)), &doc); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		switch p := doc.Permissions.(type) {
		case nil:
			t.Errorf("%s: no top-level permissions; add `permissions: contents: read` or `permissions: {}`", file)
		case map[string]any:
			for _, scope := range slices.Sorted(maps.Keys(p)) {
				level := p[scope]
				if level != "read" && level != "none" {
					t.Errorf("%s: top-level permissions grant %s: %v; widen it in the job that needs it", file, scope, level)
				}
			}
		default:
			t.Errorf("%s: top-level permissions are %v; use a map of read-only scopes or {}", file, p)
		}
	}
}

// TestActionsPinnedBySHA: every remote Action is pinned by full commit SHA
// with a "# vX.Y.Z" comment (ADR 0096), since a tag can be moved to other
// code after review and a SHA can't.
func TestActionsPinnedBySHA(t *testing.T) {
	for _, file := range stepFiles(t) {
		for i, line := range strings.Split(readRepoFile(t, file), "\n") {
			m := usesLine.FindStringSubmatch(line)
			if m == nil || strings.HasPrefix(m[1], "./") {
				continue
			}
			if !shaPinned.MatchString(m[1]) || !versionComment.MatchString(m[2]) {
				t.Errorf("%s:%d: %s is not pinned as owner/repo@<40-hex SHA> # vX.Y.Z", file, i+1, strings.TrimSpace(line))
			}
		}
	}
}
