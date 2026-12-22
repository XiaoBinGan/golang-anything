//go:build !aix && !darwin && !dragonfly && !freebsd && !illumos && !ios && !linux && !netbsd && !openbsd && !solaris

package frontdoor

import (
	"testing"
	"time"
)

// These platforms have no portable signal-zero probe. The tests still check
// that the listening port closes after Stop.
func waitForTestProcessGone(*testing.T, int, time.Duration) {}
