//go:build windows

package frontdoor

import (
	"os"
	"os/exec"
	"strconv"
)

func configureOriginalProcessGroup(*exec.Cmd) {}

func killOriginalProcessGroup(process *os.Process) error {
	if process == nil {
		return nil
	}
	// taskkill /T reaches descendants that the original spawned. If it is
	// unavailable, killing the original still stops the direct process.
	if err := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(process.Pid)).Run(); err != nil {
		return process.Kill()
	}
	return nil
}
