---
title: Apply OpenTofu modules locally
description: Apply, plan and destroy your OpenTofu modules for Google Cloud against a local emulator, unmodified, with no GCP project or credentials. groundfog tofu-provider points the google provider at it.
head:
  - tag: title
    content: OpenTofu with a local GCP emulator – apply modules locally | groundfog
sidebar:
  order: 2
---

Your OpenTofu modules for Google Cloud can run against a groundfog Instance on your workstation or
in CI: no GCP project, no credentials and no bill, and the module itself stays as it is. Buckets,
topics, IAM, DNS zones and networks are emulated; Cloud SQL instances and GKE clusters come up as
real PostgreSQL and real Kubernetes, so what you apply can be used, not only planned.

`groundfog tofu-provider` prints a `provider "google"` block with an Endpoint override for every
Service the running Instance serves, so start the Instance with the Services your modules use
first:

```sh
groundfog start --detach --services iam,gcs,pubsub,dns,compute
groundfog tofu-provider --project my-project > provider_override.tf
tofu init
tofu apply
tofu plan        # expect no changes
tofu destroy
groundfog stop
```

The block sets `project`, `region` (`--region`, default `us-central1`), `access_token = "owner"`,
which the emulator accepts as the Default principal, and one `*_custom_endpoint` per API.
A file whose name ends in `_override.tf` merges into the module's own `provider "google"` block, so
the module itself stays as it is for GCP. Keep `provider_override.tf` out of version control, or
write it in CI only.

The block is ordinary provider configuration for the `hashicorp/google` provider, which Terraform
uses too; the acceptance suite below runs OpenTofu.

## `google-beta`

`groundfog tofu-provider --beta` also prints a `provider "google-beta"` block for modules that use
`provider = google-beta`. It has the same Endpoint overrides, except that container's is
`/container/v1beta1/`. It is opt-in because a `google-beta` block makes OpenTofu require the
`hashicorp/google-beta` provider.

## Why `universe_domain`

Both blocks set `universe_domain = "groundfog.invalid"`. Without it, the provider looks up the
caller's email at `openidconnect.googleapis.com` every time it is configured. No Endpoint
override covers that URL, so each run calls Google, or stalls for about 10 minutes when there is no DNS.
An API that the block gives no Endpoint override is addressed as `<api>.groundfog.invalid`, which never
resolves, so the call fails instead of reaching Google. Providers older than 7.2 still make the
lookup. Upgrade them, or set `HTTPS_PROXY` to an address that refuses connections.

A provider block that loads a service-account key the emulator issued needs the same setting
([gcloud and the client libraries](/guides/networking/gcloud-and-client-libraries/)).

## What is covered

Cloud SQL, GKE and Cloud Build resources need a
[container runtime](/guides/running/container-runtime/). The
[OpenTofu acceptance](/project/acceptance-suites/#opentofu-acceptance-srs-111-if-001) applies one
module per service area with the current and previous minors of `google` and `google-beta`; the
resource types its modules declare are the supported surface. The
[coverage matrix](/reference/coverage/) lists the Products.

## Next

- [Run it in GitHub Actions](/guides/jobs/github-actions/), to apply your modules on every pull
  request.
- [Wait for resources](/guides/running/wait-for-resources/), for a GKE cluster or a load
  balancer's health after `tofu apply`.
- The Product pages, such as [Cloud SQL local development](/guides/products/cloud-sql/) and
  [GKE local cluster](/guides/products/gke/), for what each resource does once applied.
