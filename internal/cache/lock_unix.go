//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd

package cache

import (
	"os"
	"syscall"
)

func lockFile(f *os.File) (func() error, error) {
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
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
			err := syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
			if err == syscall.EINTR {
				continue
			}
			return err
		}
	}, nil
}
