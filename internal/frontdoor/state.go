package frontdoor

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/app"
)

const (
	// AppDir is upstream's APP_DIR: the front door lives under this directory in
	// the repository. The Go port keeps its existing spelling, Dir.
	AppDir = Dir
	// StateFile is the front door's state inside AppDir. It records the commands
	// the front door routes, the units wired to them and the app's kind.
	StateFile = "golang-anything.json"
	// StateSchema identifies the state document written by frontdoor.
	StateSchema = "golang-anything/front-door@1"
	// KillSwitchPrefix starts the environment variable that sends one unit back
	// to the original program.
	KillSwitchPrefix = "GOLANG_ANYTHING_UNIT_"
)

// AppKind says which shape of application a front door owns.
type AppKind string

const (
	// AppCLI is a command-line program: commands are routed to units.
	AppCLI AppKind = "cli"
	// AppHTTP is a server: recorded routes are routed to units.
	AppHTTP AppKind = "http"
	// AppLibrary is a library: the public API decides which units are wired.
	AppLibrary AppKind = "library"
)

// IsCLI reports whether the app is a command-line program. The empty value is
// treated as cli, matching the Go default value for upstream's Default enum.
func (k AppKind) IsCLI() bool {
	return k == "" || k == AppCLI
}

func validAppKind(kind AppKind) bool {
	return kind == AppCLI || kind == AppHTTP || kind == AppLibrary
}

// UnmarshalJSON accepts only the three serde variants of upstream's AppKind.
func (k *AppKind) UnmarshalJSON(data []byte) error {
	if isJSONNull(data) {
		return errors.New("app kind must not be null")
	}
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return fmt.Errorf("app kind must be a string: %w", err)
	}
	kind := AppKind(text)
	if !validAppKind(kind) {
		return fmt.Errorf("unknown app kind %q: use `cli`, `http` or `library`", text)
	}
	*k = kind
	return nil
}

// MarshalJSON writes the variant name; the zero value is written as "cli", the
// way upstream's default AppKind serializes when no skip applies.
func (k AppKind) MarshalJSON() ([]byte, error) {
	if k == "" {
		k = AppCLI
	}
	if !validAppKind(k) {
		return nil, fmt.Errorf("unknown app kind %q: use `cli`, `http` or `library`", string(k))
	}
	return json.Marshal(string(k))
}

// WiredUnit is one unit wired to the front door: the commands or routes it
// answers and the kill switch that sends it back to the original.
type WiredUnit struct {
	Name     string   `json:"name"`
	Crate    string   `json:"crate"`
	Path     string   `json:"path"`
	Commands []string `json:"commands"`
	Routes   []string `json:"routes,omitempty"`
	Switch   string   `json:"switch"`
	// Unit is the unit id a library crate ports.
	Unit *string `json:"unit,omitempty"`
	// Shadow is the drop-in the original package imports in place of the unit.
	Shadow *string  `json:"shadow,omitempty"`
	Kept   []string `json:"kept,omitempty"`
}

type wiredUnitWire struct {
	Name     string   `json:"name"`
	Crate    string   `json:"crate"`
	Path     string   `json:"path"`
	Commands []string `json:"commands"`
	Routes   []string `json:"routes,omitempty"`
	Switch   string   `json:"switch"`
	Unit     *string  `json:"unit,omitempty"`
	Shadow   *string  `json:"shadow,omitempty"`
	Kept     []string `json:"kept,omitempty"`
}

// UnmarshalJSON applies upstream's required fields and defaults: name, crate,
// path and switch must be present; commands, routes and kept default to empty;
// unit and shadow default to absent but may be null.
func (u *WiredUnit) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if fields == nil {
		return errors.New("wired unit must be a JSON object")
	}
	for _, key := range []string{"name", "crate", "path", "switch"} {
		raw, ok := fields[key]
		if !ok {
			return fmt.Errorf("missing field %q", key)
		}
		if isJSONNull(raw) {
			return fmt.Errorf("field %q must not be null", key)
		}
	}
	for _, key := range []string{"commands", "routes", "kept"} {
		if raw, ok := fields[key]; ok && isJSONNull(raw) {
			return fmt.Errorf("field %q must not be null", key)
		}
	}
	var wire wiredUnitWire
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	next := WiredUnit(wire)
	if next.Commands == nil {
		next.Commands = []string{}
	}
	*u = next
	return nil
}

