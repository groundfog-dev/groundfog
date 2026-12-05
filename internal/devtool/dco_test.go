package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// parseCommits decodes a "list commits on a pull request" response.
func parseCommits(t *testing.T, src string) []prCommit {
	t.Helper()
	var commits []prCommit
	if err := json.Unmarshal([]byte(src), &commits); err != nil {
		t.Fatal(err)
	}
	return commits
}

// TestDCOViolations: a commit with its author's sign-off passes, and one
// without fails, naming the sign-off it lacks.
func TestDCOViolations(t *testing.T) {
	commits := parseCommits(t, `[
	  {"sha": "1111111aaaa", "author": {"login": "alice"}, "parents": [{"sha": "p"}],
	   "commit": {"author": {"name": "Alice", "email": "alice@example.com"},
	              "message": "fix: a thing\n\nSigned-off-by: Alice <alice@example.com>"}},
	  {"sha": "2222222bbbb", "author": {"login": "alice"}, "parents": [{"sha": "p"}],
	   "commit": {"author": {"name": "Alice", "email": "alice@example.com"},
	              "message": "fix: another thing"}}
	]`)
	got := dcoViolations(commits)
	want := []string{"2222222 fix: another thing: no Signed-off-by: Alice <alice@example.com>"}
	if !slices.Equal(got, want) {
		t.Errorf("dcoViolations() = %q, want %q", got, want)
	}
}

// TestDCOExemptions: a Renovate commit and a merge commit (GitHub's "Update
// branch" button makes one, unsigned) need no sign-off; a sign-off by
// someone other than the author doesn't count, nor does a GitHub login that
// only looks like a bot's, since the author's name is free text.
func TestDCOExemptions(t *testing.T) {
	commits := parseCommits(t, `[
	  {"sha": "1111111aaaa", "author": {"login": "renovate[bot]"}, "parents": [{"sha": "p"}],
	   "commit": {"author": {"name": "renovate[bot]", "email": "29139614+renovate[bot]@users.noreply.github.com"},
	              "message": "chore(deps): update a thing"}},
	  {"sha": "2222222bbbb", "author": {"login": "alice"}, "parents": [{"sha": "p"}, {"sha": "q"}],
	   "commit": {"author": {"name": "Alice", "email": "alice@example.com"},
	              "message": "Merge branch 'main' into feature"}},
	  {"sha": "3333333cccc", "author": {"login": "alice"}, "parents": [{"sha": "p"}],
	   "commit": {"author": {"name": "Alice", "email": "alice@example.com"},
	              "message": "fix: signed by Bob\n\nSigned-off-by: Bob <bob@example.com>"}},
	  {"sha": "4444444dddd", "author": {"login": "mallory"}, "parents": [{"sha": "p"}],
	   "commit": {"author": {"name": "renovate[bot]", "email": "mallory@example.com"},
	              "message": "chore: posing as renovate"}},
	  {"sha": "5555555eeee", "author": null, "parents": [{"sha": "p"}],
	   "commit": {"author": {"name": "Carol", "email": "CAROL@example.com"},
	              "message": "docs: no GitHub account\n\nSigned-off-by: Carol <carol@example.com>\nCo-Authored-By: Dan <dan@example.com>"}}
	]`)
	got := dcoViolations(commits)
	want := []string{
		"3333333 fix: signed by Bob: no Signed-off-by: Alice <alice@example.com>",
		"4444444 chore: posing as renovate: no Signed-off-by: renovate[bot] <mallory@example.com>",
	}
	if !slices.Equal(got, want) {
		t.Errorf("dcoViolations() = %q, want %q", got, want)
	}
}

// TestCheckDCO: the command passes a pull request whose commits are all
// signed off, and fails one that isn't with each commit and how to fix it.
func TestCheckDCO(t *testing.T) {
	signed := `[{"sha": "1111111aaaa", "author": {"login": "alice"}, "parents": [{"sha": "p"}],
	  "commit": {"author": {"name": "Alice", "email": "alice@example.com"},
	             "message": "fix: a thing\n\nSigned-off-by: Alice <alice@example.com>"}}]`
	var out strings.Builder
	if err := checkDCO(strings.NewReader(signed+"\n"+signed), &out); err != nil {
		t.Errorf("signed: checkDCO() = %v, want nil; output:\n%s", err, &out)
	}
	if want := "2 commit(s)"; !strings.Contains(out.String(), want) {
		t.Errorf("signed: two pages, as gh api --paginate prints them: output lacks %q:\n%s", want, &out)
	}

	unsigned := `[{"sha": "2222222bbbb", "author": {"login": "alice"}, "parents": [{"sha": "p"}],
	  "commit": {"author": {"name": "Alice", "email": "alice@example.com"}, "message": "fix: a thing"}}]`
	out.Reset()
	if err := checkDCO(strings.NewReader(unsigned), &out); err != errReported {
		t.Errorf("unsigned: checkDCO() = %v, want errReported", err)
	}
	for _, want := range []string{
		"::error::2222222 fix: a thing: no Signed-off-by: Alice <alice@example.com>",
		"git commit -s",
		"git rebase --signoff",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("unsigned: output lacks %q:\n%s", want, &out)
		}
	}

	if err := checkDCO(strings.NewReader("not json"), &out); err == nil || err == errReported {
		t.Errorf("bad JSON: checkDCO() = %v, want a parse error", err)
	}

	// The API lists at most 250 commits, so a pull request with that many
	// may have more, which nobody checked.
	page := make([]string, 250)
	for i := range page {
		page[i] = signed[1 : len(signed)-1]
	}
	out.Reset()
	if err := checkDCO(strings.NewReader("["+strings.Join(page, ",")+"]"), &out); err != errReported {
		t.Errorf("250 commits: checkDCO() = %v, want errReported", err)
	}
	if want := "::error::250 commits"; !strings.Contains(out.String(), want) {
		t.Errorf("250 commits: output lacks %q:\n%s", want, &out)
	}
}
