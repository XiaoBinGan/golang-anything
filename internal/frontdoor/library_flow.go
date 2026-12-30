package frontdoor

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

// LibraryFrontDoorOptions is one library front-door scaffold. Check builds the
// generated crate and replays the wired units after writing it.
type LibraryFrontDoorOptions struct {
	Repo  string
	Name  string
	Out   string
	Check bool
}

// ScaffoldLibrary finds a repository's public API and writes a library front
// door crate plus its state. It never needs a CLI recording: the public API is
// the front door's surface.
func ScaffoldLibrary(opts LibraryFrontDoorOptions) (Outcome, error) {
	repo, err := filepath.Abs(opts.Repo)
	if err != nil {
		return Outcome{}, err
	}
	out := opts.Out
	if out == "" {
		out = filepath.Join(repo, AppDir)
	}
	if out, err = filepath.Abs(out); err != nil {
		return Outcome{}, err
	}
	unlock, err := takeFrontDoorLock(out)
	if err != nil {
		return Outcome{}, err
	}
	defer unlock()
	if _, err := os.Stat(filepath.Join(out, StateFile)); err == nil {
		return Outcome{}, fmt.Errorf("front door already exists in %s; remove it to scaffold again", out)
	} else if !os.IsNotExist(err) {
		return Outcome{}, err
	}

	report, err := analyze.Run(repo)
	if err != nil {
		return Outcome{}, err
	}
	api := PublicAPI(repo, report)
	if len(api) == 0 {
		return Outcome{}, fmt.Errorf(
			"read %s as a library and found no exported function or class; check that this folder is the package root",
			repo)
	}
	apiJSON := make([]json.RawMessage, 0, len(api))
	for _, unit := range api {
		raw, err := json.Marshal(unit)
		if err != nil {
			return Outcome{}, err
		}
		apiJSON = append(apiJSON, raw)
	}
	name := opts.Name
	if name == "" {
		name = filepath.Base(repo)
	}
	packageName := LibraryPackageName(name)
	state := State{
		Schema:   StateSchema,
		Name:     name,
		Commands: []string{},
		Units:    []WiredUnit{},
		Kind:     AppLibrary,
		API:      apiJSON,
	}
	written, err := WriteLibraryCrate(out, state, packageName, false)
	if err != nil {
		return Outcome{}, err
	}
	if err := saveStateDir(out, state); err != nil {
		return Outcome{}, err
	}
	written = append(written, StateFile)
	outcome := Outcome{
		Dir:     out,
		Kind:    AppLibrary,
		API:     api,
		Package: packageName,
		Files:   written,
	}
	if opts.Check {
		if _, err := BuildLibrary(out, ""); err != nil {
			return Outcome{}, err
		}
		replay, err := ReplayLibrary(out, LibraryReplayOptions{})
		if err != nil {
			return Outcome{}, err
		}
		outcome.Replay = &replay
	}
	return outcome, nil
}

// LibraryWireOutcome is the materialized wiring: the saved state entry, the
// generated crate files, and the optional build/replay result.
type LibraryWireOutcome struct {
	WiredUnit
	Files  []string              `json:"files"`
	Glue   string                `json:"glue"`
	Replay *LibraryReplayOutcome `json:"replay,omitempty"`
	// Gate is true when the unit gate ran and passed; absent when it was skipped
	// or the crate has no recorded cases to gate.
	Gate *bool `json:"gate,omitempty"`
}

