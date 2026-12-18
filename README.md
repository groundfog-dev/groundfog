<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/logo-mark-dark.svg">
    <img src="docs/brand/logo-mark.svg" alt="groundfog logo" width="96">
  </picture>
</p>

<h1 align="center">groundfog</h1>

<p align="center"><b>A local emulator for Google Cloud (GCP): run Cloud Storage, Pub/Sub, Cloud SQL, GKE and more on your machine, and point gcloud, OpenTofu, client SDKs and kubectl at it.</b></p>

<p align="center">
  <a href="https://github.com/groundfog-dev/groundfog/releases/latest"><img src="https://img.shields.io/github/v/release/groundfog-dev/groundfog" alt="Release"></a>
  <a href="https://github.com/groundfog-dev/groundfog/actions/workflows/ci.yml?query=branch%3Amain"><img src="https://github.com/groundfog-dev/groundfog/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="https://scorecard.dev/viewer/?uri=github.com/groundfog-dev/groundfog"><img src="https://api.scorecard.dev/projects/github.com/groundfog-dev/groundfog/badge" alt="OpenSSF Scorecard"></a>
  <a href="https://www.bestpractices.dev/projects/18221"><img src="https://www.bestpractices.dev/projects/18221/badge" alt="OpenSSF Best Practices"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/groundfog-dev/groundfog" alt="License: Apache-2.0"></a>
  <a href="https://groundfog.dev"><img src="https://img.shields.io/badge/docs-groundfog.dev-0f766e" alt="Docs: groundfog.dev"></a>
</p>

<p align="center">
  <img src="docs/demo/session.svg" width="872" alt="Terminal recording: groundfog start brings up a local Instance, tofu apply creates a bucket, a Cloud SQL instance and a GKE cluster, then kubectl get nodes lists the cluster's two Ready nodes and psql queries the PostgreSQL database.">
</p>

The same resources in the Web console:

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/demo/console-dark.png">
    <img src="docs/demo/console-light.png" width="872" alt="Web console: the Cloud Storage page lists the bucket demo-assets, the Cloud SQL page the PostgreSQL 18 instance demo-db as RUNNABLE, and the Google Kubernetes Engine page the two-node cluster demo-apps as RUNNING.">
  </picture>
</p>

<p align="center"><sub>A real session against <a href="docs/demo/main.tf">this module</a>, recorded by <code>just demo</code>. Waits over 2 s are shortened, and marked where they are.</sub></p>

## Why groundfog?

|  | A real GCP project | Google's emulators (`gcloud beta emulators …`) | **groundfog** |
| --- | --- | --- | --- |
| Cost and quotas | Billed, quota-limited | Free | Free |
| Products | All | One per process (Pub/Sub, Firestore, Bigtable, Spanner, Datastore) | [A subset](https://groundfog.dev/reference/coverage/) in one binary, sharing IAM, networking and DNS |
| IAM | Real | None | Service accounts, roles, conditions and deny policies; audited, or enforced |
| OpenTofu / Terraform | Yes | No | Yes: `groundfog tofu-provider` writes the provider block |
| GKE, Cloud SQL, load balancers | Minutes to create | No | Real k3s clusters, PostgreSQL and an HTTP proxy, on your machine |
| Offline, in CI | No | Yes | Yes, with a GitHub Action |

groundfog aims for fidelity rather than the most Products: the
[coverage matrix](https://groundfog.dev/reference/coverage/) says what is real, what is reimplemented
and what is only recorded. Other open-source emulators cover more Products;
[Alternatives and comparisons](https://groundfog.dev/alternatives/#emulators-that-cover-several-products)
says when to choose them.

## Quick start

**Binary** (Linux, macOS, Windows; amd64 and arm64):

```sh
curl -fsSLo groundfog https://github.com/groundfog-dev/groundfog/releases/latest/download/groundfog-linux-amd64
chmod +x groundfog
./groundfog start --detach --services gcs,pubsub
eval "$(./groundfog env)"    # STORAGE_EMULATOR_HOST, PUBSUB_EMULATOR_HOST, GCE_METADATA_HOST, …
go test ./...                # or pytest, npm test, tofu, kubectl: whatever your code uses
./groundfog stop
```

Or with a package manager: `brew install groundfog-dev/tap/groundfog` on macOS and Linux, or
[Scoop](https://groundfog.dev/get-started/install/#scoop-windows) on Windows.

**Container image** (also at `docker.io/groundfog/groundfog`):

```sh
docker run -d --name groundfog -p 4562:4562 -p 4443:4443 -p 8085:8085 \
  -v groundfog:/data ghcr.io/groundfog-dev/groundfog:0
docker exec groundfog /groundfog status
```

**GitHub Actions:**

```yaml
- uses: groundfog-dev/setup-groundfog@v0
  with:
    services: gcs,pubsub,sql
```

Next: [Install](https://groundfog.dev/get-started/install/) (checksums and other platforms) ·
[First run](https://groundfog.dev/get-started/first-run/) ·
[Point clients at an Instance](https://groundfog.dev/get-started/env/)

## What do you want to do?

- [Test code that uses Pub/Sub or Cloud Storage, without a GCP project](https://groundfog.dev/guides/jobs/test-pubsub-and-cloud-storage/)
- [Run `tofu apply` against a local GCP](https://groundfog.dev/guides/jobs/opentofu/)
- [Deploy to a GKE cluster on your laptop](https://groundfog.dev/guides/jobs/gke/)
- [Use a real Cloud SQL (PostgreSQL) database in tests](https://groundfog.dev/guides/jobs/cloud-sql/)
- [Run it in GitHub Actions](https://groundfog.dev/guides/jobs/github-actions/)
- [See every Product it emulates, and how closely](https://groundfog.dev/reference/coverage/)

## Learn more

- [Documentation](https://groundfog.dev): guides, reference, configuration
- [Verify a release](https://groundfog.dev/get-started/verify-a-release/): signatures, SBOMs, SLSA provenance
- [Discussions](https://github.com/groundfog-dev/groundfog/discussions): questions and ideas
- [Contributing](CONTRIBUTING.md) · [Governance](GOVERNANCE.md) · [Security](SECURITY.md)

---

<sub>Licensed under [Apache-2.0](LICENSE). `groundfog licences` prints the licences of the third-party code in a release.</sub>

<sub>Not affiliated with or endorsed by Google LLC. Google Cloud, GCP, GKE, BigQuery and related marks are trademarks of Google LLC. Kubernetes is a registered trademark of The Linux Foundation.</sub>
