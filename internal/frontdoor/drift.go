package frontdoor

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Drift reports whether a built front door is older than any generated source file.
type DriftReport struct {
	Dir     string    `json:"dir"`
	Binary  string    `json:"binary"`
	Stale   bool      `json:"stale"`
	Reason  string    `json:"reason"`
	BuiltAt time.Time `json:"built_at,omitempty"`
}

// Drift compares the binary's mtime with the generated source files. An absent binary is stale.
// A library has no front-door binary to drift, so it is refused like upstream's `app drift`.
func Drift(dir, binary string) (DriftReport, error) {
	if resolved, err := libraryFrontDoorDir(dir); err == nil {
		state, hasState, stateErr := loadOptionalState(resolved)
		if stateErr != nil {
			return DriftReport{}, stateErr
		}
		if hasState && state.Kind == AppLibrary {
			return DriftReport{}, fmt.Errorf(
				"%s is a library: `golang-anything app drift` checks CLIs and servers; use `golang-anything map --check` to find units whose original changed",
				state.Name)
		}
	}
	if binary == "" {
		binary = filepath.Join(dir, "go-app")
	}
	d := DriftReport{Dir: dir, Binary: binary}
	bi, err := os.Stat(binary)
	if err != nil {
		d.Stale = true
		d.Reason = "binary is missing"
		return d, nil
	}
	d.BuiltAt = bi.ModTime()
	latest := time.Time{}
	latestName := ""
	for _, name := range []string{"main.go", "commands.go", "hooks.go", "go.mod"} {
		it, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		if it.ModTime().After(latest) {
			latest, latestName = it.ModTime(), name
		}
	}
	if latest.After(bi.ModTime()) {
		d.Stale = true
		d.Reason = fmt.Sprintf("%s is newer than the binary", latestName)
		return d, nil
	}
	d.Reason = "binary is current"
	return d, nil
}
