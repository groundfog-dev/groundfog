# A CI job checks every pull request commit for its author's DCO sign-off

Outside contributors arrive with the open-source launch, and #1299 decided that they certify their right to submit a change with the Developer Certificate of Origin (DCO), not a CLA. The maintainer and the agent commits made on the maintainer's behalf sign off too. We decided (#1312):

- **A `dco` job in `ci.yml` checks it, and ci-ok needs it.** It runs on every pull request, docs-only ones included, so it has no paths filter. It runs on no push: main gets GitHub's squash merge, and its history is never rewritten.
- **A commit passes when its message has a `Signed-off-by: Name <email>` line whose email is its author's**, compared without case, as `git commit -s` writes it. A sign-off by someone other than the author doesn't count: the author is the one who certifies.
- **Two kinds of commit are exempt.**
  - Commits whose GitHub author login is `renovate[bot]`. The login comes from the API, which maps the author's email to an account, not from the author name, which anyone can set.
  - Merge commits. GitHub's "Update branch" button makes one without a sign-off, and Renovate pull requests get one when the maintainer brings them up to date. A merge commit's own changes are its conflict resolutions.
- **It reads the commits from the API, not git.** `gh api --paginate` lists the pull request's commits with the read-only token, and `just dco` checks them in `internal/devtool` (ADR 0061). The job uses no secrets, so it runs on fork pull requests.
- **A failure says how to fix it.** It names each commit and its author, then shows `git commit -s` for new commits and `git rebase --signoff origin/main` with a force push for commits already made. ci-ok's own error points to the `dco` job.
- **Tests hold this.** `TestDCOViolations`, `TestDCOExemptions` and `TestCheckDCO` in `internal/devtool/dco_test.go` cover the rule; `TestDCOJob` in `workflows_test.go` fails when the job stops running on pull requests, gets a paths filter, uses a secret, or ci-ok stops needing it.

## Considered options

- **The DCO GitHub App.** It does the same check, but it is a third-party app with access to the repository, and #1299 wanted none.
- **Any sign-off, whoever's.** Less friction when someone's `user.email` differs from the email they sign off with, but then the line no longer certifies anything about the commit's author.
- **No merge-commit exemption.** Every "Update branch" press would fail the check, Renovate's pull requests included.
- **Reading the commits from git.** It needs no API call, but a bot would then be known by its author name, which a contributor can set to `renovate[bot]`.

## Consequences

- The maintainer's own commits need `git commit -s` from now on, and so do agent commits made for them.
- `git rebase --signoff` signs off as whoever runs it, so it fixes only that person's commits; a co-author's commit needs their own sign-off.
- The pull request commits API lists at most 250 commits. A pull request with 250 fails, since commits past them would go unchecked: it is squashed or split.
- A new bot is exempted by adding its login to `dcoExemptBots` in `internal/devtool/dco.go`.
