//go:build aix || darwin || dragonfly || freebsd || illumos || ios || linux || netbsd || openbsd || solaris

package frontdoor

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func configureOriginalProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func killOriginalProcessGroup(process *os.Process) error {
	if process == nil {
		return nil
	}
	groupErr := syscall.Kill(-process.Pid, syscall.SIGKILL)
	processErr := process.Kill()
	if processErr != nil && !errors.Is(processErr, os.ErrProcessDone) {
		return processErr
	}
	if groupErr != nil && !errors.Is(groupErr, syscall.ESRCH) {
		return groupErr
	}
	return nil
}
