# Transitive npm vulnerabilities: lockfile maintenance, and Dismissed alerts that name an issue

Amends ADR 0082 and ADR 0090.

ADR 0090 left the Node lockfiles' CVEs to Dependabot alerts and Renovate's vulnerability PRs. By 1 December 2026 eight alerts were open on `setup-gcpemu/package-lock.json` and `console/pnpm-lock.yaml`, two of them critical, some since 18 November, and Renovate had never opened a vulnerability PR. Every one was transitive: Renovate's vulnerability PRs bump a dependency named in `package.json`, and none of these was. Four were fixed by releases inside their parents' existing ranges, so refreshing the lockfiles was enough (#1270). The other four had fixes only on majors their parents don't declare (minimatch 11 under `@actions/glob` `^10.2.5`, glob 14 under cacache `^13`, nothing for glob 10 under archiver-utils), so no refresh could reach them (#1269).

We decided:

- **Renovate refreshes the lockfiles weekly.** `lockFileMaintenance` runs in the same Monday window as every other update and opens one PR for the lockfiles, which moves each transitive dependency to the newest release its parents' ranges admit. It is the only routine path to a transitive fix.
- **npm waits a day, like pnpm.** `setup-gcpemu/.npmrc` sets `min-release-age=1`, so a refresh of its lockfile picks no release younger than a day, as pnpm 12 already refuses for the console (ADR 0082, #1218). Renovate's own `minimumReleaseAge` can't apply to transitive releases, which it doesn't see one by one.
- **An advisory no refresh can fix becomes a Dismissed alert** (CONTEXT.md). It is dismissed as `tolerable_risk` only when the vulnerable code can't be driven by input from outside gcpemu, and its comment names a gcpemu issue that tracks the upstream fix and gives a review-by date. #1269 is the first such issue.
- **Still no CVE gate on the Node lockfiles** (ADR 0090). A Trivy vulnerability scan failing CI would have gone red on the four alerts nobody could fix, and blocked unrelated PRs until each was dismissed anyway.

## Amendment (2026-12-16)

- **A Scorecard alert about how the project is run can be a Dismissed alert too.** OpenSSF Scorecard (#1337) raises code scanning alerts for practices as well as code. Some can't be met by a project with one maintainer, such as required approvals, since nobody can approve their own pull request. Such an alert is dismissed as an accepted practice, with a comment naming the issue that decided it (#1300, #1303), so the open list keeps meaning "something to do". Dismissing it doesn't change the published score. An alert that time alone clears, such as the project's age, stays open.
- **setup-groundfog's alerts are in its own repository.** Moving the action (#1323) closed its alerts here as fixed without fixing them, and Dependabot alerts were off in `groundfog-dev/setup-groundfog` until 2026-12-16. The rules above apply there unchanged, and #1269 still tracks the advisories no refresh can fix.

## Considered options

- **npm `overrides` to force the fixed majors.** It would close every alert, but each parent would run on a major it doesn't declare: minimatch 11 under `@actions/glob`, glob 14 under cacache. Artifact upload, caching and sigstore verification could break in ways CI only partly exercises. An override stays the answer for one advisory that is reachable, decided on its issue.
- **Renovate's `transitiveRemediation`.** It covers only npm's `package-lock.json`, not pnpm, and only advisories Renovate is told about; lockfile maintenance covers both lockfiles whether or not an advisory exists.
- **A Scan exception per advisory.** Scan exceptions live in a committed file that a scan reads and that fails the scan when it expires (ADR 0090). Nothing in CI reads Dependabot alerts, so there is no scan for such an entry to hold in or expire from.
- **Leaving unfixable alerts open.** Honest, but the open list stops meaning "something to do", and new alerts get lost among the old.

## Consequences

- A lockfile-maintenance PR on setup-gcpemu usually changes the bundle, so CI's stale-`dist/` check fails it until someone pushes what `just action` builds, as for any setup-gcpemu bump (ADR 0082, #1213).
- Lockfile-maintenance PRs count against Renovate's limit of 5 open PRs.
- A Dismissed alert doesn't expire. Its review date lives on the tracking issue, and only a person reading that issue at the date brings it back; if upstream ships a fix sooner, the next lockfile refresh picks it up and the dismissal is moot.
- A dismissal is a judgement about reachability. If gcpemu later passes outside input to the dismissed package (a workflow input as a glob pattern, say), the dismissal must be revisited with that change.

## Correction (2026-12-02)

The context above is wrong about one of the four. cacache 21.0.2, published on 11 November 2026, declares `glob ^14.0.3`, and make-fetch-happen 16 admits it through `cacache ^21.0.0`. The check looked only at the range of the cacache already installed (21.0.1, `^13`), and #1270's refresh kept 21.0.1 because npm doesn't move a dependency its parent is already satisfied with. A lockfile regenerated from scratch installs glob 14.0.7, so alert #8 (GHSA-qxr8-q827-836c) was fixable and was dismissed in error. It has been reopened for the next lockfile maintenance to close, and #1269 now tracks three alerts.

Before dismissing an alert, regenerate the lockfile from scratch: delete it and run `npm install --package-lock-only --ignore-scripts`, so `.npmrc`'s `min-release-age` still applies. If the vulnerable version survives, no refresh can fix it. If it doesn't, the fix is reachable, and the alert is not a Dismissed alert.
