//go:build unix

package runtime

import "golang.org/x/sys/unix"

// HostFreeBytes is the space available to the emulator on the host file
// system that holds path.
func HostFreeBytes(path string) (int64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil // Bsize is int64 on Linux, uint32 on macOS
}
