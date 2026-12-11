// Package services lists the service modules compiled into groundfog.
package services

import (
	"groundfog.dev/internal/instance"
	"groundfog.dev/services/ar"
	"groundfog.dev/services/build"
	"groundfog.dev/services/cdn"
	"groundfog.dev/services/certs"
	"groundfog.dev/services/compute"
	"groundfog.dev/services/dns"
	"groundfog.dev/services/gcs"
	"groundfog.dev/services/gke"
	"groundfog.dev/services/iam"
	"groundfog.dev/services/lb"
	"groundfog.dev/services/nat"
	"groundfog.dev/services/pubsub"
	"groundfog.dev/services/secrets"
	"groundfog.dev/services/sql"
)

// Factories returns a constructor for every implemented service.
func Factories() map[string]instance.Factory {
	return map[string]instance.Factory{
		"iam":     iam.New,
		"compute": compute.New,
		"dns":     dns.New,
		"ar":      ar.New,
		"gcs":     gcs.New,
		"pubsub":  pubsub.New,
		"secrets": secrets.New,
		"sql":     sql.New,
		"gke":     gke.New,
		"nat":     nat.New,
		"certs":   certs.New,
		"lb":      lb.New,
		"cdn":     cdn.New,
		"build":   build.New,
	}
}
