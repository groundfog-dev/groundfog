---
title: Alternatives and comparisons
description: How groundfog compares with Google's own emulators, fake-gcs-server, bigquery-emulator and a real GCP project, and whether there is a LocalStack for GCP.
lastUpdated: 2026-12-12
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
      "acceptedAnswer": {"@type": "Answer", "text": "Not from LocalStack. As of 2026-12-12, LocalStack's own site lists LocalStack for AWS, LocalStack for Snowflake and LocalStack for Azure (in public preview), and no Google Cloud product. groundfog plays a similar role for a subset of Google Cloud: one process that emulates several Products together, with IAM, for local development and CI."}},
      {"@type": "Question", "name": "Does Google ship a Cloud Storage emulator?",
      "acceptedAnswer": {"@type": "Answer", "text": "No. Google's emulators cover Pub/Sub, Firestore, Datastore, Spanner and Bigtable, and the Go client library's documentation says there is no official emulator for Cloud Storage. groundfog and fake-gcs-server are open-source Cloud Storage emulators."}},
      {"@type": "Question", "name": "Is there a BigQuery emulator?",
      "acceptedAnswer": {"@type": "Answer", "text": "Not from Google. The community goccy/bigquery-emulator implements part of the BigQuery API, and groundfog can forward BigQuery requests to it, with the limits listed on groundfog's BigQuery page."}},
      {"@type": "Question", "name": "Does groundfog replace testing in a real GCP project?",
      "acceptedAnswer": {"@type": "Answer", "text": "No. groundfog emulates a subset of Google Cloud, and the coverage matrix says how faithfully. Run fast, frequent tests against groundfog, and keep a smaller set of tests against a real project for what an emulator can't show, such as quotas, performance and Google's own behaviour changes."}},
      {"@type": "Question", "name": "Is groundfog free?",
      "acceptedAnswer": {"@type": "Answer", "text": "Yes. groundfog is open source under the Apache-2.0 licence, and it needs no account, no GCP project and no credentials."}}
      ]}
sidebar:
  label: Alternatives and comparisons
---

This page compares groundfog with the other ways to run code that targets Google Cloud without a
Google Cloud project, and with using a real project. It was checked on **2026-12-12** against the
sources it links; versions and features change, so follow the links for the current state. If
something here is out of date or unfair, please
[open an issue](https://github.com/groundfog-dev/groundfog/issues).

## At a glance

| Option | What it covers | Licence or cost |
| --- | --- | --- |
| groundfog | Several Products in one process, with IAM: Cloud Storage, Pub/Sub, Cloud SQL for PostgreSQL, GKE, load balancing and more ([coverage matrix](/reference/coverage/)); Firestore, Datastore, Spanner and Bigtable through Google's emulators | Apache-2.0 |
| Google's emulators (`gcloud emulators`) | One emulator each for Pub/Sub, Firestore, Datastore, Spanner and Bigtable | Free, from Google |
| Firebase Local Emulator Suite | Firebase's Products, including Cloud Firestore, Cloud Storage for Firebase, Authentication, Cloud Functions and Pub/Sub | Free, from Google |
| fake-gcs-server | Cloud Storage | BSD-2-Clause |
| goccy/bigquery-emulator | Part of BigQuery | MIT |
| PostgreSQL, kind, minikube, k3d | The software under Cloud SQL and GKE, without their APIs | PostgreSQL, Apache-2.0, MIT |
| A real GCP project | Everything, as it behaves in production | Billed by use |

## Google's emulators

Google ships emulators for five Products through the gcloud CLI. As of this page's date,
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

Google has no emulator for Cloud SQL or GKE. Without groundfog, local development usually runs
the software underneath: a PostgreSQL container instead of Cloud SQL, and a local Kubernetes
cluster such as [kind](https://kind.sigs.k8s.io/), [minikube](https://minikube.sigs.k8s.io/) or
[k3d](https://k3d.io/) instead of GKE. That works for application code, but nothing answers the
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

Not from LocalStack. As of 2026-12-12, LocalStack's own site lists LocalStack for AWS, LocalStack
for Snowflake and LocalStack for Azure (in public preview), and no Google Cloud product. groundfog
plays a similar role for a subset of Google Cloud: one process that emulates several Products
together, with IAM, for local development and CI.

Source: [localstack.cloud](https://www.localstack.cloud/), checked 2026-12-12. groundfog's
default ports stay clear of LocalStack's, so the two can run side by side
([Service endpoints](/reference/service-endpoints/)).

## Frequently asked questions

### Does Google ship a Cloud Storage emulator?

No. Google's emulators cover Pub/Sub, Firestore, Datastore, Spanner and Bigtable, and the Go client library's documentation says there is no official emulator for Cloud Storage. groundfog and fake-gcs-server are open-source Cloud Storage emulators.

### Is there a BigQuery emulator?

Not from Google. The community goccy/bigquery-emulator implements part of the BigQuery API, and groundfog can forward BigQuery requests to it, with the limits listed on groundfog's BigQuery page.

### Does groundfog replace testing in a real GCP project?

No. groundfog emulates a subset of Google Cloud, and the coverage matrix says how faithfully. Run fast, frequent tests against groundfog, and keep a smaller set of tests against a real project for what an emulator can't show, such as quotas, performance and Google's own behaviour changes.

### Is groundfog free?

Yes. groundfog is open source under the Apache-2.0 licence, and it needs no account, no GCP project and no credentials.
