package instance

import (
	"context"
	"net/http"
	"time"

	"github.com/linuxuser586/gcpemu/internal/netplane"
	"github.com/linuxuser586/gcpemu/internal/vmrelay"
)

// vmRelayProbeBudget bounds a VM relay probe, its cleanup included.
const vmRelayProbeBudget = 5 * time.Second

// VMRelayProbeStatus is what POST /_emu/v1/vm-relay/probe reports: the
// Control session as the probe found it, and whether a connection made
// the round trip through the VM relay's inward path (#1381).
type VMRelayProbeStatus struct {
	// Relay: the Instance runs a VM relay, and the probe ran. Reason
	// says why not otherwise.
	Relay  bool   `json:"relay"`
	Reason string `json:"reason,omitempty"`
	// Session is the Control session before the probe opened anything.
	Session vmrelay.SessionState `json:"session"`
	// Hop is where the round trip failed, with Error; "" when it did not.
	Hop   vmrelay.Hop `json:"hop,omitempty"`
	Error string      `json:"error,omitempty"`
	// RoundTrip is how long the round trip took.
	RoundTrip time.Duration `json:"roundTrip,omitempty"`
}

// probeVMRelay runs the probe on plane, the Instance's netplane or nil
// when it has none yet: an Instance without a VM relay running, a
// Containerized one included, starts none for it.
func probeVMRelay(ctx context.Context, plane *netplane.Plane) VMRelayProbeStatus {
	if plane == nil {
		return VMRelayProbeStatus{Reason: "the Instance has not connected to its container networks"}
	}
	ctx, cancel := context.WithTimeout(ctx, vmRelayProbeBudget)
	defer cancel()
	res, ok := plane.ProbeRelay(ctx)
	if !ok {
		reason := "no VM relay running"
		if d, decided := plane.RelayDecision(); decided && !d.On {
			reason = "the VM relay is " + d.String()
		}
		return VMRelayProbeStatus{Reason: reason}
	}
	st := VMRelayProbeStatus{Relay: true, Session: res.Before, Hop: res.Hop, RoundTrip: res.RoundTrip}
	if res.Err != nil {
		st.Error = res.Err.Error()
	}
	return st
}

// serveVMRelayProbe serves POST /_emu/v1/vm-relay/probe.
func (in *Instance) serveVMRelayProbe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, probeVMRelay(r.Context(), in.containers.current()))
}
