//go:build !unix && !windows

package process

import (
	"os"
	"os/exec"
)

// configureProcessGroup is a no-op on platforms without Unix process groups.
// Upstream's non-unix build has no process-group start either.
func configureProcessGroup(*exec.Cmd) {}

// killProcessGroup stops the direct process. There is no group to signal on
// these platforms.
func killProcessGroup(pid int) {
	if pid <= 0 {
		return
	}
	if proc, err := os.FindProcess(pid); err == nil {
		_ = proc.Kill()
	}
}