// WireLibraryCrate wires one API unit and regenerates the front door's
// Cargo.toml dependency table and src/lib.rs. Unlike WireLibrary, which is the
// state-only primitive, it updates the crate on disk and, when check is true,
// builds it and replays the wired unit bindings.
func WireLibraryCrate(frontDoor string, opts LibraryWireOptions, check bool) (LibraryWireOutcome, error) {
	dir, err := libraryFrontDoorDir(frontDoor)
	if err != nil {
		return LibraryWireOutcome{}, err
	}
	unlock, err := takeFrontDoorLock(dir)
	if err != nil {
		return LibraryWireOutcome{}, err
	}
	defer unlock()
	state, err := loadStateDir(dir)
	if err != nil {
		return LibraryWireOutcome{}, err
	}
	entry, err := wireLibraryState(dir, &state, opts)
	if err != nil {
		return LibraryWireOutcome{}, err
	}
	crateDir := resolveFrontDoorPath(dir, entry.Path)
	manifest, hasManifest, err := libraryUnitInfo(crateDir)
	if err != nil {
		return LibraryWireOutcome{}, err
	}
	pythonModule := false
	if hasManifest {
		if manifest.Unit != "" {
			wiredUnit := entry.Name
			if entry.Unit != nil {
				wiredUnit = *entry.Unit
			}
			if strings.TrimRight(manifest.Unit, "/") != strings.TrimRight(wiredUnit, "/") {
				return LibraryWireOutcome{}, fmt.Errorf(
					"library unit crate %s ports %q, not %q: wire the crate for %s",
					crateDir, manifest.Unit, wiredUnit, manifest.Unit)
			}
		}
		if advice := UnsupportedShadowAdvice(crateDir, manifest); advice != "" {
			return LibraryWireOutcome{}, fmt.Errorf(
				"`app wire` cannot wire a %s library unit yet: %s", languageDisplayName(manifest.Language), advice)
		}
		pythonModule = manifest.Language == "python"
		// A bridge records the exports it deliberately kept in the original in
		// js_only. They are not pending work, so a materialized wiring takes
		// them unless the caller gave an explicit list.
		if opts.Kept == nil && len(entry.Kept) == 0 {
			if kept := libraryManifestKept(manifest); len(kept) > 0 {
				entry.Kept = kept
				for i := range state.Units {
					if state.Units[i].Name == entry.Name {
						state.Units[i].Kept = append([]string{}, kept...)
						break
					}
				}
			}
		}
	}

	apiForGate, err := FindAPIUnit(state, opts.Unit)
	if err != nil {
		return LibraryWireOutcome{}, err
	}
	if err := ValidateLibraryCrate(crateDir, entry.Crate); err != nil {
		return LibraryWireOutcome{}, err
	}
	var gate *bool
	_, casesErr := os.Stat(filepath.Join(crateDir, "cases.jsonl"))
	if hasManifest || casesErr == nil {
		exports := apiForGate.Exports
		if !hasManifest {
			// A hand-wired crate without a bridge manifest has no recorded
			// obligation ledger; its case gate still checks the cases it has.
			exports = nil
		}
		gate, err = checkLibraryUnitGate(crateDir, entry.Crate, exports, entry.Kept, opts.SkipGate)
		if err != nil {
			return LibraryWireOutcome{}, err
		}
	}
	if entry.Shadow == nil && opts.Shadow == "" {
		api := apiForGate
		crateDir := resolveFrontDoorPath(dir, entry.Path)
		if scriptFile(api.Unit) {
			if _, statErr := os.Stat(filepath.Join(crateDir, "index.cjs")); statErr == nil {
				exports := make([]string, 0, len(api.Exports))
				for _, name := range api.Exports {
					if !containsString(entry.Kept, name) {
						exports = append(exports, name)
					}
				}
				shadow, err := LibraryShadowFor(crateDir, nil, LibraryShadowOptions{
					Unit: api.Unit, Exports: exports,
				})
				if err != nil {
					return LibraryWireOutcome{}, err
				}
				if shadow != nil {
					entry.Shadow = shadow
					for i := range state.Units {
						if state.Units[i].Name == entry.Name {
							state.Units[i].Shadow = stringPointer(*shadow)
							break
						}
					}
				}
			}
		}
	}

	cargoPath := filepath.Join(dir, "Cargo.toml")
	rawCargo, err := os.ReadFile(cargoPath)
	if err != nil {
		return LibraryWireOutcome{}, fmt.Errorf(
			"a materialized library front door needs Cargo.toml in %s: %w", dir, err)
	}
	lib, err := LibRS(state, false)
	if err != nil {
		return LibraryWireOutcome{}, err
	}
	noDefaultFeatures := map[string]bool{}
	for _, unit := range state.Units {
		if cargoUnitCrateInfo(resolveFrontDoorPath(dir, unit.Path)) {
			noDefaultFeatures[unit.Crate] = true
		}
	}
	cargo := libraryCargoWithUnitDependencies(string(rawCargo), state.Units, noDefaultFeatures)
	if err := writeFileAtomic(cargoPath, []byte(cargo)); err != nil {
		return LibraryWireOutcome{}, err
	}
	libPath := filepath.Join(dir, "src", "lib.rs")
	if err := os.MkdirAll(filepath.Dir(libPath), 0o755); err != nil {
		return LibraryWireOutcome{}, err
	}
	if err := writeFileAtomic(libPath, []byte(lib)); err != nil {
		return LibraryWireOutcome{}, err
	}
	if pythonModule {
		if err := AllowPythonSymbols(dir); err != nil {
			return LibraryWireOutcome{}, err
		}
	}
	if err := saveStateDir(dir, state); err != nil {
		return LibraryWireOutcome{}, err
	}
	outcome := LibraryWireOutcome{
		WiredUnit: entry,
		Files:     []string{"Cargo.toml", "src/lib.rs"},
		Glue:      libPath,
		Gate:      gate,
	}
	if check {
		if _, err := BuildLibrary(dir, ""); err != nil {
			return LibraryWireOutcome{}, err
		}
		replay, err := ReplayLibrary(dir, LibraryReplayOptions{})
		if err != nil {
			return LibraryWireOutcome{}, err
		}
		outcome.Replay = &replay
	}
	return outcome, nil
}

