package gateway

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/linuxuser586/gcpemu/internal/config"
	"github.com/linuxuser586/gcpemu/internal/emu"
)

// The Admin API and the Web console are the API gateway port's alone: a
// request that came through a Google front end, whether a Host client's
// or a Workload caller's, never reaches them, whatever its Host (ADR
// 0101). On GCP storage.googleapis.com/_emu doesn't exist.
func TestFrontendRefusesAdmin(t *testing.T) {
	for _, tc := range []struct {
		name, method, path, host string
		via                      string // "", "frontend" or "workload"
		served                   bool
	}{
		{"a Workload caller's Admin API GET with a made-up Host", http.MethodGet, "/_emu/v1/env", "evil.internal", "workload", false},
		{"a Workload caller's seed POST", http.MethodPost, "/_emu/v1/seed", "localhost", "workload", false},
		{"a Host client's Admin API call through the front end", http.MethodGet, "/_emu/v1/info", "127.0.0.1", "frontend", false},
		{"the Web console through the front end", http.MethodGet, "/console/", "storage.googleapis.com", "frontend", false},
		{"the bare /_emu path through the front end", http.MethodGet, "/_emu", "storage.googleapis.com", "workload", false},
		{"the CLI on the API gateway's port", http.MethodGet, "/_emu/v1/env", "127.0.0.1:4443", "", true},
		{"a Workload caller's public API call", http.MethodGet, "/storage/v1/b", "storage.googleapis.com", "workload", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := New(&emu.Env{Config: &config.Config{}, Log: slog.New(slog.DiscardHandler)}, nil)
			served := false
			h := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served = true })
			g.HandleAdmin(h)
			g.HandleConsole(h)
			g.mux.Handle("/storage/", h)
			r := httptest.NewRequest(tc.method, "/", nil)
			r.URL.Path, r.Host = tc.path, tc.host
			if tc.via != "" {
				r = r.WithContext(connContext(context.Background(), &frontConn{workload: tc.via == "workload"}))
			}
			w := httptest.NewRecorder()
			g.ServeHTTP(w, r)
			if served != tc.served {
				t.Fatalf("served %v, want %v (%d %s)", served, tc.served, w.Code, w.Body)
			}
			if !tc.served && w.Code != http.StatusNotFound {
				t.Errorf("refused with %d %s, want 404 as for a path GCP doesn't have", w.Code, w.Body)
			}
		})
	}
}
