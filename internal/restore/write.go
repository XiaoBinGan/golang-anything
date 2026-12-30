package restore

import (
	"os"
	"path/filepath"
)

// writeWholeFile replaces path through a temporary file in the same folder, so a reader without
// the recording lock sees the old file or the whole new one. Recovery writes recorded cases this
// way for the same reason record publishes its staged recording by rename.
func writeWholeFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, writeErr := tmp.Write(data)
	closeErr := tmp.Close()
	if writeErr == nil {
		writeErr = closeErr
	}
	if writeErr == nil {
		writeErr = os.Chmod(name, 0o644)
	}
	if writeErr == nil {
		writeErr = os.Rename(name, path)
	}
	if writeErr != nil {
		_ = os.Remove(name)
	}
	return writeErr
}
