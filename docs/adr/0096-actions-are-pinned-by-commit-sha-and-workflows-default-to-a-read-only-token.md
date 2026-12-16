# Actions are pinned by commit SHA, and workflows default to a read-only token

Supersedes ADR 0082's rule that Actions stay on major tags, which it attributed to ADR 0061.

Until #1309 every remote Action in `.github/` was referenced by a tag: a major tag (`actions/checkout@v7`) for most, and an exact release for cosign-installer, which publishes no major tag. A tag can be moved to other code after review, so the code that ran in CI, and in the release job that signs and attests gcpemu's binaries and images, was whatever its owner last pointed the tag at. `ci.yml` also had no top-level `permissions`, so each of its jobs without its own block ran with the repository's default token, which may be read-write. Both points cost OpenSSF Scorecard points (Pinned-Dependencies, Token-Permissions), which the open-source launch puts on the README (#1303). We decided:

- **Every remote Action is pinned by full commit SHA**, followed by a `# vX.Y.Z` comment naming the release that SHA is: `actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1`. This holds in workflows and in the composite actions under `.github/actions/`. Local actions (`./…`) are not pinned.
- **Renovate keeps the pins current.** `helpers:pinGitHubActionDigests` makes it pin new references and update the SHA and its comment together. Patch, minor, digest and pin updates go into the existing weekly "GitHub Actions" group PR, and a major still waits for approval on the Dependency Dashboard (ADR 0082).
- **Every workflow sets top-level `permissions`** to read-only scopes (`contents: read`) or to none (`{}`). A job that needs to write, such as the release job or the jobs that prune the Go cache, grants it in its own `permissions` block. `release.yml` and `scan.yml` keep `{}`, which is stricter than `contents: read`, because each of their jobs already declares what it needs.
- **Python packages CI installs are pinned with hashes** (added 2026-12-16). Two `ci.yml` jobs installed `cryptography` for gcloud by name alone, so they ran whatever PyPI served that day. They now install `.github/requirements.txt`, which holds exact versions and hashes, transitive packages included, with `--require-hashes` and wheels only. Renovate's `pip_requirements` manager updates it, with patch and minor updates in one PR.
- **Tests hold these rules.** `internal/devtool/workflows_test.go` fails when a workflow or an action (composite, or the setup-gcpemu Action) uses a remote Action not pinned this way or runs `pip install` without `--require-hashes`, or when a workflow lacks top-level permissions or grants a write scope there.

## Considered options

- **Major tags, as before.** Fewer diffs, and updates arrive without a PR. It is exactly the trust Scorecard counts against, and a moved tag on an Action that receives `id-token: write` could sign anything as gcpemu's release.
- **Exact version tags (`@v7.0.1`).** Readable, but a tag of any kind can be moved; only a SHA names fixed code.
- **SHA without a version comment.** Renovate can still update it, but a reader can't tell which release is pinned, and a review of a bump can't see how far it moves.

## Consequences

- An Actions bump changes a 40-character SHA as well as its comment. The comment is what a reviewer reads; Renovate writes both.
- A new step written with `@v7` fails `go test ./internal/devtool`; pin it by looking up the release's commit (`git ls-remote --tags https://github.com/<owner>/<repo>`, taking the peeled `^{}` line of an annotated tag).
- The setup-gcpemu Action that gcpemu publishes still moves its own major tag on release (`release.yml`), so its users can follow `@v0`. This decision is about the Actions gcpemu consumes, not about how users reference the one it ships.
