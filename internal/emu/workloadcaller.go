package emu

import (
	"context"
	"log/slog"
	"sync/atomic"

	"github.com/linuxuser586/gcpemu/internal/apierr"
	"github.com/linuxuser586/gcpemu/internal/config"
)

// AllUsers is the Principal a request without credentials is checked as
// when it may not be the Default principal: a policy member allUsers, and
// no other, matches it.
const AllUsers Principal = "allUsers"

// workloadCallerKey marks the context of a Workload caller's request.
type workloadCallerKey struct{}

// WithWorkloadCaller marks ctx as a request from a Workload caller: one
// that arrived on the workload Service endpoint of the Google front end or
// of the registry, which only the Workload front-end relays and the
// registry proxies of GKE nodes and the Cloud Build agent reach
// (ADR 0092).
func WithWorkloadCaller(ctx context.Context) context.Context {
	return context.WithValue(ctx, workloadCallerKey{}, true)
}

// WorkloadCaller reports whether WithWorkloadCaller marked ctx.
func WorkloadCaller(ctx context.Context) bool {
	v, _ := ctx.Value(workloadCallerKey{}).(bool)
	return v
}

// noCredentialsKey marks the context of a Workload caller's request that
// sent no credentials; its value records whether the would-be refusal was
// logged.
type noCredentialsKey struct{}

// WithNoCredentials marks ctx as a Workload caller's request that sent no
// credentials, or the owner token, and so was given the Default principal.
// Check refuses it under enforce what allUsers may not do (ADR 0092).
func WithNoCredentials(ctx context.Context) context.Context {
	return context.WithValue(ctx, noCredentialsKey{}, new(atomic.Bool))
}

// NoCredentials reports whether WithNoCredentials marked ctx.
func NoCredentials(ctx context.Context) bool {
	_, ok := ctx.Value(noCredentialsKey{}).(*atomic.Bool)
	return ok
}

// claimedKey marks the context of a request whose Credentials the Service
// that owns its route claimed.
type claimedKey struct{}

// WithClaimedCredentials marks ctx as a request whose Credentials the
// Service that owns its route verifies itself, such as a Cloud Storage
// request signature in its Authorization header or query string (ADR 0093,
// #1353). Forwarded over a link, it keeps the Authorization header for the
// Instance that holds the key; a query signature travels in the URL.
func WithClaimedCredentials(ctx context.Context) context.Context {
	return context.WithValue(ctx, claimedKey{}, true)
}

// ClaimedCredentials reports whether WithClaimedCredentials marked ctx.
func ClaimedCredentials(ctx context.Context) bool {
	v, _ := ctx.Value(claimedKey{}).(bool)
	return v
}

// CredentialsMissingError is GCP's answer to a request without
// credentials: 401 UNAUTHENTICATED, reason CREDENTIALS_MISSING.
func CredentialsMissingError() *apierr.Error {
	return apierr.Unauthenticated("Request is missing required authentication credential. Expected OAuth 2 access token, login cookie or other valid authentication credential.").
		WithReason("googleapis.com", "CREDENTIALS_MISSING")
}

// RefuseNoCredentials decides a Workload caller's request without
// credentials at IAM level mode: CredentialsMissingError under enforce;
// under audit nil, after logging the would-be refusal with args once per
// request (ctx); nil under off.
func RefuseNoCredentials(ctx context.Context, mode string, log *slog.Logger, args ...any) error {
	switch mode {
	case config.IAMEnforce:
		return CredentialsMissingError()
	case config.IAMAudit:
		if logged, ok := ctx.Value(noCredentialsKey{}).(*atomic.Bool); !ok || !logged.Swap(true) {
			log.Warn("iam audit: would refuse: a Workload caller sent no credentials", args...)
		}
	}
	return nil
}
