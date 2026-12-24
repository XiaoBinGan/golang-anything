//go:build unix

package effects

import (
	"os/exec"
	"syscall"
)

func configureProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func killProcessGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	killProcessGroupID(cmd.Process.Pid)
	_ = cmd.Process.Kill()
}

func killProcessGroupID(pid int) {
	if pid <= 0 {
		return
	}
	// A negative pid addresses the process group led by pid. Every shell here starts in its own
	// group, so a command that forks cannot leave a child holding the output pipes.
	if pgid, err := syscall.Getpgid(pid); err == nil && pgid > 0 {
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		return
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
}
