package gateway

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/linuxuser586/gcpemu/internal/config"
	"github.com/linuxuser586/gcpemu/internal/emu"
)

// The Admin API and the Web console refuse cross-site requests, on
// loopback too, where no Admin token guards them (ADR 0101). The public
// APIs stay open to them, as browser apps call GCS with CORS on GCP.
func TestCrossOriginRequests(t *testing.T) {
	for _, tc := range []struct {
		name, method, path string
		header             map[string]string
		served             bool
	}{
		{"cross-site seed by a web page", http.MethodPost, "/_emu/v1/seed",
			map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site", "Content-Type": "text/plain"}, false},
		{"cross-site seed from a browser without Sec-Fetch-Site", http.MethodPost, "/_emu/v1/seed",
			map[string]string{"Origin": "https://evil.example", "Content-Type": "text/plain"}, false},
		{"cross-site console POST", http.MethodPost, "/console/api",
			map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"}, false},
		{"the CLI, which sends neither header", http.MethodPost, "/_emu/v1/seed", nil, true},
		{"the console's own same-origin call", http.MethodPost, "/_emu/v1/reset",
			map[string]string{"Origin": "http://127.0.0.1:4443", "Sec-Fetch-Site": "same-origin"}, true},
		{"a cross-site GET, which CORS keeps unreadable", http.MethodGet, "/_emu/v1/env",
			map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"}, true},
		{"a browser app's cross-site public API call", http.MethodPost, "/upload/storage/v1/b/b/o",
			map[string]string{"Origin": "https://app.example", "Sec-Fetch-Site": "cross-site"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := New(&emu.Env{Config: &config.Config{}, Log: slog.New(slog.DiscardHandler)}, nil)
			served := false
			h := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served = true })
			g.HandleAdmin(h)
			g.HandleConsole(h)
			g.mux.Handle("/upload/", h)
			r := httptest.NewRequest(tc.method, "http://127.0.0.1:4443"+tc.path, strings.NewReader("{}"))
			for k, v := range tc.header {
				r.Header.Set(k, v)
			}
			w := httptest.NewRecorder()
			g.ServeHTTP(w, r)
			if served != tc.served {
				t.Fatalf("served %v, want %v (%d %s)", served, tc.served, w.Code, w.Body)
			}
			if !tc.served && w.Code != http.StatusForbidden {
				t.Errorf("refused with %d %s, want 403", w.Code, w.Body)
			}
		})
	}
}
