package instance

import (
	"context"
	"log/slog"
	"testing"

	"github.com/linuxuser586/gcpemu/internal/netplane"
)

// TestProbeVMRelaySkips: an Instance with no netplane yet, or no VM
// relay running, runs no probe and says why.
func TestProbeVMRelaySkips(t *testing.T) {
	for name, plane := range map[string]*netplane.Plane{
		"no netplane": nil,
		"no VM relay": netplane.New(nil, func() map[string]string { return nil }, "127.0.0.1", slog.New(slog.DiscardHandler)),
	} {
		t.Run(name, func(t *testing.T) {
			st := probeVMRelay(context.Background(), plane)
			if st.Relay || st.Reason == "" || st.Hop != "" {
				t.Fatalf("status %+v", st)
			}
		})
	}
}
