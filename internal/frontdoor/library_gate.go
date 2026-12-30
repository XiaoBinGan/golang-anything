package frontdoor

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/diff"
)

// LibraryUnitGate runs the bounded checks `front-door wire` needs before it
// hands a library API to a unit: the unit's recorded cases must match and every
// export of the public API unit must have at least one case, unless the wiring
// deliberately kept that export in the original language. Crates with no
// recorded cases remain valid state-only fixtures, so callers that wire by hand
// keep working.
//
// It returns whether the gate actually ran and the names of the checks that
// failed. A build or driver failure is a gate failure too, not a crash.
func LibraryUnitGate(crateDir string, exports, kept []string) (ran bool, failed []string, err error) {
	if _, statErr := os.Stat(filepath.Join(crateDir, "cases.jsonl")); statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return false, nil, nil
		}
		return false, nil, statErr
	}
	outcome, diffErr := diff.Run(diff.Options{CrateDir: crateDir})
	if diffErr != nil {
		return true, []string{"cases"}, fmt.Errorf("running the unit's diff: %w", diffErr)
	}
	keptSet := map[string]bool{}
	for _, name := range kept {
		keptSet[name] = true
	}
	// outcome.Passed is the diff package's pass verdict: every case matched or
	// was listed in known-failures.txt, with no missing export and no listed
	// known failure that now passes. Accepting listed known failures keeps the
	// library gate aligned with `diff` and `gate` instead of demanding an
	// exact match that those commands no longer require.
	if !outcome.Passed() {
		failed = append(failed, "cases")
	}
	untested := []string{}
	for _, name := range exports {
		if keptSet[name] {
			continue
		}
		if outcome.PerFn[name] == 0 {
			untested = append(untested, name)
		}
	}
	if len(untested) > 0 {
		sort.Strings(untested)
		failed = append(failed, "obligations: no recorded case for "+strings.Join(untested, ", "))
	}
	return true, failed, nil
}

// checkLibraryUnitGate is the refusal the materialized library wire uses. A
// skip keeps the old behavior, and an empty/absent cases file does not gate.
func checkLibraryUnitGate(crateDir, crateName string, exports, kept []string, skip bool) (*bool, error) {
	if skip {
		return nil, nil
	}
	ran, failed, err := LibraryUnitGate(crateDir, exports, kept)
	if err != nil {
		return nil, fmt.Errorf("%s does not pass gate: %w", crateName, err)
	}
	if len(failed) > 0 {
		return nil, fmt.Errorf(
			"%s does not pass gate (%s): run `golang-anything gate %s` and fix it before wiring",
			crateName, strings.Join(failed, ", "), crateDir)
	}
	if !ran {
		return nil, nil
	}
	passed := true
	return &passed, nil
}

// ValidateLibraryCrate checks a bridged unit crate that carries a Cargo.toml:
// its package name must be the crate the front door depends on. A folder with
// no manifest stays valid for the state-only wiring path.
func ValidateLibraryCrate(crateDir, crate string) error {
	raw, err := os.ReadFile(filepath.Join(crateDir, "Cargo.toml"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	name := ""
	inPackage := false
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			header := trimmed
			if end := strings.IndexByte(header, ']'); end >= 0 {
				header = strings.TrimSpace(header[:end+1])
			}
			inPackage = header == "[package]"
			continue
		}
		if !inPackage {
			continue
		}
		key, ok := cargoDependencyKey(trimmed)
		if ok && key == "name" {
			value := strings.TrimSpace(strings.TrimPrefix(trimmed, "name"))
			value = strings.TrimSpace(strings.TrimPrefix(value, "="))
			name = strings.Trim(value, `"'`)
			break
		}
	}
	if name == "" {
		return fmt.Errorf("library unit crate %s has no package name in Cargo.toml", crateDir)
	}
	if crate != "" && name != crate {
		return fmt.Errorf(
			"library unit crate %s is package %q, not %q: name the Cargo.toml package in Crate",
			crateDir, name, crate)
	}
	return nil
}