// LibraryBuildOutcome names the library crate cargo built and its target folder.
type LibraryBuildOutcome struct {
	Dir     string `json:"dir"`
	Package string `json:"package"`
	Target  string `json:"target"`
}

// BuildLibrary runs cargo build for a generated library front door. An empty
// targetDir uses <front door>/target, as the upstream library check does.
func BuildLibrary(frontDoor, targetDir string) (LibraryBuildOutcome, error) {
	dir, err := libraryFrontDoorDir(frontDoor)
	if err != nil {
		return LibraryBuildOutcome{}, err
	}
	state, err := loadStateDir(dir)
	if err != nil {
		return LibraryBuildOutcome{}, err
	}
	if state.Kind != AppLibrary {
		return LibraryBuildOutcome{}, fmt.Errorf(
			"build library: state kind is %q, want %q", state.Kind, AppLibrary)
	}
	if targetDir == "" {
		targetDir = filepath.Join(dir, "target")
	}
	if targetDir, err = filepath.Abs(targetDir); err != nil {
		return LibraryBuildOutcome{}, err
	}
	if err := CargoBuildLib(dir, targetDir); err != nil {
		return LibraryBuildOutcome{}, err
	}
	return LibraryBuildOutcome{
		Dir:     dir,
		Package: LibraryPackageName(state.Name),
		Target:  targetDir,
	}, nil
}

// libraryFrontDoorDir accepts either a front door folder or its repository
// root. Existing front-door commands take the folder; accepting the repository
// too keeps library build/replay aligned with `app replay <repo>`.
func libraryFrontDoorDir(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(filepath.Join(abs, StateFile)); err == nil {
		return abs, nil
	}
	nested := filepath.Join(abs, AppDir)
	if _, err := os.Stat(filepath.Join(nested, StateFile)); err == nil {
		return nested, nil
	}
	return abs, nil
}

func resolveFrontDoorPath(dir, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Clean(filepath.Join(dir, filepath.FromSlash(path)))
}

// libraryCargoWithDependencies rewrites only the entries for wired units in
// the [dependencies] section. Other dependencies, comments and sections stay
// as the person wrote them.
func libraryCargoWithDependencies(raw string, units []WiredUnit) string {
	return libraryCargoWithUnitDependencies(raw, units, nil)
}

// libraryCargoWithUnitDependencies is libraryCargoWithDependencies with the
// crates that must disable default features. Unit crates carrying a Python
// module or a global allocator each define the same native entry point, so the
// front door links them with default-features = false.
func libraryCargoWithUnitDependencies(raw string, units []WiredUnit, noDefaultFeatures map[string]bool) string {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	start := -1
	for i, line := range lines {
		if strings.TrimSpace(line) == "[dependencies]" {
			start = i
			break
		}
	}
	crates := map[string]bool{}
	deps := make([]string, 0, len(units))
	for _, unit := range units {
		if crates[unit.Crate] {
			continue
		}
		crates[unit.Crate] = true
		dependency := fmt.Sprintf("%s = { path = %s", tomlString(unit.Crate), tomlString(unit.Path))
		if noDefaultFeatures[unit.Crate] {
			dependency += ", default-features = false"
		}
		deps = append(deps, dependency+" }")
	}
	if start < 0 {
		if len(deps) == 0 {
			return raw
		}
		text := strings.TrimRight(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
		if text != "" {
			text += "\n\n"
		}
		return text + "[dependencies]\n" + strings.Join(deps, "\n") + "\n"
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "[") {
			end = i
			break
		}
	}
	kept := make([]string, 0, end-start-1)
	for _, line := range lines[start+1 : end] {
		key, ok := cargoDependencyKey(line)
		if ok && crates[key] {
			continue
		}
		kept = append(kept, line)
	}
	result := make([]string, 0, len(lines)+len(deps))
	result = append(result, lines[:start+1]...)
	result = append(result, deps...)
	result = append(result, kept...)
	result = append(result, lines[end:]...)
	return strings.Join(result, "\n")
}

func cargoDependencyKey(line string) (string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return "", false
	}
	at := strings.IndexByte(trimmed, '=')
	if at < 0 {
		return "", false
	}
	key := strings.TrimSpace(trimmed[:at])
	if len(key) >= 2 && key[0] == '"' && key[len(key)-1] == '"' {
		var decoded string
		if err := json.Unmarshal([]byte(key), &decoded); err == nil {
			key = decoded
		}
	}
	return key, key != ""
}

func writeFileAtomic(path string, content []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(name)
		}
	}()
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, 0o644); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	ok = true
	return nil
}
