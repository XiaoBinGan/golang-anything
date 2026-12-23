//go:build windows

package obligations

import (
	"os"
	"syscall"
	"unsafe"
)

var (
	decisionKernel32       = syscall.NewLazyDLL("kernel32.dll")
	decisionProcLockFileEx = decisionKernel32.NewProc("LockFileEx")
	decisionProcUnlockFile = decisionKernel32.NewProc("UnlockFileEx")
)

const decisionLockfileExclusiveLock = 0x00000002

// lockDecisionFile takes an exclusive lock on the first byte, matching cache's Windows lock.
func lockDecisionFile(file *os.File) (func() error, error) {
	var overlapped syscall.Overlapped
	ok, _, errno := decisionProcLockFileEx.Call(
		file.Fd(), decisionLockfileExclusiveLock, 0, 1, 0, uintptr(unsafe.Pointer(&overlapped)))
	if ok == 0 {
		if errno != nil {
			return nil, errno
		}
		return nil, syscall.EINVAL
	}
	return func() error {
		ok, _, errno := decisionProcUnlockFile.Call(
			file.Fd(), 0, 1, 0, uintptr(unsafe.Pointer(&overlapped)))
		if ok == 0 {
			if errno != nil {
				return errno
			}
			return syscall.EINVAL
		}
		return nil
	}, nil
}
