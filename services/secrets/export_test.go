package secrets

import "groundfog.dev/internal/emu"

// HoldSweep blocks sweeps until release is called, as a sweep in flight
// does (exported to the external tests).
func HoldSweep(svc emu.Service) (release func()) {
	s := svc.(*Service)
	s.sweepMu.Lock()
	return s.sweepMu.Unlock
}
