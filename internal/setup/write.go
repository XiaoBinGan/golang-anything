package setup

import (
	"fmt"
	"os"
	"path/filepath"
)

// backupFile copies an existing settings file to <name>.golang-anything.bak before setup changes
// it. A backup from the first change is kept, so later setup or remove runs do not overwrite the
// file the user had before setup touched it.
func backupFile(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", fmt.Errorf("backing up %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return "", nil
	}
	copyPath := path + ".golang-anything.bak"
	if _, err := os.Stat(copyPath); err == nil {
		return copyPath, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("backing up %s: %w", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(copyPath), 0o755); err != nil {
		return "", fmt.Errorf("backing up %s: %w", path, err)
	}
	if err := os.WriteFile(copyPath, raw, info.Mode().Perm()); err != nil {
		return "", fmt.Errorf("backing up %s: %w", path, err)
	}
	return copyPath, nil
}

// writeTarget resolves symlinks at path, including a link whose target does not exist yet, so a
// dotfiles link stays a link when setup creates or updates its target.
func writeTarget(path string) (string, error) {
	current := filepath.Clean(path)
	for links := 0; links < 40; links++ {
		info, err := os.Lstat(current)
		if err != nil {
			if os.IsNotExist(err) {
				break
			}
			return "", err
		}
		if info.Mode()&os.ModeSymlink == 0 {
			break
		}
		target, err := os.Readlink(current)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(current), target)
		}
		current = filepath.Clean(target)
		if links == 39 {
			return "", fmt.Errorf("too many symlinks resolving %s", path)
		}
	}
	// Resolve symlinked parent directories too, while leaving the final component as a new file.
	if parent, err := filepath.EvalSymlinks(filepath.Dir(current)); err == nil {
		current = filepath.Join(parent, filepath.Base(current))
	}
	return current, nil
}

// writeFileAtomically replaces path through a temporary file in the same directory. An existing
// file keeps its permissions; a new settings or skill file starts private (0600).
func writeFileAtomically(path string, data []byte) error {
	target, err := writeTarget(path)
	if err != nil {
		return fmt.Errorf("resolving %s: %w", path, err)
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	mode := os.FileMode(0o600)
	if info, err := os.Stat(target); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", path)
		}
		mode = info.Mode().Perm()
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("reading %s: %w", path, err)
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(target)+".golang-anything.*.tmp")
	if err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return fmt.Errorf("replacing %s: %w", path, err)
	}
	cleanup = false
	return nil
}
