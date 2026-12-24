//go:build unix

package process

import (
	"os"
	"os/exec"
	"syscall"
)

// configureProcessGroup puts the command in a process group of its own, as
// upstream's CommandExt::process_group(0) does, so a timeout or a leftover
// descendant holding an output pipe can be killed as one group. Other
// SysProcAttr fields the caller set are kept.
func configureProcessGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
	cmd.SysProcAttr.Pgid = 0
}

// killProcessGroup sends SIGKILL to the process group whose id is pid. The
// leader may already have been reaped while a descendant still holds the
// pipes; the group survives it, and kill(-pgid) still reaches the descendant.
func killProcessGroup(pid int) {
	if pid <= 0 {
		return
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	// If the command escaped the group, its own pid is still worth a try.
	// ESRCH means there is nothing left to kill.
	if proc, err := os.FindProcess(pid); err == nil {
		_ = proc.Signal(syscall.SIGKILL)
	}
}
