package harness

import (
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/cache"
)

// Install copies a freshly built library into place by renaming, so a process
// that still has the old file mapped keeps a valid file. The installed file is
// dated now, whatever time the source carried. This is upstream's install; the
// copy, dating and atomic rename live in internal/cache.
func Install(built, dest string) error {
	return cache.Install(built, dest)
}

// InstallDated copies built to dest by renaming, dating the installed file
// when the build of crateDir that produced it began, or when Cargo.lock was
// written if that came later. This is upstream's install_dated; the copy,
// dating and atomic rename already live in internal/cache, so this is the
// harness-facing name for them.
func InstallDated(built, dest, crateDir string, started time.Time) error {
	return cache.InstallDated(built, dest, crateDir, started)
}
