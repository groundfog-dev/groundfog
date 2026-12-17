---
title: Alternatives and comparisons
description: How groundfog compares with floci-gcp, cloudemu, minisky, Google's own emulators and a real GCP project, and whether there is a LocalStack for GCP.
lastUpdated: 2026-12-17
# FAQPage structured data (#1305 7) for the questions this page answers.
# Each question is a heading below and each answer a paragraph under it,
# word for word: internal/devtool's TestSiteStructuredData checks both.
head:
  - tag: title
    content: GCP emulators compared | groundfog
  - tag: script
    attrs:
      type: application/ld+json
    content: >-
      {"@context": "https://schema.org",
      "@type": "FAQPage",
      "mainEntity": [
      {"@type": "Question", "name": "Is there a LocalStack for GCP?",
      "acceptedAnswer": {"@type": "Answer", "text": "Not yet from LocalStack. As of 2026-12-17, its site lists LocalStack for GCP as coming soon, with a waitlist and a private preview planned for early 2027. Open-source emulators that cover several Google Cloud Products are available now: groundfog, floci-gcp, cloudemu and minisky."}},
      {"@type": "Question", "name": "Does Google ship a Cloud Storage emulator?",
      "acceptedAnswer": {"@type": "Answer", "text": "No. Google's emulators cover Pub/Sub, Firestore, Datastore, Spanner and Bigtable, and the Go client library's documentation says there is no official emulator for Cloud Storage. fake-gcs-server, groundfog and floci-gcp are among the open-source emulators that cover it."}},
      {"@type": "Question", "name": "Is there a BigQuery emulator?",
      "acceptedAnswer": {"@type": "Answer", "text": "Not from Google. The community goccy/bigquery-emulator implements part of the BigQuery API, and groundfog can forward BigQuery requests to it, with the limits listed on groundfog's BigQuery page. floci-gcp has a BigQuery emulator of its own, which runs queries on DuckDB."}},
      {"@type": "Question", "name": "Does groundfog replace testing in a real GCP project?",
      "acceptedAnswer": {"@type": "Answer", "text": "No. groundfog emulates a subset of Google Cloud, and the coverage matrix says how faithfully. Run fast, frequent tests against groundfog, and keep a smaller set of tests against a real project for what an emulator can't show, such as quotas, performance and Google's own behaviour changes."}},
      {"@type": "Question", "name": "Is groundfog free?",
      "acceptedAnswer": {"@type": "Answer", "text": "Yes. groundfog is open source under the Apache-2.0 licence, and it needs no account, no GCP project and no credentials."}}
      ]}
sidebar:
  label: Alternatives and comparisons
---

