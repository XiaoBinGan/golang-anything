//go:build !unix && !windows

package frontdoor

import "os"

// Platforms without a file-lock implementation still serialize mutations in
// this process through takeFrontDoorLock's mutex. The lock file is opened so
// the path and error handling stay the same everywhere.
func lockFrontDoorFile(*os.File) error { return nil }

func unlockFrontDoorFile(*os.File) error { return nil }
