//go:build !aix && !darwin && !dragonfly && !freebsd && !illumos && !ios && !linux && !netbsd && !openbsd && !solaris && !windows

package frontdoor

import (
	"errors"
	"os"
	"os/exec"
)

func configureOriginalProcessGroup(*exec.Cmd) {}

func killOriginalProcessGroup(process *os.Process) error {
	if process == nil {
		return nil
	}
	err := process.Kill()
	if err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	return nil
}
