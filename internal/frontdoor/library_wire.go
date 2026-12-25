package frontdoor

import (
	"fmt"
	"path/filepath"
)

// LibraryWireOptions is one library unit wiring. The unit id selects an entry
// from State.API; every other field records how the front door reaches that
// unit's port.
type LibraryWireOptions struct {
	// Unit is the public API unit id, such as "src/textkit". A trailing slash is
	// ignored when it is matched against State.API.
	Unit string
	// Name is the front door module/unit name. Empty uses the API unit's Module
	// name, both for a new wiring and when the name is omitted on a rewire.
	Name string
	// Crate is the unit crate. Empty preserves the existing crate on a rewire.
	Crate string
	// Path is where the front door finds the unit's port. Empty preserves the
	// existing path on a rewire.
	Path string
	// Shadow is the drop-in the original package imports in place of the unit.
	// Empty preserves the existing shadow on a rewire.
	Shadow string
	// Kept lists exports that stay in the original language. A nil slice
	// preserves the existing list on a rewire; a non-nil empty slice clears it.
	Kept []string
	// SkipGate wires the unit without running the bounded unit gate first. It
	// is meant for a crate whose gate just passed.
	SkipGate bool
}

// WireLibrary records one public API unit as a wired unit in a library front
// door. The unit must be listed in State.API, the state must describe an
// unlifted library, and a new wiring needs a crate and a port path. Rewiring a
// unit by name replaces its entry without duplicating it and preserves optional
// fields the caller leaves unset.
//
// Only the state file is written. The returned WiredUnit is the saved record;
// Unit points at the API unit's stored spelling, so trailing-slash matching
// does not change the public API entry.
func WireLibrary(frontDoor string, opts LibraryWireOptions) (WiredUnit, error) {
	dir, err := filepath.Abs(frontDoor)
	if err != nil {
		return WiredUnit{}, err
	}
	unlock, err := takeFrontDoorLock(dir)
	if err != nil {
		return WiredUnit{}, err
	}
	defer unlock()
	state, err := loadStateDir(dir)
	if err != nil {
		return WiredUnit{}, err
	}
	entry, err := wireLibraryState(dir, &state, opts)
	if err != nil {
		return WiredUnit{}, err
	}
	if err := saveStateDir(dir, state); err != nil {
		return WiredUnit{}, err
	}
	return entry, nil
}

// wireLibraryState validates and applies one library wiring to state without
// touching disk. Callers that also regenerate the crate hold the front-door
// lock and save the state once, after the generated files are written.
func wireLibraryState(dir string, state *State, opts LibraryWireOptions) (WiredUnit, error) {
	if state.Kind != AppLibrary {
		kind := state.Kind
		if kind == "" {
			kind = AppCLI
		}
		return WiredUnit{}, fmt.Errorf(
			"the front door in %s is a %s app: library wire only wires library front doors",
			dir, kind)
	}
	if state.Lifted {
		return WiredUnit{}, fmt.Errorf(
			"the front door in %s is lifted: there is no fallback left to wire around", dir)
	}

	api, err := FindAPIUnit(*state, opts.Unit)
	if err != nil {
		return WiredUnit{}, err
	}
	name := opts.Name
	if name == "" {
		name = api.Module
	}
	if name == "" {
		return WiredUnit{}, fmt.Errorf(
			"library unit %q has no module name: pass a name for the wired unit", api.Unit)
	}

	previousIndex := -1
	for i := range state.Units {
		if state.Units[i].Name == name {
			previousIndex = i
			break
		}
	}
	var previous *WiredUnit
	if previousIndex >= 0 {
		candidate := state.Units[previousIndex]
		previous = &candidate
	}

	crate := opts.Crate
	if crate == "" && previous != nil {
		crate = previous.Crate
	}
	if crate == "" {
		return WiredUnit{}, fmt.Errorf("wire library %q: name the unit crate with Crate", name)
	}
	path := opts.Path
	if path == "" && previous != nil {
		path = previous.Path
	}
	if path == "" {
		return WiredUnit{}, fmt.Errorf("wire library %q: name the port path with Path", name)
	}

	switchName := KillSwitch(crate)
	for i, other := range state.Units {
		if i == previousIndex {
			continue
		}
		if other.Crate == crate {
			continue
		}
		if other.Name == name || ident(other.Name) == ident(name) || other.Switch == switchName {
			return WiredUnit{}, fmt.Errorf(
				"%s would be wired as %q with the switch %s, which %s already has: rename one of the two units",
				crate, ident(name), switchName, other.Crate)
		}
	}
	if previous != nil && previous.Crate != crate {
		return WiredUnit{}, fmt.Errorf(
			"%s would be wired as %q with the switch %s, which %s already has: rename one of the two units",
			crate, ident(name), switchName, previous.Crate)
	}

	entry := WiredUnit{
		Name:     name,
		Crate:    crate,
		Path:     path,
		Commands: []string{},
		Switch:   switchName,
		Unit:     stringPointer(api.Unit),
	}
	if opts.Shadow != "" {
		entry.Shadow = stringPointer(opts.Shadow)
	} else if previous != nil && previous.Shadow != nil {
		entry.Shadow = stringPointer(*previous.Shadow)
	}
	if opts.Kept != nil {
		entry.Kept = append([]string{}, opts.Kept...)
	} else if previous != nil && previous.Kept != nil {
		entry.Kept = append([]string{}, previous.Kept...)
	}

	if previousIndex >= 0 {
		state.Units[previousIndex] = entry
	} else {
		state.Units = append(state.Units, entry)
	}
	return entry, nil
}

func stringPointer(text string) *string {
	value := text
	return &value
}
