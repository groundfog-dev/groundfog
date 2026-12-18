---
title: How groundfog is built
description: Who decides what groundfog does, what Claude Code writes, and the checks every change and every release must pass, with links to each.
sidebar:
  order: 4
---

groundfog has one maintainer and is written with an AI coding agent. This page says who does
what, and what checks the result, so you can judge it for yourself.

## Who decides

The maintainer, [Barry Simons](/project/maintainers/), decides what groundfog is and does: the
requirements in the [SRS](https://github.com/groundfog-dev/groundfog/blob/main/docs/srs.md), which
issues are worked on and in what order, and each design choice. A design choice is recorded as an
[ADR](https://github.com/groundfog-dev/groundfog/tree/main/docs/adr). Claude Code often lays out
the options and drafts the ADR, and the maintainer chooses and approves it.
[Governance](/project/governance/) has the rules for decisions and for `main`.

## What AI writes

[Claude Code](https://claude.com/claude-code), Anthropic's coding agent, writes nearly all
of groundfog's code, tests, documentation and ADR text, this page included. Most of its commits
carry a `Co-Authored-By: Claude` trailer.

The maintainer does not read every line of every pull request. The evidence that a change works
is the checks below, not a line-by-line human review.

## What checks every change

- **Review agents.** Before a pull request opens, Claude Code runs review agents that compare
  the change with the issue it closes and with the repository's coding standards. These are AI
  too, and they leave no public record.
- **CI.** A pull request merges only when the
  [`ci-ok` check](https://github.com/groundfog-dev/groundfog/blob/main/.github/workflows/ci.yml)
  passes. For a code change that means the Go tests on Linux (amd64 and arm64), macOS and
  Windows, and the [acceptance suites](/project/acceptance-suites/), which drive groundfog with
  real clients: the Reference stack, Autopilot acceptance, client compatibility, the OpenTofu
  acceptance, the Conformance suite and Kubernetes conformance. The same check runs vulnerability and licence checks on dependency changes, checks
  the ADRs' format, and checks every commit for a
  [DCO sign-off](https://github.com/groundfog-dev/groundfog/blob/main/docs/adr/0099-a-ci-job-checks-every-pull-request-commit-for-its-authors-dco-sign-off.md).
- **Scanning and fuzzing.** [CodeQL](https://github.com/groundfog-dev/groundfog/blob/main/.github/workflows/codeql.yml)
  runs on every pull request and
  [fuzzing](https://github.com/groundfog-dev/groundfog/blob/main/.github/workflows/fuzz.yml) on
  every code change, but `ci-ok` does not wait for them. Longer fuzzing and image scans run
  weekly.

## What checks every release

- **Pre-release host checks.** Before tagging, the maintainer runs the
  [Pre-release host checks](https://github.com/groundfog-dev/groundfog/blob/main/docs/release.md#pre-release-host-checks)
  on macOS (Apple silicon) and Windows. They must pass on Docker Desktop and Colima on macOS and
  on Docker Desktop on Windows, and the report goes in the release pull request.
- **Signed releases.** The release workflow signs the checksums and images with keyless cosign
  and records SLSA provenance and an SBOM for each binary.
  [Verify a release](/get-started/verify-a-release/) shows how to check them.

## Limits

- With one maintainer, a pull request needs no approval, and a repository admin can merge a pull
  request whose checks fail ([Governance](/project/governance/)). It [has happened](https://github.com/groundfog-dev/groundfog/issues/1109).
- A passing suite shows what it tests, no more. The [coverage matrix](/reference/coverage/) says
  how faithfully each Service is emulated.

## Contributing with AI tools

Pull requests written with AI tools are welcome, on the same terms as any other: see
[AI-assisted contributions](/project/contributing/#ai-assisted-contributions).
