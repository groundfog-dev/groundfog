---
title: How groundfog is built
description: Who decides what groundfog does, what Claude Code writes, and the checks every change and every release must pass, with links to each.
sidebar:
  order: 1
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
of groundfog's code, tests, documentation and ADR text, this page included. Its commits carry a
`Co-Authored-By: Claude` trailer, so `git log` shows which they are.

The maintainer does not read every line of every pull request. The evidence that a change works
is the checks below, not a line-by-line human review.

## What checks every change

- **Review agents.** Before a pull request opens, Claude Code runs review agents that compare
  the change with the issue it closes and with the repository's coding standards. These are AI
  too.
- **CI.** A pull request merges only when the
  [`ci-ok` check](https://github.com/groundfog-dev/groundfog/blob/main/.github/workflows/ci.yml)
  passes. For a code change that means the Go tests on Linux (amd64 and arm64), macOS and
  Windows, and the [acceptance suites](/project/acceptance-suites/), which drive groundfog with
  real clients: the Reference stack (OpenTofu, GKE, Istio and Cloud SQL end to end), Google's
  client libraries and gcloud, the OpenTofu acceptance, the Conformance suite and Kubernetes
  conformance. The same check runs vulnerability and licence checks on dependency changes, checks
  the ADRs' format, and checks every commit for a
  [DCO sign-off](https://github.com/groundfog-dev/groundfog/blob/main/docs/adr/0099-a-ci-job-checks-every-pull-request-commit-for-its-authors-dco-sign-off.md).
- **Code scanning.** [CodeQL](https://github.com/groundfog-dev/groundfog/blob/main/.github/workflows/codeql.yml)
  runs on every pull request; fuzzing and image scans run weekly.

## What checks every release

- **Host checks, by hand.** Before tagging, the maintainer runs the
  [pre-release host checks](https://github.com/groundfog-dev/groundfog/blob/main/docs/release.md#pre-release-host-checks)
  on macOS (Apple silicon) and Windows, across the container runtimes each supports, and puts
  the report in the release pull request.
- **Signed artefacts.** The release workflow signs the checksums and images with keyless cosign
  and records SLSA provenance and an SBOM for each binary.
  [Verify a release](/get-started/verify-a-release/) shows how to check them.

## Limits

- With one maintainer, a pull request needs no approval, and a repository admin can override a
  failing check from a pull request ([Governance](/project/governance/)).
- A passing suite shows what it tests, no more. The [coverage matrix](/reference/coverage/) says
  how faithfully each Service is emulated.

## Contributing with AI tools

Pull requests written with AI tools are welcome, on the same terms as any other: see
[AI-assisted contributions](/project/contributing/#ai-assisted-contributions).
