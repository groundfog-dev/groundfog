# CodeQL reports to code scanning, and doesn't gate CI until its baseline is clean

Amends ADR 0090.

ADR 0090 kept every scan's findings out of GitHub code scanning: the job summary and the rolling issues already reached the maintainer, and code scanning would have been a second place to triage. Those scans read dependencies and images. Nothing read gcpemu's own Go and TypeScript for flaws such as injection, path traversal or unchecked input, and the open-source launch shows an OpenSSF Scorecard badge whose SAST check counts exactly that (#1303). We decided (#1310):

- **CodeQL analyses Go and JS/TS** in its own workflow, `codeql.yml`: Go built from the go.mod toolchain, and the Web console and the setup-gcpemu Action without a build. Committed bundles and generated code are left out (`.github/codeql/codeql-config.yml`).
- **It runs on pull requests, on pushes to main and weekly.** The push keeps current the baseline a pull request's alerts are compared with; the weekly run applies new queries to code that hasn't changed.
- **Its findings go to code scanning**, unlike the scans of ADR 0090. A CodeQL alert points at a line of gcpemu's code, which is where the Security tab and a pull request's annotations show it; there is no dependency or image for a rolling issue to name.
- **ci-ok doesn't wait on it.** It is a separate workflow that ci-ok can't need, so an alert, or a CodeQL outage, doesn't block a merge. It becomes a required check once its baseline on main has no open alerts, by a ruleset change and an amendment to this ADR.
- **It uses no secrets**, so it runs on fork pull requests as on the maintainer's.
- **A test holds this.** `TestCodeQLAdvisory` in `internal/devtool/workflows_test.go` fails when the workflow stops running on pull requests or weekly, analyses other languages, uses a secret, or when ci-ok comes to need it.

## Considered options

- **GitHub's default setup.** No workflow to keep, but it can't leave out committed bundles, can't use the go.mod toolchain when the runner's Go is older, and isn't pinned or reviewed like the other Actions (ADR 0096).
- **A job in `ci.yml`.** One workflow fewer, but ci-ok's `needs:` and its result checks would have to carve it out, and a docs-only PR would run it for nothing.
- **Required from the start.** Any alert in the existing code would block every PR until it was fixed or dismissed, as ADR 0090 found for gates nobody could clear at once.

## Consequences

- Alerts are triaged in the Security tab: fixed, or dismissed with a comment that names an issue, as ADR 0094 does for Dependabot alerts.
- The workflow runs on every pull request, docs-only ones included (changed 2026-12-16; it first skipped them). Scorecard's SAST check counts the merged pull requests that were analysed, and a required check that skips a PR would leave it waiting. A docs-only PR costs one more CodeQL run. Pushes to main that change only Markdown and `docs/` still skip it, since they can't move the baseline. CodeQL stays advisory until #1346.
