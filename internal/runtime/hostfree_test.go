package runtime

import "testing"

// HostFreeBytes reads a real directory's file system.
func TestHostFreeBytes(t *testing.T) {
	n, err := HostFreeBytes(t.TempDir())
	if err != nil || n <= 0 {
		t.Errorf("HostFreeBytes = %d, %v; want some free space", n, err)
	}
	if _, err := HostFreeBytes(t.TempDir() + "/missing"); err == nil {
		t.Error("HostFreeBytes of a missing path succeeded")
	}
}
