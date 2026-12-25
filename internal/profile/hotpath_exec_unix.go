//go:build aix || darwin || dragonfly || freebsd || illumos || ios || linux || netbsd || openbsd || solaris

package profile

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// hotpathPrepareCommand puts cargo and the replay in their own process group. Cancelling the
// context then kills the group, not only its shell parent, so a compiler or replay child cannot
// keep the pipes open or keep running after the command is abandoned.
func hotpathPrepareCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return os.ErrProcessDone
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = 2 * time.Second
}
