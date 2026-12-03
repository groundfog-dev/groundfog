package ar

import (
	"net/http"

	"github.com/linuxuser586/gcpemu/internal/emu"
)

// The workload Service endpoint (frontend.RegistryWorkloadEndpoint) serves the
// registry to Workload callers (ADR 0092): GKE pods and Cloud Build steps,
// through the registry proxies of GKE nodes and the Build agent, and
// through the Google front end's workload Service endpoint by registry hostname.
// It is served like the loopback listener, except that under enforce a
// request without credentials, or with the owner token, is challenged
// rather than taken as the Default principal, and the token endpoint
// hands such a caller nothing (token). Mirror pulls need no credentials at
// any level and still pass. Under audit the Default principal's
// permission checks log the would-be refusal (emu.PolicyAuthorizer).

// workloadHandler wraps the registry handler for the workload Service endpoint.
func (s *Service) workloadHandler(next http.Handler) http.Handler {
	guard := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.enforcing() && anonymous(r) && r.URL.Path != "/v2/token" && !s.mirrorPull(r) {
			w.Header().Set("Docker-Distribution-API-Version", "registry/2.0")
			name, action := challengeScope(r)
			s.challenge(w, r, name, action)
			return
		}
		next.ServeHTTP(w, r)
	})
	auth := s.withRegistryAuth(guard)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth.ServeHTTP(w, r.WithContext(emu.WithWorkloadCaller(r.Context())))
	})
}

// mirrorPull reports whether r is served from the pull-through mirror
// (mirrorTarget), which takes no credentials.
func (s *Service) mirrorPull(r *http.Request) bool {
	name, _, _, ok := route(r.URL.Path)
	if !ok {
		return false
	}
	_, mirror, _ := s.mirrorTarget(r, name)
	return mirror
}
