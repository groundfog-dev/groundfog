---
title: Install groundfog
description: Install groundfog as a release binary, run it as a container image, or set it up in GitHub Actions.
sidebar:
  order: 1
---

groundfog is one static binary for Linux, macOS and Windows, on amd64 and arm64. Install it as a
release binary, with Homebrew on macOS and Linux, with Scoop on Windows, as a container image, or in
GitHub Actions.

## Release binary

Download `groundfog-<os>-<arch>` (`groundfog-<os>-<arch>.exe` on Windows) and `SHA256SUMS` from the
[latest release](https://github.com/groundfog-dev/groundfog/releases/latest), check the binary
against the sums, and put it on `PATH` as `groundfog`:

```sh
sha256sum -c --ignore-missing SHA256SUMS
install -m 755 groundfog-linux-amd64 ~/.local/bin/groundfog
groundfog version
```

No installer or administrator rights are needed. Each release is signed, with an SBOM and SLSA
provenance for every binary: [Verify a release](/get-started/verify-a-release/) checks them. On
Windows, see [Windows](/guides/running/windows/).

Cloud SQL, GKE, Cloud NAT, Cloud Build and the Managed emulators run containers, so they need a
container runtime such as Docker or Podman ([Container runtime](/guides/running/container-runtime/)).
Every other Service runs without one. `groundfog doctor` checks the host.

## Homebrew (macOS and Linux)

The [groundfog Homebrew tap](https://github.com/groundfog-dev/homebrew-tap) installs the same
release binary, checked against `SHA256SUMS`, and each release updates it, so `brew upgrade
groundfog` follows new releases:

```sh
brew install groundfog-dev/tap/groundfog
groundfog version
```

## Scoop (Windows)

On Windows, the [groundfog Scoop bucket](https://github.com/groundfog-dev/scoop-bucket) installs the
same release binary, checked against `SHA256SUMS`, and `scoop update groundfog` follows new
releases:

```powershell
scoop bucket add groundfog https://github.com/groundfog-dev/scoop-bucket
scoop install groundfog/groundfog
groundfog version
```

## Container image

Each release is also a multi-arch (amd64, arm64) distroless image, running as a non-root user, at
`docker.io/groundfog/groundfog` and `ghcr.io/groundfog-dev/groundfog`:

```sh
docker run -d --name groundfog -p 4562:4562 -p 4443:4443 -p 8085:8085 \
  -v groundfog:/data groundfog/groundfog:0
docker exec groundfog /groundfog status
```

[Container image](/guides/running/container-image/) covers the admin token, trusting its CA,
Cloud SQL and GKE through the Docker socket, and VM runtimes.

## GitHub Actions

```yaml
- uses: groundfog-dev/setup-groundfog@v0
  with:
    services: gcs,pubsub,sql
    seed: test/emu-seed.yaml
```

[GitHub Actions](/guides/jobs/github-actions/) has the rest.

## From source

With [just](https://github.com/casey/just#installation) 1.56.0 or later and Go, `just build` writes
`bin/groundfog`, with the Web console when pnpm is on `PATH`. The
[contributing guide](/project/contributing/) has the details.

## Licences

groundfog is licensed under
[Apache-2.0](https://github.com/groundfog-dev/groundfog/blob/main/LICENSE). `groundfog licences`
prints that licence and the Third-party notices: the copyright and licence texts of the third-party
code in the binary, with each package's version and the URL of its source. It needs no running
Instance. In the container image:

```sh
docker run --rm groundfog/groundfog:0 licences
```

The `groundfog/groundfog-echo` image holds its own in `/THIRD-PARTY-NOTICES.txt`:

```sh
docker cp "$(docker create groundfog/groundfog-echo:0)":/THIRD-PARTY-NOTICES.txt .
```

Releases before v0.21.0 have neither. A binary you build yourself has the notices only after `just
notices` or `just release`.

Next: [first run](/get-started/first-run/).
