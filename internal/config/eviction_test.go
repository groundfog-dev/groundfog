package config

import (
	"slices"
	"testing"
)

// A node's kubelet evicts at half the image-GC floor, as an exact size, so
// the floor always acts first; it releases DiskPressure 1 GiB past that
// (#1379, ADR 0073).
func TestGKEEvictionArgs(t *testing.T) {
	reclaim := "--kubelet-arg=eviction-minimum-reclaim=nodefs.available=1Gi,imagefs.available=1Gi"
	for _, tc := range []struct {
		name  string
		floor int64
		hard  string
	}{
		{"default floor", 10 << 30, "--kubelet-arg=eviction-hard=memory.available<100Mi,nodefs.available<5Gi,imagefs.available<5Gi"},
		{"floor off", 0, "--kubelet-arg=eviction-hard=memory.available<100Mi,nodefs.available<5Gi,imagefs.available<5Gi"},
		{"odd MiB", 3 << 20, "--kubelet-arg=eviction-hard=memory.available<100Mi,nodefs.available<1536Ki,imagefs.available<1536Ki"},
		{"odd bytes", 1001, "--kubelet-arg=eviction-hard=memory.available<100Mi,nodefs.available<500,imagefs.available<500"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := GKEEvictionArgs(tc.floor)
			if want := []string{tc.hard, reclaim}; !slices.Equal(got, want) {
				t.Errorf("GKEEvictionArgs(%d) = %q; want %q", tc.floor, got, want)
			}
		})
	}
}
