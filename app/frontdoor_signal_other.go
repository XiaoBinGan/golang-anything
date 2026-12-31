//go:build !aix && !darwin && !dragonfly && !freebsd && !illumos && !ios && !linux && !netbsd && !openbsd && !solaris

package app

import "os"

func frontDoorServeSignals() []os.Signal {
	return []os.Signal{os.Interrupt}
}
