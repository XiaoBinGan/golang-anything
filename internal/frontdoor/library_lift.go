package frontdoor

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// canLiftLibrary reports whether every public API export is answered outside
// the original language. wired and total count exports, not units, so a unit
// that kept some exports is still only partly wired.
func canLiftLibrary(state State) (bool, int, int, error) {
	pending, err := PendingLibraryExports(state)
	if err != nil {
		return false, 0, 0, err
	}
	api, err := state.APIUnits()
	if err != nil {
		return false, 0, 0, err
	}
	total := 0
	for _, unit := range api {
		total += len(unit.Exports)
	}
	wired := total - len(pending)
	if wired < 0 {
		wired = 0
	}
	return total > 0 && len(pending) == 0, wired, total, nil
}

// liftLibrary drops the original package's fallback from a library front door.
// Every public export must already be wired and no export may still be kept in
// the original language. src/lib.rs is rewritten as a plain Rust library and the
// state records the lift; a later call is an idempotent success.
func liftLibrary(dir string, state State) (string, error) {
	libPath := filepath.Join(dir, "src", "lib.rs")
	if state.Lifted {
		if _, err := os.Stat(libPath); err != nil {
			return "", fmt.Errorf("the library in %s is lifted but %s is missing: %w", dir, libPath, err)
		}
		return libPath, nil
	}
	pending, err := PendingLibraryExports(state)
	if err != nil {
		return "", err
	}
	if len(pending) > 0 {
		return "", fmt.Errorf(
			"cannot lift the library in %s: %d public exports are still only in the original: %s",
			dir, len(pending), strings.Join(pending, ", "))
	}
	api, err := state.APIUnits()
	if err != nil {
		return "", err
	}
	total := 0
	for _, unit := range api {
		total += len(unit.Exports)
	}
	if total == 0 {
		return "", errors.New("no public API exports to lift in " + dir)
	}
	if _, err := os.Stat(filepath.Join(dir, "Cargo.toml")); err != nil {
		return "", fmt.Errorf("the library front door in %s needs Cargo.toml: %w", dir, err)
	}
	lib, err := LibRS(state, true)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(libPath), 0o755); err != nil {
		return "", err
	}
	if err := writeFileAtomic(libPath, []byte(lib)); err != nil {
		return "", err
	}
	state.Lifted = true
	if err := saveStateDir(dir, state); err != nil {
		return "", err
	}
	return libPath, nil
}
