package frontdoor

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/XiaoBinGan/golang-anything/internal/shadow"
)

// LibraryShadowOptions names the unit and exports an unwrapped library
// shadow covers. They are unused when the wiring already has a shadow.
type LibraryShadowOptions struct {
	// Unit is the original unit path the generated shadow imports.
	Unit string
	// Exports are the function names the shadow wraps.
	Exports []string
}

// LibraryShadowFor returns the shadow drop-in for a wired library crate. A
// previous shadow is kept even when its file is absent, so rewiring does not
// move the original package's import. Without one, it writes shadow.cjs once;
// an existing shadow.cjs is kept untouched and reported as nil, matching
// upstream's shadow_for.
func LibraryShadowFor(crateDir string, previous *string, opts LibraryShadowOptions) (*string, error) {
	if previous != nil {
		kept := *previous
		return &kept, nil
	}
	dir, err := filepath.Abs(crateDir)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "shadow.cjs")
	if _, err := os.Stat(path); err == nil {
		// A drop-in already exists. It belongs to the original package until an
		// explicit rewrite; wiring must not replace it.
		return nil, nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	written, err := shadow.RunNew(shadow.Options{
		CrateDir: dir,
		Unit:     opts.Unit,
		Exports:  append([]string(nil), opts.Exports...),
	})
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil, nil
		}
		return nil, err
	}
	return &written, nil
}
