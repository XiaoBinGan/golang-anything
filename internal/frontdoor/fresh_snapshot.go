package frontdoor

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/XiaoBinGan/golang-anything/internal/app"
)

// httpFreshDir is the snapshot of the recording's --fresh paths inside the
// generated front door. The recorded snapshot lives at <cases>/http/files.
const httpFreshDir = "fresh"

// copyFreshSnapshot copies a recorded HTTP fresh snapshot into the generated
// front door. Symlinks and special files are left out, as in upstream's
// snapshot copy, and the destination is replaced only after every entry copied.
func copyFreshSnapshot(from, to string) ([]string, error) {
	from, err := filepath.Abs(from)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(from)
	if err != nil {
		return nil, fmt.Errorf("fresh snapshot %s: %w", from, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("fresh snapshot %s is not a directory", from)
	}
	if err := os.RemoveAll(to); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(to, 0o755); err != nil {
		return nil, err
	}
	var copied []string
	err = filepath.WalkDir(from, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		destination := filepath.Join(to, rel)
		if entry.IsDir() {
			return os.MkdirAll(destination, 0o755)
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(destination, raw, info.Mode().Perm()); err != nil {
			return err
		}
		copied = append(copied, filepath.ToSlash(filepath.Join(httpFreshDir, rel)))
		return nil
	})
	if err != nil {
		_ = os.RemoveAll(to)
		return nil, err
	}
	return copied, nil
}

// httpFreshSnapshotPath is where an HTTP recording keeps the files its
// --fresh paths copied from the repository.
func httpFreshSnapshotPath(repo string) string {
	return filepath.Join(app.CasesDir(repo), app.HTTPDir, "files")
}
