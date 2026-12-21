// Package cache ports the size/human helpers from rust-anything's src/cache.rs.
package cache

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// UserCache returns the user's cache root on the current platform.
func UserCache() string {
	if runtime.GOOS == "windows" {
		if v := os.Getenv("LOCALAPPDATA"); v != "" {
			return v
		}
	} else if runtime.GOOS == "darwin" {
		if h := os.Getenv("HOME"); h != "" {
			return filepath.Join(h, "Library", "Caches")
		}
	} else if v := os.Getenv("XDG_CACHE_HOME"); v != "" {
		return v
	}
	if h := os.Getenv("HOME"); h != "" {
		return h
	}
	return os.TempDir()
}

// SharedDir is the shared Cargo target directory.
func SharedDir() string {
	if v := os.Getenv("CARGO_TARGET_DIR"); v != "" {
		if abs, err := filepath.Abs(v); err == nil {
			return abs
		}
		return v
	}
	return filepath.Join(UserCache(), "rust-anything", "target")
}

// Size sums regular-file sizes under path.
func Size(path string) uint64 {
	var total uint64
	_ = filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			if info, err := d.Info(); err == nil {
				total += uint64(info.Size())
			}
		}
		return nil
	})
	return total
}

// Human formats bytes with decimal units chosen so a rounded value moves to the next unit.
func Human(bytes uint64) string {
	units := []string{"B", "KB", "MB", "GB", "TB", "PB", "EB"}
	value := float64(bytes)
	unit := 0
	for (unit == 0 && value >= 1023.5) || (unit > 0 && value >= 1023.95) {
		if unit == len(units)-1 {
			break
		}
		value /= 1024
		unit++
	}
	if unit == 0 {
		return fmt.Sprintf("%d B", bytes)
	}
	return fmt.Sprintf("%.1f %s", value, units[unit])
}
