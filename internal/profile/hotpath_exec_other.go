//go:build !aix && !darwin && !dragonfly && !freebsd && !illumos && !ios && !linux && !netbsd && !openbsd && !solaris

package profile

import (
	"os/exec"
	"time"
)

// hotpathPrepareCommand keeps the default CommandContext kill on platforms without process
// groups and bounds how long Wait may hold pipes open after it.
func hotpathPrepareCommand(cmd *exec.Cmd) {
	cmd.WaitDelay = 2 * time.Second
}
