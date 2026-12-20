//go:build !aix && !darwin && !dragonfly && !freebsd && !illumos && !ios && !linux && !netbsd && !openbsd && !solaris

package app

import (
	"os"
	"os/exec"
)

func configureHTTPReplayProcess(*exec.Cmd) {}

func killHTTPReplayProcess(process *os.Process) {
	if process != nil {
		_ = process.Kill()
	}
}
