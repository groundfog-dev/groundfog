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

// The console's origin, the API gateway's port, serves no Untrusted input
// as active content: an object a Workload caller uploaded as text/html
// must not run there with the Web console's rights (ADR 0101). Other
// origins keep GCP's headers.
func TestConsoleOriginSandboxesContent(t *testing.T) {
	for _, tc := range []struct {
		name, path, host string
		viaFrontend      bool
		grpc             bool
		sandboxed        bool
	}{
		{"JSON API media download", "/download/storage/v1/b/b/o/x.html?alt=media", "127.0.0.1:4443", false, false, true},
		{"path-style XML object read", "/b/x.html", "127.0.0.1:4443", false, false, true},
		{"XML API under its prefix", "/storage/b/x.html", "localhost:4443", false, false, true},
		{"through the Google front end, storage.googleapis.com's origin", "/b/x.html", "storage.googleapis.com", true, false, false},
		{"a Host mode hostname, its own origin", "/b/x.html", "storage.googleapis.com", false, false, false},
		{"the Web console, which runs its own scripts", "/console/", "127.0.0.1:4443", false, false, false},
		{"a gRPC call, which no browser renders", "/google.pubsub.v1.Publisher/Publish", "127.0.0.1:4443", false, true, false},
		{"the Admin API", "/_emu/v1/info", "127.0.0.1:4443", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := New(&emu.Env{Config: &config.Config{}, Log: slog.New(slog.DiscardHandler)}, nil)
			h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				_, _ = w.Write([]byte("<script>fetch('/_emu/v1/seed',{method:'POST'})</script>"))
			})
			g.HandleAdmin(h)
			g.HandleConsole(h)
			g.mux.Handle("/download/", h)
			g.mux.Handle("/storage/", h)
			g.mux.Handle("/", h)
			g.hosts["storage.googleapis.com"] = h
			r := httptest.NewRequest(http.MethodGet, "http://"+tc.host+tc.path, nil)
			if tc.grpc {
				r.ProtoMajor, r.ProtoMinor = 2, 0
				r.Header.Set("Content-Type", "application/grpc")
			}
			if tc.viaFrontend {
				r = r.WithContext(connContext(context.Background(), &frontConn{workload: true}))
			}
			w := httptest.NewRecorder()
			g.ServeHTTP(w, r)
			csp, sniff := w.Header().Get("Content-Security-Policy"), w.Header().Get("X-Content-Type-Options")
			if got := csp == "sandbox" && sniff == "nosniff"; got != tc.sandboxed {
				t.Errorf("Content-Security-Policy %q, X-Content-Type-Options %q; want sandboxed %v", csp, sniff, tc.sandboxed)
			}
		})
	}
}
