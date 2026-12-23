//go:build windows

package frontdoor

import (
	"os"
	"syscall"
	"unsafe"
)

const lockFileExclusiveLock = 0x00000002

var (
	kernel32       = syscall.NewLazyDLL("kernel32.dll")
	procLockFileEx = kernel32.NewProc("LockFileEx")
	procUnlockFile = kernel32.NewProc("UnlockFileEx")
)

func lockFrontDoorFile(file *os.File) error {
	var overlapped syscall.Overlapped
	ok, _, err := procLockFileEx.Call(
		file.Fd(),
		uintptr(lockFileExclusiveLock),
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&overlapped)),
	)
	if ok == 0 {
		return err
	}
	return nil
}

func unlockFrontDoorFile(file *os.File) error {
	var overlapped syscall.Overlapped
	ok, _, err := procUnlockFile.Call(
		file.Fd(),
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&overlapped)),
	)
	if ok == 0 {
		return err
	}
	return nil
}
