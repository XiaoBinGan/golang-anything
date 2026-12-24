//go:build windows

package process

import (
	"os"
	"os/exec"
	"strconv"
)

// configureProcessGroup is a no-op on Windows. Upstream has no portable
// process-group flag there; killProcessGroup uses taskkill /T instead.
func configureProcessGroup(*exec.Cmd) {}

// killProcessGroup stops pid and its descendants with taskkill /T /F. When
// taskkill is unavailable, killing the direct process is the best left.
func killProcessGroup(pid int) {
	if pid <= 0 {
		return
	}
	if err := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid)).Run(); err != nil {
		if proc, findErr := os.FindProcess(pid); findErr == nil {
			_ = proc.Kill()
		}
	}
}
