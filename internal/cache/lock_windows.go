//go:build windows

package cache

import (
	"os"
	"syscall"
	"unsafe"
)

var (
	kernel32       = syscall.NewLazyDLL("kernel32.dll")
	procLockFileEx = kernel32.NewProc("LockFileEx")
	procUnlockFile = kernel32.NewProc("UnlockFileEx")
)

const lockfileExclusiveLock = 0x00000002

func lockFile(f *os.File) (func() error, error) {
	var overlapped syscall.Overlapped
	ok, _, errno := procLockFileEx.Call(f.Fd(), lockfileExclusiveLock, 0, 1, 0, uintptr(unsafe.Pointer(&overlapped)))
	if ok == 0 {
		if errno != nil {
			return nil, errno
		}
		return nil, syscall.EINVAL
	}
	return func() error {
		ok, _, errno := procUnlockFile.Call(f.Fd(), 0, 1, 0, uintptr(unsafe.Pointer(&overlapped)))
		if ok == 0 {
			if errno != nil {
				return errno
			}
			return syscall.EINVAL
		}
		return nil
	}, nil
}
