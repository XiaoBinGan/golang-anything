package frontdoor

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/app"
	"github.com/XiaoBinGan/golang-anything/internal/obligations"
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
		message := fmt.Sprintf(
			"cannot lift the library in %s: %d public exports are still only in the original: %s",
			dir, len(pending), strings.Join(pending, ", "))
		if len(state.Units) == 0 {
			repo := dir
			if filepath.Base(filepath.Clean(dir)) == AppDir {
				repo = filepath.Dir(filepath.Clean(dir))
			}
			message += fmt.Sprintf(
				"; no unit is wired yet: run `golang-anything app wire %s <unit crate>` first",
				app.CLIPath(repo))
		}
		return "", errors.New(message)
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
	if err := validateLibraryLift(dir, state); err != nil {
		return "", err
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

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// validateLibraryLift is the fallback gate before the library front door drops
// the original: every actual unit crate keeps its Cargo package, passes its
// recorded cases, and the front door builds and replays with no public export
// still answered by the original. Repositories with recorded cases also have
// to pass their obligation standing. Legacy hand-wired states whose unit
// folders carry no crate are left to the export accounting above.
func validateLibraryLift(dir string, state State) error {
	api, err := state.APIUnits()
	if err != nil {
		return err
	}
	byUnit := map[string]APIUnit{}
	for _, entry := range api {
		byUnit[strings.TrimRight(entry.Unit, "/")] = entry
	}
	buildable := false
	for _, unit := range state.Units {
		if unit.Unit == nil {
			continue
		}
		crateDir := resolveFrontDoorPath(dir, unit.Path)
		cargoPath := filepath.Join(crateDir, "Cargo.toml")
		if _, statErr := os.Stat(cargoPath); statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				continue
			}
			return statErr
		}
		buildable = true
		if err := ValidateLibraryCrate(crateDir, unit.Crate); err != nil {
			return fmt.Errorf("cannot lift the library in %s: %w", dir, err)
		}
		entry, ok := byUnit[strings.TrimRight(*unit.Unit, "/")]
		exports := []string(nil)
		if ok && fileExists(filepath.Join(crateDir, "golang-anything.json")) {
			exports = entry.Exports
		}
		if _, err := checkLibraryUnitGate(crateDir, unit.Crate, exports, unit.Kept, false); err != nil {
			return fmt.Errorf("cannot lift the library in %s: %w", dir, err)
		}
	}
	if buildable {
		if _, err := BuildLibrary(dir, ""); err != nil {
			return fmt.Errorf("cannot lift the library in %s: the front door does not build: %w", dir, err)
		}
		replay, err := ReplayLibrary(dir, LibraryReplayOptions{})
		if err != nil {
			return fmt.Errorf("cannot lift the library in %s: %w", dir, err)
		}
		if len(replay.Failures) > 0 || replay.Passed != replay.Total {
			return fmt.Errorf(
				"cannot lift the library in %s: %d of %d cases fail against the front door (see %s)",
				dir, replay.Total-replay.Passed, replay.Total, replay.Report)
		}
		if replay.Fallback == nil || replay.Fallback.Cases > 0 {
			names := []string{}
			if replay.Fallback != nil {
				names = replay.Fallback.Names
			}
			return fmt.Errorf(
				"cannot lift the library in %s: %d public exports are still only in the original: %s",
				dir, len(names), strings.Join(names, ", "))
		}
	}
	repo := dir
	if filepath.Base(filepath.Clean(dir)) == AppDir {
		repo = filepath.Dir(filepath.Clean(dir))
	}
	if _, err := os.Stat(filepath.Join(app.CasesDir(repo), "cases.json")); err == nil {
		standing, err := obligations.StandingFor(repo)
		if err != nil {
			return fmt.Errorf("cannot lift the library in %s: the obligations could not be checked: %w", dir, err)
		}
		if standing.Blocks() {
			return fmt.Errorf(
				"cannot lift the library in %s: obligations still block the lift (%d): run `golang-anything obligations %s --check` and resolve them before lifting",
				dir, standing.BlockingCount(), repo)
		}
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