// MarshalJSON always writes commands, even when empty, and omits empty optional
// lists and absent optional strings, as upstream's skip_serializing_if does.
func (u WiredUnit) MarshalJSON() ([]byte, error) {
	wire := wiredUnitWire(u)
	if wire.Commands == nil {
		wire.Commands = []string{}
	}
	return marshalCompact(wire)
}

// Flag is one command-line flag seen while recording a CLI.
type Flag struct {
	Long       *string `json:"long"`
	Short      *string `json:"short"`
	TakesValue bool    `json:"takes_value"`
}

// APIUnit is one unit of a library front door's public API, as upstream's
// analyzed library records it: the unit path, the module that re-exports it and
// the exports the unit owns.
type APIUnit struct {
	Unit    string   `json:"unit"`
	Module  string   `json:"module"`
	Exports []string `json:"exports"`
}

// UnmarshalJSON requires unit, module and exports, rejects null and wrong
// types, and keeps unknown fields out of the typed view, as serde does for
// upstream's ApiUnit.
func (a *APIUnit) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if fields == nil {
		return errors.New("API unit must be a JSON object")
	}
	for _, key := range []string{"unit", "module", "exports"} {
		raw, ok := fields[key]
		if !ok {
			return fmt.Errorf("missing field %q", key)
		}
		if isJSONNull(raw) {
			return fmt.Errorf("field %q must not be null", key)
		}
	}
	var wire struct {
		Unit    string   `json:"unit"`
		Module  string   `json:"module"`
		Exports []string `json:"exports"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if wire.Exports == nil {
		wire.Exports = []string{}
	}
	*a = APIUnit(wire)
	return nil
}

// MarshalJSON always writes exports as an array, even when empty, and leaves
// unknown fields out: the typed value is the analyzed public API.
func (a APIUnit) MarshalJSON() ([]byte, error) {
	if a.Exports == nil {
		a.Exports = []string{}
	}
	type plain APIUnit
	return marshalCompact(plain(a))
}

// APIUnits decodes the public API entries kept in State.API. An entry that does
// not have upstream's ApiUnit shape is refused with its index, so a state saved
// by hand cannot silently lose the public API.
func (s State) APIUnits() ([]APIUnit, error) {
	units := make([]APIUnit, 0, len(s.API))
	for i, raw := range s.API {
		var unit APIUnit
		if err := json.Unmarshal(raw, &unit); err != nil {
			return nil, fmt.Errorf("api[%d]: %w", i, err)
		}
		units = append(units, unit)
	}
	return units, nil
}

// FindAPIUnit returns the public API unit a library crate ports. Like upstream's
// api_unit, a trailing slash is ignored on both sides when matching, and a unit
// outside the public API is refused with the units that are in it.
func FindAPIUnit(state State, unit string) (APIUnit, error) {
	units, err := state.APIUnits()
	if err != nil {
		return APIUnit{}, err
	}
	wanted := strings.TrimRight(unit, "/")
	for _, entry := range units {
		if strings.TrimRight(entry.Unit, "/") == wanted {
			return entry, nil
		}
	}
	names := make([]string, 0, len(units))
	for _, entry := range units {
		names = append(names, entry.Unit)
	}
	return APIUnit{}, fmt.Errorf("`%s` is not part of the public API (units: %s)", unit, strings.Join(names, ", "))
}

// State is the front door's golang-anything.json: the app's kind, the commands
// it routes, the units wired to them and, for servers and libraries, the
// recorded routes and public API.
type State struct {
	Schema   string      `json:"schema"`
	Name     string      `json:"name"`
	Commands []string    `json:"commands"`
	Units    []WiredUnit `json:"units"`
	Lifted   bool        `json:"lifted,omitempty"`
	Kind     AppKind     `json:"kind,omitempty"`
	// Routes are the recorded requests, as "METHOD /path", a server may answer.
	Routes []string `json:"routes,omitempty"`
	// API is the public API unit by unit. Entries are kept as raw JSON so a
	// load and save keep every field; APIUnits decodes them as APIUnit.
	API []json.RawMessage `json:"api,omitempty"`
}

type stateWire struct {
	Schema   string            `json:"schema"`
	Name     string            `json:"name"`
	Commands []string          `json:"commands"`
	Units    []WiredUnit       `json:"units"`
	Lifted   bool              `json:"lifted,omitempty"`
	Kind     *AppKind          `json:"kind,omitempty"`
	Routes   []string          `json:"routes,omitempty"`
	API      []json.RawMessage `json:"api,omitempty"`
}

// UnmarshalJSON requires schema, name and commands, defaults units to an empty
// list, kind to cli, and rejects null for every non-optional field.
func (s *State) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if fields == nil {
		return errors.New("front door state must be a JSON object")
	}
	for _, key := range []string{"schema", "name", "commands"} {
		raw, ok := fields[key]
		if !ok {
			return fmt.Errorf("missing field %q", key)
		}
		if isJSONNull(raw) {
			return fmt.Errorf("field %q must not be null", key)
		}
	}
	for _, key := range []string{"units", "lifted", "kind", "routes", "api"} {
		if raw, ok := fields[key]; ok && isJSONNull(raw) {
			return fmt.Errorf("field %q must not be null", key)
		}
	}
	var wire stateWire
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	next := State{
		Schema:   wire.Schema,
		Name:     wire.Name,
		Commands: wire.Commands,
		Units:    wire.Units,
		Lifted:   wire.Lifted,
		Kind:     AppCLI,
		Routes:   wire.Routes,
		API:      wire.API,
	}
	if wire.Kind != nil {
		next.Kind = *wire.Kind
	}
	if next.Commands == nil {
		next.Commands = []string{}
	}
	if next.Units == nil {
		next.Units = []WiredUnit{}
	}
	if _, err := next.APIUnits(); err != nil {
		return err
	}
	*s = next
	return nil
}

// MarshalJSON writes the upstream field names and omission rules. Commands and
// units are always present as arrays, kind is omitted for cli, and the empty
// optional lists are left out.
func (s State) MarshalJSON() ([]byte, error) {
	kind := s.Kind
	if kind == "" {
		kind = AppCLI
	}
	if !validAppKind(kind) {
		return nil, fmt.Errorf("unknown app kind %q: use `cli`, `http` or `library`", string(kind))
	}
	wire := stateWire{
		Schema:   s.Schema,
		Name:     s.Name,
		Commands: s.Commands,
		Units:    s.Units,
		Lifted:   s.Lifted,
		Routes:   s.Routes,
		API:      s.API,
	}
	if wire.Commands == nil {
		wire.Commands = []string{}
	}
	if wire.Units == nil {
		wire.Units = []WiredUnit{}
	}
	if _, err := s.APIUnits(); err != nil {
		return nil, err
	}
	if kind != AppCLI {
		wire.Kind = &kind
	}
	return marshalCompact(wire)
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// marshalCompact keeps paths and commands readable, as serde_json does: <, >
// and & are not escaped.
func marshalCompact(value any) ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), nil
}

// StatePath is <repo>/go-app/golang-anything.json, where the front door keeps
// its state. One spelling for load, save and any command that only needs to
// know whether the state is there.
func StatePath(repo string) string {
	return filepath.Join(repo, AppDir, StateFile)
}

// LoadState reads the front door's state from repo. A missing file names the
// front door command that creates it; unreadable and malformed files name the
// path. A leading UTF-8 byte order mark is stripped before parsing.
func LoadState(repo string) (State, error) {
	return loadStateFrom(filepath.Join(repo, AppDir), repo)
}

// loadStateFrom reads the state in dir and names hint in the error a missing
// state produces: LoadState names the repository, while a command that was
// given a front door folder names that folder.
func loadStateFrom(dir, hint string) (State, error) {
	path := filepath.Join(dir, StateFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return State{}, fmt.Errorf(
				"no front door in %s: run `golang-anything app front-door %s` first",
				app.CLIPath(dir), app.CLIPath(hint))
		}
		return State{}, fmt.Errorf("reading %s: %w", path, err)
	}
	text := strings.TrimPrefix(string(raw), "\ufeff")
	var state State
	if err := json.Unmarshal([]byte(text), &state); err != nil {
		return State{}, fmt.Errorf("parsing %s: %w", path, err)
	}
	return state, nil
}

// loadStateDir reads the state in a front door folder. new puts the state
// beside the generated files, including when --out puts them outside go-app.
func loadStateDir(dir string) (State, error) {
	return loadStateFrom(dir, dir)
}

// loadOptionalState reads the state when there is one. A front door scaffolded
// before the state file existed stays usable: absent means no state to update,
// while a state that is there but unreadable is reported rather than replaced.
func loadOptionalState(dir string) (State, bool, error) {
	path := filepath.Join(dir, StateFile)
	if _, err := os.Lstat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return State{}, false, nil
		}
		return State{}, false, fmt.Errorf("reading %s: %w", path, err)
	}
	state, err := loadStateDir(dir)
	if err != nil {
		return State{}, true, err
	}
	return state, true, nil
}

// SaveState writes the state as indented JSON with a final newline, replacing
// the file through a temporary file in the same directory. A failed write
// removes the temporary file and names the destination path.
func SaveState(repo string, state State) error {
	return saveStateDir(filepath.Join(repo, AppDir), state)
}

// saveStateDir writes the state into a front door folder. The temporary file
// lives in the same directory, so the rename replaces the state atomically.
func saveStateDir(dir string, state State) error {
	path := filepath.Join(dir, StateFile)
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(state); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	tmp := filepath.Join(filepath.Dir(path), fmt.Sprintf("%s.%d.tmp", StateFile, os.Getpid()))
	writeErr := os.WriteFile(tmp, out.Bytes(), 0o644)
	if writeErr == nil {
		writeErr = os.Rename(tmp, path)
	}
	if writeErr != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("writing %s: %w", path, writeErr)
	}
	return nil
}

// Save writes the state into repo's front door.
func (s State) Save(repo string) error {
	return SaveState(repo, s)
}

// NoRecordedCases is what a wire or a lift with nothing recorded says: one
// condition, one spelling, and it names the app record command to run first.
func NoRecordedCases(repo, asGiven string) string {
	return fmt.Sprintf(
		"no recorded cases in %s: run `golang-anything app record %s -- <command>` first",
		app.CasesDir(repo), app.CLIPath(asGiven))
}

// WireHint is the `app wire` command to run next for an app of this kind, with
// the repository as the person gave it. For a CLI, root is the app's own name
// when no command was recorded; nil asks for the <name> placeholder.
func WireHint(repo string, kind AppKind, root *string) string {
	repo = app.CLIPath(repo)
	switch kind {
	case AppLibrary:
		return fmt.Sprintf("golang-anything app wire %s <unit crate>", repo)
	case AppHTTP:
		return fmt.Sprintf("golang-anything app wire %s <unit> --route %s", repo, app.CLIArg("GET /path/{param}"))
	}
	if root != nil {
		return fmt.Sprintf("golang-anything app wire %s <unit> --command %s", repo, app.CLIPath(*root))
	}
	return fmt.Sprintf("golang-anything app wire %s <unit> --command <name>", repo)
}

// KillSwitch is GOLANG_ANYTHING_UNIT_<NAME>, the variable that sends a unit back
// to the original. A trailing -rs and a leading "unit_" from identifier
// escaping do not become part of the switch name.
func KillSwitch(crateName string) string {
	name := strings.TrimSuffix(crateName, "-rs")
	name = ident(name)
	for strings.HasPrefix(name, "unit_") {
		name = strings.TrimPrefix(name, "unit_")
	}
	return KillSwitchPrefix + strings.ToUpper(name)
}

// ident turns a crate name into an identifier: ASCII alphanumerics lowercased,
// anything else an underscore, with unit_ in front of empty names, leading
// digits and Rust keywords.
func ident(name string) string {
	var out strings.Builder
	for _, r := range name {
		switch {
		case r >= 'A' && r <= 'Z':
			out.WriteRune(r + ('a' - 'A'))
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			out.WriteRune(r)
		default:
			out.WriteByte('_')
		}
	}
	text := out.String()
	keywords := map[string]bool{
		"as": true, "break": true, "const": true, "continue": true, "crate": true,
		"else": true, "enum": true, "extern": true, "false": true, "fn": true,
		"for": true, "if": true, "impl": true, "in": true, "let": true, "loop": true,
		"match": true, "mod": true, "move": true, "mut": true, "pub": true, "ref": true,
		"return": true, "self": true, "static": true, "struct": true, "super": true,
		"trait": true, "true": true, "type": true, "unsafe": true, "use": true,
		"where": true, "while": true, "async": true, "await": true, "dyn": true,
		"gen": true, "try": true,
	}
	if text == "" || (text[0] >= '0' && text[0] <= '9') || keywords[text] {
		text = "unit_" + text
	}
	return text
}