This page compares groundfog with the other ways to run code that targets Google Cloud without a
Google Cloud project, and with using a real project. It was checked against the
sources it links on **2026-12-12**, and the sections on LocalStack and on emulators that cover
several Products on **2026-12-17**. Versions and features change, so follow the links for the
current state. If something here is out of date or unfair, please
[open an issue](https://github.com/groundfog-dev/groundfog/issues).

## At a glance

| Option | What it covers | Licence or cost |
| --- | --- | --- |
| groundfog | Several Products in one process, with IAM: Cloud Storage, Pub/Sub, Cloud SQL for PostgreSQL, GKE, load balancing and more ([coverage matrix](/reference/coverage/)); Firestore, Datastore, Spanner and Bigtable through Google's emulators | Apache-2.0 |
| floci-gcp | Many Products, including BigQuery, Cloud Run, Cloud SQL and GKE | MIT |
| cloudemu | APIs of AWS, Azure, Google Cloud and (opt-in) OCI, in memory by default | MIT |
| minisky | Many Products, including Compute Engine, BigQuery and Vertex AI | MIT |
| Google's emulators (`gcloud emulators`) | One emulator each for Pub/Sub, Firestore, Datastore, Spanner and Bigtable | Free, from Google |
| Firebase Local Emulator Suite | Firebase's Products, including Cloud Firestore, Cloud Storage for Firebase, Authentication, Cloud Functions and Pub/Sub | Free, from Google |
| fake-gcs-server | Cloud Storage | BSD-2-Clause |
| goccy/bigquery-emulator | Part of BigQuery | MIT |
| PostgreSQL, kind, minikube, k3d | The software under Cloud SQL and GKE, without their APIs | PostgreSQL, Apache-2.0, MIT |
| A real GCP project | Everything, as it behaves in production | Billed by use |

## Emulators that cover several Products

Three other open-source projects emulate several Google Cloud Products together. Each one
and groundfog ran the same tasks on 2026-12-17, on Linux (amd64), with Google's client libraries and
version 8.12.0 of the `google` provider. The commands and results are on
[issue #1470](https://github.com/groundfog-dev/groundfog/issues/1470). What each project covers beyond
these tasks comes from its own documentation, not from a test.

| Task | floci-gcp 0.16.0 | cloudemu 2.15.1 | minisky 1.5.0 | groundfog 0.21.0 |
| --- | --- | --- | --- | --- |
| Cloud Storage with the Go and Python clients | Works | Works in Go; Python downloads fail (501) | Uploads work; downloads fail (501) | Works |
| Pub/Sub with the Go and Python clients (gRPC) | Works | Fails; REST works | Fails at the documented address; REST works, and so does gRPC to its Pub/Sub container's own port | Works |
| `tofu apply` of a bucket, a topic, a subscription, a service account and IAM bindings, then `tofu plan` | No changes | No changes | The bucket's IAM binding fails, and the plan shows changes | No changes |
| Cloud SQL instance, database and user from OpenTofu, queried with `psql` | Works, on real PostgreSQL | No database by default (see below) | Real PostgreSQL, but the user and the root password set through the API can't log in | Works, on real PostgreSQL |
| GKE cluster used with `kubectl` | Real k3s, with one node even when two are asked for | Simulated: pods report `Running`, but no container runs | No cluster by default (see below) | Real k3s, with a container for each node |
| Service account that may only read one bucket tries to write to it | Refused, with enforcement on | Allowed | Allowed | Refused, with enforcement on |
| The same account calls Pub/Sub and Secret Manager | Refused, with enforcement on | Allowed | Allowed | Refused, with enforcement on |
| The same account calls Cloud SQL, GKE, VPC networks and Cloud DNS | Allowed | Allowed | Allowed | Refused, with enforcement on |

minisky issued no token for the service account, so its calls used a made-up one. Neither floci-gcp
nor groundfog refuses calls by default. floci-gcp needs
`FLOCI_GCP_SERVICES_IAM_AUTHORIZATION_MODE=enforce`, and groundfog needs `--iam-mode enforce`: its
default IAM enforcement level, `audit`, logs a denial and allows the call ([IAM](/guides/products/iam/)).

### floci-gcp

[floci-gcp](https://github.com/floci-io/floci-gcp) (MIT) is one native binary, shipped as a
container image, that serves every API on one port. It passed the same client library, OpenTofu,
`psql` and `kubectl` tasks as groundfog.

- **It covers more:** its
  [service list](https://github.com/floci-io/floci-gcp/blob/0.16.0/docs/services/index.md) has
  BigQuery, Cloud Run, Cloud KMS, Managed Kafka, Eventarc, Cloud Tasks, Cloud Scheduler, Cloud
  Logging, Cloud SQL for MySQL, Firebase Auth, the Cloud Functions API (without running the
  functions) and Compute Engine VMs (as containers, if you
  [turn that on](https://github.com/floci-io/floci-gcp/blob/0.16.0/docs/services/compute.md#instance-containers)).
  groundfog emulates none of these. floci-gcp also has its own Firestore and Datastore, where
  groundfog runs Google's emulators.
- **groundfog goes further on:** IAM, which floci-gcp
  [doesn't enforce](https://github.com/floci-io/floci-gcp/blob/0.16.0/docs/services/iam.md#opt-in-enforcement)
  for Cloud SQL, GKE, VPC networks or Cloud DNS, nor inside a cluster, where
  [any token is `cluster-admin`](https://github.com/floci-io/floci-gcp/blob/0.16.0/docs/services/gke.md#kubectl-access);
  load balancers, which floci-gcp stores
  [without routing requests](https://github.com/floci-io/floci-gcp/blob/0.16.0/docs/services/compute.md#global-external-application-load-balancer);
  [Cloud SQL backups, import and export](https://github.com/floci-io/floci-gcp/blob/0.16.0/docs/services/cloud-sql-postgres.md#not-implemented);
  and Artifact Registry and Cloud Build, which its service list doesn't have.
- **Choose it when** you need one of those extra Products, above all BigQuery or Cloud Run, and
  don't need IAM checks on Cloud SQL or GKE.

### cloudemu

[cloudemu](https://github.com/stackshy/cloudemu) (MIT) emulates AWS, Azure, Google Cloud
and, if you turn it on, OCI from one binary or container. By default it runs in memory, without Docker.

- **It covers more:** three other clouds, and
  [55 Google Cloud services](https://github.com/stackshy/cloudemu/blob/v2.15.1/README.md)
  by its own count, most of which groundfog doesn't have.
- **It simulates more:** by default a Cloud SQL instance is a record with no database behind it, and
  a GKE cluster answers `kubectl` with synthetic `logs` and `exec` output. Opt-in
  [real engines](https://github.com/stackshy/cloudemu/blob/v2.15.1/README.md#real-engines-opt-in) run
  databases, function code, VM boot scripts and Cloud Run containers; of these, only PostgreSQL was
  tested. In the `engines` image as published,
  [that fails](https://github.com/stackshy/cloudemu/issues/1819). Run as a non-root user it started,
  and the `postgres` user could query it, but the database and user created through the API weren't
  in it.
- **It doesn't check IAM on Google Cloud:** its
  [`--enforce-auth`](https://github.com/stackshy/cloudemu/blob/v2.15.1/contrib/server/README.md#iam-authorization-under---enforce-auth)
  option checks IAM on AWS calls, not on Google Cloud ones.
- **Choose it when** your code targets more than one cloud, or you test provisioning code against
  many APIs and can do without real databases and clusters behind them.

### minisky

[minisky](https://github.com/qamarudeenm/minisky) (MIT) is one Go binary with a dashboard. It runs
Google's emulators and fake-gcs-server in containers, next to its own implementations.

- **It covers more:** its
  [README](https://github.com/qamarudeenm/minisky/blob/v1.5.0/README.md#-what-happens-when-you-create-a-resource)
  lists Compute Engine VMs that run as containers, Cloud Run and Cloud Functions, BigQuery queries on
  DuckDB (on Linux, once you set
  [`MINISKY_BQ_BACKEND=duckdb`](https://github.com/qamarudeenm/minisky/blob/v1.5.0/pkg/shims/bigquery/duckdb_integration_cgo.go)),
  and Vertex AI calls answered by a local model. groundfog emulates none of these.
- **It checks less:** by its own
  [changelog](https://github.com/qamarudeenm/minisky/blob/v1.5.0/CHANGELOG.md), IAM is "analysed, not
  enforced", though `minisky iam explain` says whether a policy grants a permission. GKE clusters are
  records unless you install kind and turn its
  [kind backend](https://github.com/qamarudeenm/minisky/blob/v1.5.0/pkg/shims/gke/kind_integration.go)
  on, which wasn't tested here.
- **Choose it when** you want local VMs, BigQuery SQL or Vertex AI calls without a key, and a
  dashboard to look at them in.

### groundfog

groundfog covers fewer Products than any of the three. Choose it when how closely they behave
matters more than how many there are: IAM that, once you turn enforcement on, is checked across its
Services and inside clusters; GKE clusters with a container for each node; load balancers that route
requests; and a [coverage matrix](/reference/coverage/) that says what is real, what is reimplemented
and what is only recorded. Like floci-gcp, it runs real PostgreSQL and k3s.

## Google's emulators

Google ships emulators for five Products through the gcloud CLI. As of 2026-12-12,
[`gcloud emulators`](https://docs.cloud.google.com/sdk/gcloud/reference/emulators) lists Firestore
and Spanner, and
[`gcloud beta emulators`](https://docs.cloud.google.com/sdk/gcloud/reference/beta/emulators) lists
Bigtable, Datastore, Firestore, Pub/Sub and Spanner. Each is a separate process with its own port
and its own `*_EMULATOR_HOST` variable. Google documents the
[Spanner emulator](https://docs.cloud.google.com/spanner/docs/emulator) as keeping its data in
memory only, without TLS, authentication or IAM.

They are the reference for their Products, and a good choice when your code uses only one of
them. groundfog builds on them rather than competing: it runs Google's Firestore, Datastore,
Spanner and Bigtable emulators for you as
[Managed emulators](/guides/running/external-emulators/#managed-emulators), behind the same
endpoint as its own Services ([Firestore](/guides/products/firestore/),
[Spanner](/guides/products/spanner/)). Pub/Sub is the exception: groundfog has its own
[Pub/Sub emulator](/guides/products/pubsub/), with IAM, wired to Cloud Storage notifications and
Cloud Build; its page lists what it supports.

The [Firebase Local Emulator Suite](https://firebase.google.com/docs/emulator-suite) covers
Firebase's Products, among them Cloud Firestore, Realtime Database, Cloud Storage for Firebase,
Authentication, Hosting, Cloud Functions and Pub/Sub. It suits Firebase apps; groundfog suits code
written against the Google Cloud APIs and client libraries.

## Single-Product emulators

- **[fake-gcs-server](https://github.com/fsouza/fake-gcs-server)** (BSD-2-Clause) emulates Cloud
  Storage's JSON API, with part of the XML API, as a Go library or as a standalone binary and
  Docker image. It is maintained, its latest release being v1.56.1 (2026-08-24). Google's own
  [Go client documentation](https://github.com/googleapis/google-cloud-go/blob/main/storage/doc.go)
  notes that there is no official Cloud Storage emulator. Use fake-gcs-server when Cloud Storage
  is all you need, or when you want it inside a Go test process; groundfog's
  [Cloud Storage emulator](/guides/products/cloud-storage/) adds IAM, signed URLs with emulator
  keys, Pub/Sub notifications and the rest of the Instance.
- **[goccy/bigquery-emulator](https://github.com/goccy/bigquery-emulator)** (MIT) implements part
  of the BigQuery API on SQLite, with GoogleSQL support; its README calls it beta, and its latest
  release is v0.8.1 (2026-06-13). Google ships no BigQuery emulator. groundfog doesn't emulate
  BigQuery either, and forwards it to this project instead: the
  [BigQuery emulator](/guides/products/bigquery/) page lists what works through it.
- [Testcontainers](https://java.testcontainers.org/modules/gcloud/) has GCloud modules that start
  Google's emulators and the BigQuery emulator above in containers, one per Product.

## Cloud SQL and GKE

Google has no emulator for Cloud SQL or GKE. Without an emulator that has them, such as groundfog or
[floci-gcp](#floci-gcp), local development usually runs
the software underneath: a PostgreSQL container instead of Cloud SQL, and a local Kubernetes
cluster such as [kind](https://kind.sigs.k8s.io/), [minikube](https://minikube.sigs.k8s.io/) or
[k3d](https://k3d.io/) instead of GKE. That works for application code, but nothing then answers the
Cloud SQL Admin API or the GKE API, so gcloud commands, OpenTofu modules and the
[Cloud SQL Auth Proxy](https://docs.cloud.google.com/sql/docs/mysql/sql-proxy), which connects
to Cloud SQL instances, have nothing to talk to. groundfog runs the same real software (PostgreSQL
for [Cloud SQL](/guides/products/cloud-sql/), k3s for [GKE](/guides/products/gke/)) behind
those APIs.

## A real GCP project

A real project is the only complete and exact Google Cloud. It is also slower to set up and tear
down, needs credentials and network access, and costs money, which makes it awkward for every
test run and for CI on forks. groundfog emulates a subset, and its
[coverage matrix](/reference/coverage/) says how faithfully each part behaves
([Fidelity](/concepts/fidelity/)). Most teams use both: an emulator for the fast, frequent tests,
and a real project for the rest.

## Is there a LocalStack for GCP?

Not yet from LocalStack. As of 2026-12-17, its site lists LocalStack for GCP as coming soon, with a
waitlist and a private preview planned for early 2027. Open-source emulators that cover several
Google Cloud Products are available now: groundfog, floci-gcp, cloudemu and minisky.

[Emulators that cover several Products](#emulators-that-cover-several-products) compares those four.
LocalStack [plans](https://www.localstack.cloud/localstack-for-gcp) to start its preview with Cloud
Storage, IAM and Cloud KMS, and says it will need a LocalStack account. groundfog's
default ports stay clear of LocalStack's, so the two can run side by side
([Service endpoints](/reference/service-endpoints/)).

## Frequently asked questions

### Does Google ship a Cloud Storage emulator?

No. Google's emulators cover Pub/Sub, Firestore, Datastore, Spanner and Bigtable, and the Go client library's documentation says there is no official emulator for Cloud Storage. fake-gcs-server, groundfog and floci-gcp are among the open-source emulators that cover it.

### Is there a BigQuery emulator?

Not from Google. The community goccy/bigquery-emulator implements part of the BigQuery API, and groundfog can forward BigQuery requests to it, with the limits listed on groundfog's BigQuery page. floci-gcp has a BigQuery emulator of its own, which runs queries on DuckDB.

### Does groundfog replace testing in a real GCP project?

No. groundfog emulates a subset of Google Cloud, and the coverage matrix says how faithfully. Run fast, frequent tests against groundfog, and keep a smaller set of tests against a real project for what an emulator can't show, such as quotas, performance and Google's own behaviour changes.

### Is groundfog free?

Yes. groundfog is open source under the Apache-2.0 licence, and it needs no account, no GCP project and no credentials.
