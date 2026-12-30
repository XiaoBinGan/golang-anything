package record

import (
	"os"
	"path/filepath"
)

// writeWholeFile replaces path through a temporary file in the same folder, so a reader sees the
// previous recording or the new one, never a cut or half-written file. Post-recording rewrites
// (the generated-case limit and recorded-from.json) use it as the staged cases publication does.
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
