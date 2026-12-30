package gke

import (
	"fmt"
	"os"
	"syscall"
)

// writeOnce writes b to f in one write(2): the kernel takes an AppArmor
// policy only whole, and os.File.Write would write a short write's rest
// as a second, corrupt policy.
func writeOnce(f *os.File, b []byte) error {
	rc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var n int
	var werr error
	if err := rc.Write(func(fd uintptr) bool {
		n, werr = syscall.Write(int(fd), b)
		return werr != syscall.EAGAIN
	}); err != nil {
		return err
	}
	if werr != nil {
		return os.NewSyscallError("write", werr)
	}
	if n != len(b) {
		return fmt.Errorf("wrote %d of %d bytes", n, len(b))
	}
	return nil
}
