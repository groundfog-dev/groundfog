# groundfog-echo

The test backend of [groundfog](https://hub.docker.com/r/groundfog/groundfog)'s Conformance suite:
a small HTTP server that answers every request with a JSON report of the request it received. It
answers `/status/<code>` with that status code and any other path with 200. You only need it to
run that suite.

- Source: [github.com/groundfog-dev/groundfog](https://github.com/groundfog-dev/groundfog) (`cmd/groundfog-echo`)
- Licence: [Apache 2.0](https://github.com/groundfog-dev/groundfog/blob/main/LICENSE)
- Third-party licences: `/THIRD-PARTY-NOTICES.txt` in the image (from v0.21.0)

## Usage

It listens on `PORT` (8080 by default, as Cloud Run expects). Its report includes only the request
headers named in `ECHO_HEADERS`:

```sh
docker run -e ECHO_HEADERS=x-test,cookie -p 8080:8080 groundfog/groundfog-echo:0
```

## Tags

Published with each groundfog release, for `linux/amd64` and `linux/arm64`, as `X.Y.Z`, `X.Y`,
`X` and `latest`. A prerelease gets only its exact version tag. The image is distroless and runs
as a non-root user.

## Verifying the image

Each release signs the image by digest with keyless cosign:

```sh
cosign verify \
  --certificate-identity-regexp '^https://github.com/(linuxuser586/gcpemu|groundfog-dev/groundfog)/.github/workflows/release.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  docker.io/groundfog/groundfog-echo:X.Y.Z
```

## Formerly gcpemu-echo

Releases up to and including v0.19.2 were published as `docker.io/linuxuser586/gcpemu-echo`.
Those tags stay pullable and signed, but nothing new is pushed there.
