package frontend

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"strconv"
	"testing"

	"github.com/linuxuser586/gcpemu/internal/config"
	"github.com/linuxuser586/gcpemu/internal/emu"
	"github.com/linuxuser586/gcpemu/internal/porttest"
)

// A Containerized Instance keeps the frontend's dynamic port out of
// --port-range, whose published ports forwarding rules (on any runtime)
// and LoadBalancer Services (on a VM runtime) need (ADR 0012); an
// Instance on the host, or in a container on the host's network, takes
// one from the range (#502). So does its workload Service endpoint (ADR 0092).
func TestStartPortRange(t *testing.T) {
	lo := porttest.Window(t, 2)
	noRT := emu.NoRuntime(errors.New("no runtime found"))
	for _, tc := range []struct {
		name    string
		markers bool
		setting string
		self    string
		found   bool
		err     error
		inRange bool
	}{
		{"on the host", false, "auto", "", false, noRT, true},
		{"runtime: bridge container", true, "auto", "abc", true, nil, false},
		{"runtime: host network", true, "auto", "", true, nil, true},
		{"runtime: can't find its container, set false", true, "false", "", false, nil, true},
		{"no runtime: guessed containerized", true, "auto", "", false, noRT, false},
		{"no runtime: set false", true, "false", "", false, noRT, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Defaults()
			cfg.PortRange = strconv.Itoa(lo) + "-" + strconv.Itoa(lo+1)
			cfg.Containerized = tc.setting
			env := &emu.Env{Config: &cfg, Endpoints: emu.NewEndpoints(), Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
				ContainerizedProbe: &emu.ContainerizedProbe{
					Markers: func() bool { return tc.markers },
					Self:    func(context.Context) (string, bool, error) { return tc.self, tc.found, tc.err },
				}}
			f := New(env, nil)
			if err := f.Start(); err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			for _, addr := range []string{f.Addr(), env.Endpoints.Get(WorkloadEndpoint)} {
				_, ps, _ := net.SplitHostPort(addr)
				p, _ := strconv.Atoi(ps)
				if got := p == lo || p == lo+1; got != tc.inRange {
					t.Errorf("listener at %s; in --port-range %d-%d: %v, want %v", addr, lo, lo+1, got, tc.inRange)
				}
			}
		})
	}
}
