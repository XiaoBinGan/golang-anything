package frontdoor

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func libraryState(api ...string) State {
	entries := make([]json.RawMessage, 0, len(api))
	for _, entry := range api {
		entries = append(entries, json.RawMessage(entry))
	}
	return State{
		Schema:   StateSchema,
		Name:     "lib",
		Commands: []string{},
		Units:    []WiredUnit{},
		Kind:     AppLibrary,
		API:      entries,
	}
}

func saveLibraryState(t *testing.T, state State) string {
	t.Helper()
	dir := t.TempDir()
	if err := saveStateDir(dir, state); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestWireLibraryRecordsCanonicalAPIUnitWithoutTouchingOtherState(t *testing.T) {
	const textkit = `{"unit":"src/textkit/","module":"textkit","exports":["split","join"],"future":{"kept":true}}`
	const netAPI = `{"unit":"src/net","module":"net","exports":["get"]}`
	dir := saveLibraryState(t, libraryState(textkit, netAPI))

	got, err := WireLibrary(dir, LibraryWireOptions{
		Unit:   "src/textkit",
		Name:   "runSplit",
		Crate:  "textkit-rs",
		Path:   "../textkit-rs",
		Shadow: "../textkit-shadow",
		Kept:   []string{"render"},
	})
	if err != nil {
		t.Fatalf("WireLibrary: %v", err)
	}
	unitID := "src/textkit/"
	shadow := "../textkit-shadow"
	want := WiredUnit{
		Name:     "runSplit",
		Crate:    "textkit-rs",
		Path:     "../textkit-rs",
		Commands: []string{},
		Switch:   KillSwitch("textkit-rs"),
		Unit:     &unitID,
		Shadow:   &shadow,
		Kept:     []string{"render"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("wired unit:\n got %+v\nwant %+v", got, want)
	}
	if got.Commands == nil || got.Routes != nil {
		t.Fatalf("library commands/routes = %#v/%#v, want empty commands and no routes", got.Commands, got.Routes)
	}

	state, err := loadStateDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if state.Kind != AppLibrary || len(state.Units) != 1 || !reflect.DeepEqual(state.Units[0], want) {
		t.Fatalf("saved library state = %+v", state)
	}
	if len(state.API) != 2 {
		t.Fatalf("wiring changed the public API: %q", state.API)
	}
	var api map[string]json.RawMessage
	if err := json.Unmarshal(state.API[0], &api); err != nil {
		t.Fatal(err)
	}
	var future map[string]bool
	if err := json.Unmarshal(api["future"], &future); err != nil || !future["kept"] || string(api["unit"]) != `"src/textkit/"` {
		t.Fatalf("wiring changed the stored API entry: %s", state.API[0])
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != StateFile {
		t.Fatalf("library wire wrote files besides state: %v", entries)
	}
}

func TestWireLibraryRewireUsesModuleNameAndPreservesUnsetOptionalFields(t *testing.T) {
	dir := saveLibraryState(t, libraryState(
		`{"unit":"src/textkit","module":"textkit","exports":["split"]}`,
	))
	if _, err := WireLibrary(dir, LibraryWireOptions{
		Unit:   "src/textkit",
		Crate:  "textkit-rs",
		Path:   "../textkit-rs",
		Shadow: "../old-shadow",
		Kept:   []string{"render", "parse"},
	}); err != nil {
		t.Fatalf("first WireLibrary: %v", err)
	}

	// Name, crate, path, shadow and the kept list are all preserved when omitted.
	got, err := WireLibrary(dir, LibraryWireOptions{Unit: "src/textkit/"})
	if err != nil {
		t.Fatalf("rewire with only the API unit: %v", err)
	}
	if got.Name != "textkit" || got.Crate != "textkit-rs" || got.Path != "../textkit-rs" {
		t.Fatalf("rewired unit lost fields: %+v", got)
	}
	if got.Shadow == nil || *got.Shadow != "../old-shadow" {
		t.Fatalf("rewired unit shadow = %v, want ../old-shadow", got.Shadow)
	}
	if !reflect.DeepEqual(got.Kept, []string{"render", "parse"}) {
		t.Fatalf("rewired unit kept = %v", got.Kept)
	}

	// A non-nil empty kept list clears the old list, and a new shadow replaces the old one.
	got, err = WireLibrary(dir, LibraryWireOptions{
		Unit:   "src/textkit",
		Shadow: "../new-shadow",
		Kept:   []string{},
	})
	if err != nil {
		t.Fatalf("rewire clearing optional fields: %v", err)
	}
	if got.Shadow == nil || *got.Shadow != "../new-shadow" || len(got.Kept) != 0 {
		t.Fatalf("rewired optional fields = shadow %v, kept %#v", got.Shadow, got.Kept)
	}
	state, err := loadStateDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := json.Marshal(state.Units[0])
	if err != nil {
		t.Fatal(err)
	}
	wired, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Units) != 1 || string(saved) != string(wired) {
		t.Fatalf("rewire duplicated or changed the saved unit: %+v", state.Units)
	}
}

func TestWireLibraryRefusesInvalidWiringAndLeavesStateUntouched(t *testing.T) {
	const textkit = `{"unit":"src/textkit","module":"textkit","exports":["split"]}`
	const netAPI = `{"unit":"src/net","module":"","exports":["get"]}`
	newState := func() State {
		return libraryState(
			textkit,
			netAPI,
			`{"unit":"src/run","module":"run","exports":["start"]}`,
		)
	}
	cases := []struct {
		name   string
		mutate func(*State)
		opts   LibraryWireOptions
		want   string
	}{
		{
			name: "unknown API unit",
			opts: LibraryWireOptions{Unit: "src/missing", Name: "missing", Crate: "missing-rs", Path: "../missing-rs"},
			want: "not part of the public API",
		},
		{
			name: "not a library",
			mutate: func(state *State) {
				state.Kind = AppHTTP
			},
			opts: LibraryWireOptions{Unit: "src/textkit", Crate: "textkit-rs", Path: "../textkit-rs"},
			want: "library wire only wires library front doors",
		},
		{
			name: "lifted",
			mutate: func(state *State) {
				state.Lifted = true
			},
			opts: LibraryWireOptions{Unit: "src/textkit", Crate: "textkit-rs", Path: "../textkit-rs"},
			want: "lifted",
		},
		{
			name: "unit has no module and no name was given",
			opts: LibraryWireOptions{Unit: "src/net", Crate: "net-rs", Path: "../net-rs"},
			want: "has no module name",
		},
		{
			name: "new wiring without a crate",
			opts: LibraryWireOptions{Unit: "src/textkit", Path: "../textkit-rs"},
			want: "name the unit crate",
		},
		{
			name: "new wiring without a port path",
			opts: LibraryWireOptions{Unit: "src/textkit", Crate: "textkit-rs"},
			want: "name the port path",
		},
		{
			name: "identifier collision with another crate",
			mutate: func(state *State) {
				state.Units = []WiredUnit{{
					Name: "RunSplit", Crate: "old-rs", Path: "../old-rs",
					Commands: []string{}, Switch: KillSwitch("old-rs"),
				}}
			},
			opts: LibraryWireOptions{Unit: "src/textkit", Name: "runSplit", Crate: "textkit-rs", Path: "../textkit-rs"},
			want: "which old-rs already has",
		},
		{
			name: "kill switch collision with another crate",
			mutate: func(state *State) {
				state.Units = []WiredUnit{{
					Name: "other", Crate: "foo-bar", Path: "../foo-bar",
					Commands: []string{}, Switch: KillSwitch("foo-bar"),
				}}
			},
			opts: LibraryWireOptions{Unit: "src/textkit", Name: "textkit", Crate: "foo_bar", Path: "../textkit-rs"},
			want: "which foo-bar already has",
		},
		{
			name: "existing name belongs to another crate",
			mutate: func(state *State) {
				state.Units = []WiredUnit{{
					Name: "textkit", Crate: "old-rs", Path: "../old-rs",
					Commands: []string{}, Switch: KillSwitch("old-rs"),
				}}
			},
			opts: LibraryWireOptions{Unit: "src/textkit", Crate: "textkit-rs", Path: "../textkit-rs"},
			want: "which old-rs already has",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := newState()
			if tc.mutate != nil {
				tc.mutate(&state)
			}
			dir := saveLibraryState(t, state)
			statePath := filepath.Join(dir, StateFile)
			before, err := os.ReadFile(statePath)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := WireLibrary(dir, tc.opts); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("WireLibrary error = %v, want it to contain %q", err, tc.want)
			}
			after, err := os.ReadFile(statePath)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Fatalf("refused wiring modified the state:\nbefore:\n%s\nafter:\n%s", before, after)
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 || entries[0].Name() != StateFile {
				t.Fatalf("refused wiring left extra files: %v", entries)
			}
		})
	}
}

func TestWireLibraryStopsOnMalformedAPIStateBeforeWriting(t *testing.T) {
	dir := t.TempDir()
	raw := `{"schema":"` + StateSchema + `","name":"lib","commands":[],"kind":"library","api":[{"unit":"src/textkit","module":"textkit"}]}`
	statePath := filepath.Join(dir, StateFile)
	if err := os.WriteFile(statePath, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := WireLibrary(dir, LibraryWireOptions{
		Unit: "src/textkit", Crate: "textkit-rs", Path: "../textkit-rs",
	}); err == nil || !strings.Contains(err.Error(), "parsing "+statePath) {
		t.Fatalf("WireLibrary error = %v, want a parse error naming %s", err, statePath)
	}
	after, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != raw {
		t.Fatalf("malformed state was modified:\n%s", after)
	}
}
