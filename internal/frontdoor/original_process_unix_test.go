//go:build aix || darwin || dragonfly || freebsd || illumos || ios || linux || netbsd || openbsd || solaris

package frontdoor

import (
	"errors"
	"syscall"
	"testing"
	"time"
)

func waitForTestProcessGone(t *testing.T, pid int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("process %d is still present (kill(0) = %v)", pid, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
