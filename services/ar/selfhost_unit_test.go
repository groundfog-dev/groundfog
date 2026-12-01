package ar

import (
	"testing"

	"github.com/linuxuser586/gcpemu/internal/config"
	"github.com/linuxuser586/gcpemu/internal/emu"
)

// selfHost recognises only addresses that reach this registry's own
// listener: a loopback host on its port, and on its bind address. Another
// Instance on another loopback address and the same port is an upstream
// like any other (gcpemu-testdir runs Instances that way).
func TestSelfHost(t *testing.T) {
	svc := func(bind, addr string) *Service {
		cfg := config.Defaults()
		cfg.Bind = bind
		eps := emu.NewEndpoints()
		eps.Set("ar", addr)
		return &Service{env: &emu.Env{Config: &cfg, Endpoints: eps}}
	}
	for _, tc := range []struct {
		bind, addr, host, scheme string
		want                     bool
	}{
		// Twinned 127.0.0.1 / [::1]: both, and localhost.
		{"127.0.0.1", "127.0.0.1:4561", "127.0.0.1:4561", "", true},
		{"127.0.0.1", "127.0.0.1:4561", "[::1]:4561", "", true},
		{"127.0.0.1", "127.0.0.1:4561", "localhost:4561", "", true},
		{"127.0.0.1", "127.0.0.1:4561", "LOCALHOST:4561", "", true},
		{"127.0.0.1", "127.0.0.1:4561", "localhost.:4561", "", true},
		{"127.0.0.1", "127.0.0.1:4561", "127.0.0.183:4561", "", false},
		{"127.0.0.1", "127.0.0.1:4561", "127.0.0.1:4562", "", false},
		// Its own loopback alias: only that address.
		{"127.0.0.183", "127.0.0.183:4561", "127.0.0.183:4561", "", true},
		{"127.0.0.183", "127.0.0.183:4561", "127.0.0.1:4561", "", false},
		{"127.0.0.183", "127.0.0.183:4561", "localhost:4561", "", false},
		// Every interface: every loopback address.
		{"0.0.0.0", "[::]:4561", "127.0.0.183:4561", "", true},
		{"0.0.0.0", "[::]:4561", "localhost:4561", "", true},
		// Not loopback at all.
		{"127.0.0.1", "127.0.0.1:4561", "docker.io", "", false},
		// No port: the scheme's.
		{"127.0.0.1", "127.0.0.1:80", "localhost", "http", true},
		{"127.0.0.1", "127.0.0.1:80", "localhost", "https", false},
		{"127.0.0.1", "127.0.0.1:443", "localhost", "https", true},
	} {
		if got := svc(tc.bind, tc.addr).selfHost(tc.host, tc.scheme); got != tc.want {
			t.Errorf("bind %s, registry %s: selfHost(%q, %q) = %v, want %v", tc.bind, tc.addr, tc.host, tc.scheme, got, tc.want)
		}
	}
}
