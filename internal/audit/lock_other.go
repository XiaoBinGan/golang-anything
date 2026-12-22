//go:build !unix

package audit

import "os"

// Platforms without flock rely on the append-mode write being one small line.
func lockFileHandle(*os.File) error { return nil }

func unlockFileHandle(*os.File) {}
