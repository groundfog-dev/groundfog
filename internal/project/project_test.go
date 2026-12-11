package project

import "testing"

// TestNumberIsStable pins derived project numbers. They are part of every
// Instance's saved state and of users' seeds and tests, so the hash input
// must not change, including the "gcpemu-project:" salt kept through the
// rename (ADR 0104).
func TestNumberIsStable(t *testing.T) {
	for id, want := range map[string]int64{
		"demo-project": 184762435740,
		"my-project":   740155652568,
	} {
		if got := Number(id); got != want {
			t.Errorf("Number(%q) = %d, want %d", id, got, want)
		}
	}
}
