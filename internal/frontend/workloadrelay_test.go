package frontend

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

// failingAddr fails for WorkloadEndpoint and resolves every other name.
func failingAddr(_ context.Context, name string) (string, error) {
	if name == WorkloadEndpoint {
		return "", errors.New("endpoint \"frontend-workload\" is not running")
	}
	return "10.0.0.1:1", nil
}

func googleHosts() []string { return []string{"storage.googleapis.com"} }

// A node whose front-end address fails starts without the relay, and the
// emulator's log says so, naming the node and the error (#1276).
func TestWorkloadRelayWarnsWhenAddrFails(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	log = log.With("cluster", "c1", "node", "gke-c1-pool-1")
	fe, hosts := WorkloadRelay(context.Background(), failingAddr, googleHosts, log, "gke")
	if fe != "" || hosts != nil {
		t.Fatalf("WorkloadRelay = %q, %v; want no relay", fe, hosts)
	}
	out := buf.String()
	for _, want := range []string{"level=WARN", `msg="gke: Workload front-end relay`, "node=gke-c1-pool-1", "cluster=c1", "is not running"} {
		if !strings.Contains(out, want) {
			t.Errorf("log %q lacks %q", out, want)
		}
	}
}

// Without a front end (hosts nil) no node gets the relay, so a failing
// address is expected and logs nothing.
func TestWorkloadRelayQuietWithoutFrontEnd(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	fe, hosts := WorkloadRelay(context.Background(), failingAddr, nil, log, "gke")
	if fe != "" || hosts != nil {
		t.Fatalf("WorkloadRelay = %q, %v; want no relay", fe, hosts)
	}
	if buf.Len() != 0 {
		t.Errorf("log = %q; want nothing", buf.String())
	}
}

// A resolvable front end gives the node its address and the Google hosts.
func TestWorkloadRelayConfigured(t *testing.T) {
	addr := func(context.Context, string) (string, error) { return "10.0.0.2:443", nil }
	fe, hosts := WorkloadRelay(context.Background(), addr, googleHosts, slog.New(slog.DiscardHandler), "gke")
	if fe != "10.0.0.2:443" || len(hosts) != 1 || hosts[0] != "storage.googleapis.com" {
		t.Fatalf("WorkloadRelay = %q, %v; want 10.0.0.2:443, [storage.googleapis.com]", fe, hosts)
	}
}
