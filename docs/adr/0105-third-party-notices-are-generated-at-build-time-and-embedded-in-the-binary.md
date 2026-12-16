# Third-party notices are generated at build time and embedded in the binary

groundfog's binaries and images carried no copyright or licence text for the third-party code in them (#1454). ADR 0090 checks that each licence is allowed, but nearly all of those licences also require their text to accompany copies. We decided that the Third-party notices (CONTEXT.md) are generated when a release is built, never committed, and embedded in the `groundfog` binary, where `groundfog licences` prints them after groundfog's own licence. Homebrew, Scoop, setup-groundfog, the main image and a direct download each deliver the binary and nothing else, so embedding reaches all of them at once.

- **The notices cover what is shipped, read from what the builds include**: the Go modules linked on any release platform, the Go standard library, the npm packages the console's bundler reports, Tailwind's CSS, the third-party manifests among GKE's embedded add-ons, and third-party code copied into groundfog's own sources, such as the console's shadcn/ui components. This is narrower than ADR 0090's licence check, which reads all of go.mod, and also wider: Tailwind is a devDependency, which that check leaves out, yet its CSS ships.
- **One text serves every platform.** Windows links two modules the others don't, which isn't worth six different files.
- **A shipped package with no licence text fails the build**, unless a copy is committed with its source recorded. Such a copy is not a Scan exception and has no expiry, because it states a fact rather than deferring a fix. It fails when no shipped package uses it, or when the package's declared licence changes. Where upstream publishes no text at all, the copy is the standard text of the declared licence, and the notices say so.
- **Embedded manifests are listed by hand**, since no tool can tell where one came from. A test fails on an add-on file that is marked neither third-party nor groundfog's own. Copied code is listed by hand too, with its paths, and generation fails when one is gone; nothing can fail on copied code that nobody listed. API tables generated from googleapis (`internal/apidef`) hold extracted routes and field rules, not copied code, so they are not listed.
- **A licence written out in a shipped source file's header counts**, when the package's licence files don't already say it. Parts of the Go standard library have their licence nowhere else, such as the Lucent and Vita Nuova notice of `runtime/memmove_amd64.s`. A header that only refers to a licence, like Apache-2.0's, is skipped.
- **Only `just release` generates them.** Plain `go build` and `just build` work without them, as they do without the console's bundle (ADR 0060). In such a build `groundfog licences` prints groundfog's own licence, says the notices are missing and exits 1. `just release` fails rather than build without them.
- **CI generates them on every PR that changes code**, not only on dependency changes: a PR can start to import a package that is already installed, and its missing text would otherwise surface on release day.
- **The groundfog-echo image gets a file**, `/THIRD-PARTY-NOTICES.txt`, since that binary is a small server with no commands.

## Considered options

- **Commit the generated file**, as setup-groundfog does. A licence change would show in the PR's diff, and plain `go build` would embed it. But setup-groundfog commits its built `dist/` anyway, while here every dependency PR Renovate opens could fail until someone regenerated the file by hand.
- **A separate release asset.** The package managers, setup-groundfog and the images would not deliver it.
- **List the console's production dependencies** instead of asking the bundler. It misses Tailwind, and names packages whose code was dropped from the bundle.
- **Generate in every `just build`.** It slows the everyday build for text a developer rarely reads.

## Consequences

- Releases up to v0.20.0 stay without notices: their binaries are signed and can't change.
- Building a release needs the sources of every linked module and bundled package, which it already has.
- MPL-2.0 code, today `github.com/hashicorp/yamux`, also requires saying where its source is, so every entry names its package, version and source URL.
