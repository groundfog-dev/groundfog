# The module the README's recording applies (just demo): a bucket, a Cloud SQL
# instance and a GKE cluster. Nothing in it is specific to groundfog, whose
# provider block is in a separate file that `groundfog tofu-provider` writes.

terraform {
  required_providers {
    google = {
      source  = "hashicorp/google"
      version = "~> 8.0"
    }
  }
}

resource "google_storage_bucket" "assets" {
  name     = "demo-assets"
  location = "US"
}

resource "google_sql_database_instance" "db" {
  name                = "demo-db"
  database_version    = "POSTGRES_18"
  region              = "us-central1"
  root_password       = "demo-password"
  deletion_protection = false

  settings {
    tier    = "db-perf-optimized-N-2"
    edition = "ENTERPRISE_PLUS"
    ip_configuration {
      authorized_networks {
        name  = "this-machine"
        value = "127.0.0.1/32"
      }
    }
  }
}

resource "google_sql_database" "shop" {
  name     = "shop"
  instance = google_sql_database_instance.db.name
}

resource "google_container_cluster" "apps" {
  name                = "demo-apps"
  location            = "us-central1-a"
  initial_node_count  = 2
  deletion_protection = false
}
