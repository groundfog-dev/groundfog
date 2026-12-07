//go:build windows

package runtime

import "golang.org/x/sys/windows"

// HostFreeBytes is the space available to the emulator on the host file
// system that holds path.
func HostFreeBytes(path string) (int64, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var avail, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(p, &avail, &total, &free); err != nil {
		return 0, err
	}
	return int64(avail), nil
}
