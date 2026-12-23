//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd

package obligations

import (
	"os"
	"syscall"
)

// lockDecisionFile takes an exclusive advisory whole-file lock, retrying interrupted waits.
func lockDecisionFile(file *os.File) (func() error, error) {
	for {
		err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return nil, err
		}
		break
	}
	return func() error {
		for {
			err := syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
			if err == syscall.EINTR {
				continue
			}
			return err
		}
	}, nil
}
