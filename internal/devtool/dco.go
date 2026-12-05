package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
)

// prCommit is one commit of GitHub's "list commits on a pull request"
// response, trimmed to what dco reads.
type prCommit struct {
	SHA string `json:"sha"`
	// Author is the GitHub account the author's email belongs to, or nil
	// when it belongs to none. Unlike the commit's author name, a
	// contributor can't set it to a bot's login.
	Author *struct {
		Login string `json:"login"`
	} `json:"author"`
	Parents []struct {
		SHA string `json:"sha"`
	} `json:"parents"`
	Commit struct {
		Author struct {
			Name  string `json:"name"`
			Email string `json:"email"`
		} `json:"author"`
		Message string `json:"message"`
	} `json:"commit"`
}

// dcoExemptBots are the bots, by GitHub login, whose commits need no
// sign-off (#1299, ADR 0099).
var dcoExemptBots = []string{"renovate[bot]"}

// signOffLine is a sign-off line, as git commit -s writes it.
var signOffLine = regexp.MustCompile(`(?m)^Signed-off-by: .+ <([^<>\s]+)>\s*$`)

// dcoViolations returns a line for each commit that needs a sign-off from
// its author and lacks one. A merge commit needs none: GitHub's "Update
// branch" button makes one without a sign-off.
func dcoViolations(commits []prCommit) []string {
	var bad []string
	for _, c := range commits {
		if len(c.Parents) > 1 || c.Author != nil && slices.Contains(dcoExemptBots, c.Author.Login) {
			continue
		}
		author := c.Commit.Author
		if signedOffByEmail(c.Commit.Message, author.Email) {
			continue
		}
		subject, _, _ := strings.Cut(c.Commit.Message, "\n")
		bad = append(bad, fmt.Sprintf("%.7s %s: no Signed-off-by: %s <%s>", c.SHA, subject, author.Name, author.Email))
	}
	return bad
}

// signedOffByEmail reports whether message has a sign-off with email.
func signedOffByEmail(message, email string) bool {
	for _, m := range signOffLine.FindAllStringSubmatch(message, -1) {
		if strings.EqualFold(m[1], email) {
			return true
		}
	}
	return false
}

// runDCO checks the commits of a pull request for the Developer
// Certificate of Origin sign-off (#1312, ADR 0099). Its argument is a file
// of what `gh api --paginate repos/OWNER/REPO/pulls/N/commits` printed.
func runDCO(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: dco <pull request commits JSON>")
	}
	f, err := os.Open(args[0])
	if err != nil {
		return err
	}
	defer f.Close()
	return checkDCO(f, os.Stdout)
}

// checkDCO reads the commits from r, one JSON array per page as gh api
// --paginate prints them, and writes to w a GitHub Actions error for each
// commit without its author's sign-off, then how to add one.
func checkDCO(r io.Reader, w io.Writer) error {
	var commits []prCommit
	for dec := json.NewDecoder(r); ; {
		var page []prCommit
		if err := dec.Decode(&page); err == io.EOF {
			break
		} else if err != nil {
			return fmt.Errorf("reading pull request commits: %w", err)
		}
		commits = append(commits, page...)
	}
	if len(commits) >= maxPRCommits {
		fmt.Fprintf(w, "::error::%d commits, the most the API lists: any past them are not checked. Squash some, or split the pull request.\n", len(commits))
		return errReported
	}
	bad := dcoViolations(commits)
	if len(bad) == 0 {
		fmt.Fprintf(w, "DCO: %d commit(s), each signed off or exempt\n", len(commits))
		return nil
	}
	for _, b := range bad {
		fmt.Fprintf(w, "::error::%s\n", b)
	}
	fmt.Fprint(w, dcoHelp)
	return errReported
}

// maxPRCommits is the most commits GitHub lists for a pull request.
const maxPRCommits = 250

const dcoHelp = `
Every commit needs a Signed-off-by line from its author: it says you wrote
the change, or have the right to submit it, under the project's licence
(the Developer Certificate of Origin, https://developercertificate.org).
git adds the line, from your user.name and user.email, when you commit with

    git commit -s

To sign off the commits already on your branch, then update the pull request:

    git rebase --signoff origin/main
    git push --force-with-lease

That signs them off as you, so a commit someone else wrote needs their own
sign-off instead.
`
