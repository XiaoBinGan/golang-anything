package frontdoor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/app"
)

func stateRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, AppDir), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestStatePathIsInsideTheFrontDoor(t *testing.T) {
	dir := t.TempDir()
	want := filepath.Join(dir, "go-app", "golang-anything.json")
	if got := StatePath(dir); got != want {
		t.Errorf("StatePath = %q, want %q", got, want)
	}
}

func TestSaveThenLoadStateRoundTripsEveryField(t *testing.T) {
	dir := stateRepo(t)
	unit := "unit-id"
	shadow := "shadow-drop"
	want := State{
		Schema:   StateSchema,
		Name:     "prog",
		Commands: []string{"--version", "count a b"},
		Units: []WiredUnit{{
			Name:     "dedupe",
			Crate:    "example.com/prog/dedupe",
			Path:     "../dedupe",
			Commands: []string{"--version"},
			Routes:   []string{"GET /count"},
			Switch:   "GOLANG_ANYTHING_UNIT_DEDUPE",
			Unit:     &unit,
			Shadow:   &shadow,
			Kept:     []string{"kept"},
		}},
		Lifted: true,
		Kind:   AppHTTP,
		Routes: []string{"GET /count"},
		API:    []json.RawMessage{json.RawMessage(`{"unit":"<api>","module":"api","exports":[]}`)},
	}
	if err := want.Save(dir); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(StatePath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(raw, []byte("\n")) {
		t.Error("saved state has no final newline")
	}
	text := string(raw)
	if strings.Contains(text, "crate_name") {
		t.Errorf("the crate field must use the upstream JSON name:\n%s", text)
	}
	if !strings.Contains(text, `"crate": "example.com/prog/dedupe"`) {
		t.Errorf("the crate field is missing:\n%s", text)
	}
	if !strings.Contains(text, `"kind": "http"`) {
		t.Errorf("a non-cli kind must be written:\n%s", text)
	}
	if strings.Contains(text, `\u003c`) || strings.Contains(text, `\u0026`) {
		t.Errorf("HTML characters must stay readable, as serde_json writes them:\n%s", text)
	}
	got, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	wantJSON, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	gotJSON, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotJSON) != string(wantJSON) {
		t.Errorf("state did not round-trip:\n got %s\nwant %s", gotJSON, wantJSON)
	}
	entries, err := os.ReadDir(filepath.Join(dir, AppDir))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != StateFile {
		t.Errorf("save left files behind: %v", entries)
	}
}

func TestSaveStateMatchesSerdeDefaultsAndOmissionRules(t *testing.T) {
	dir := stateRepo(t)
	state := State{Schema: StateSchema, Name: "prog <1> & 2"}
	if err := state.Save(dir); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(StatePath(dir))
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n" +
		"  \"schema\": \"golang-anything/front-door@1\",\n" +
		"  \"name\": \"prog <1> & 2\",\n" +
		"  \"commands\": [],\n" +
		"  \"units\": []\n" +
		"}\n"
	if string(raw) != want {
		t.Errorf("saved state:\n%s\nwant:\n%s", raw, want)
	}
	got, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != AppCLI {
		t.Errorf("missing kind must default to cli, got %q", got.Kind)
	}
	if got.Lifted {
		t.Error("missing lifted must default to false")
	}
	if len(got.Units) != 0 || got.Routes != nil || got.API != nil {
		t.Errorf("empty optional lists must stay empty: %+v", got)
	}
	if got.Commands == nil {
		t.Error("commands must load as an empty list, not nil")
	}
}

func TestLoadStateStripsUTF8BOM(t *testing.T) {
	dir := stateRepo(t)
	state := State{Schema: StateSchema, Name: "prog", Commands: []string{"--version"}}
	if err := state.Save(dir); err != nil {
		t.Fatal(err)
	}
	path := StatePath(dir)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append([]byte{0xef, 0xbb, 0xbf}, raw...), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := LoadState(dir)
	if err != nil {
		t.Fatalf("load with BOM: %v", err)
	}
	if got.Name != "prog" || len(got.Commands) != 1 {
		t.Errorf("loaded state lost fields: %+v", got)
	}
}

func TestLoadStateNamesTheFrontDoorWhenMissing(t *testing.T) {
	dir := t.TempDir()
	_, err := LoadState(dir)
	if err == nil {
		t.Fatal("a missing state must be an error")
	}
	want := fmt.Sprintf(
		"no front door in %s: run `golang-anything app front-door %s` first",
		app.CLIPath(filepath.Join(dir, AppDir)), app.CLIPath(dir))
	if err.Error() != want {
		t.Errorf("error = %q, want %q", err, want)
	}
}

func TestLoadStateNamesThePathItCouldNotParse(t *testing.T) {
	dir := stateRepo(t)
	path := StatePath(dir)
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := LoadState(dir)
	if err == nil {
		t.Fatal("malformed state must be an error")
	}
	if !strings.HasPrefix(err.Error(), "parsing "+path+": ") {
		t.Errorf("error = %q, want a parse error naming %s", err, path)
	}
}

func TestUnmarshalStateEnforcesRequiredFieldsAndDefaults(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"missing schema", `{"name":"x","commands":[]}`, `missing field "schema"`},
		{"missing name", `{"schema":"s","commands":[]}`, `missing field "name"`},
		{"missing commands", `{"schema":"s","name":"x"}`, `missing field "commands"`},
		{"null commands", `{"schema":"s","name":"x","commands":null}`, `field "commands" must not be null`},
		{"null name", `{"schema":"s","name":null,"commands":[]}`, `field "name" must not be null`},
		{"null units", `{"schema":"s","name":"x","commands":[],"units":null}`, `field "units" must not be null`},
		{"null lifted", `{"schema":"s","name":"x","commands":[],"lifted":null}`, `field "lifted" must not be null`},
		{"null kind", `{"schema":"s","name":"x","commands":[],"kind":null}`, `field "kind" must not be null`},
		{"null routes", `{"schema":"s","name":"x","commands":[],"routes":null}`, `field "routes" must not be null`},
		{"null api", `{"schema":"s","name":"x","commands":[],"api":null}`, `field "api" must not be null`},
		{"unknown kind", `{"schema":"s","name":"x","commands":[],"kind":"server"}`, `unknown app kind "server"`},
		{"not an object", `null`, "front door state must be a JSON object"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var state State
			err := json.Unmarshal([]byte(tc.body), &state)
			if err == nil {
				t.Fatalf("unmarshal succeeded: %+v", state)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want it to contain %q", err, tc.want)
			}
		})
	}
	var state State
	body := `{"schema":"s","name":"x","commands":[],"unknown_future_field":true}`
	if err := json.Unmarshal([]byte(body), &state); err != nil {
		t.Fatalf("unknown fields must be ignored, as serde does: %v", err)
	}
	if state.Kind != AppCLI {
		t.Errorf("missing kind must default to cli, got %q", state.Kind)
	}
	if state.Commands == nil || state.Units == nil {
		t.Errorf("defaults must be empty lists, not nil: %+v", state)
	}
}

func TestSaveStateNamesTheDestinationWhenItCannotWrite(t *testing.T) {
	dir := t.TempDir()
	err := (State{Schema: StateSchema, Name: "x"}).Save(dir)
	if err == nil {
		t.Fatal("saving into a missing go-app directory must fail")
	}
	if !strings.HasPrefix(err.Error(), "writing "+StatePath(dir)+": ") {
		t.Errorf("error = %q, want a write error naming %s", err, StatePath(dir))
	}
	entries, readErr := os.ReadDir(dir)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(entries) != 0 {
		t.Errorf("a failed save left files behind: %v", entries)
	}
}

func TestWiredUnitDefaultsRequiredFieldsAndSerialization(t *testing.T) {
	var unit WiredUnit
	if err := json.Unmarshal([]byte(`{"name":"u","crate":"example.com/u","path":"../u","switch":"SW"}`), &unit); err != nil {
		t.Fatal(err)
	}
	if unit.Commands == nil || len(unit.Commands) != 0 {
		t.Errorf("commands must default to an empty list: %+v", unit.Commands)
	}
	if unit.Routes != nil || unit.Unit != nil || unit.Shadow != nil || unit.Kept != nil {
		t.Errorf("optional fields must default to absent: %+v", unit)
	}
	raw, err := json.Marshal(unit)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"name":"u","crate":"example.com/u","path":"../u","commands":[],"switch":"SW"}`
	if string(raw) != want {
		t.Errorf("unit JSON = %s, want %s", raw, want)
	}

	for _, missing := range []string{"name", "crate", "path", "switch"} {
		fields := map[string]string{"name": "u", "crate": "c", "path": "p", "switch": "s"}
		delete(fields, missing)
		body, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		var got WiredUnit
		err = json.Unmarshal(body, &got)
		if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("missing field %q", missing)) {
			t.Errorf("missing %s: err = %v", missing, err)
		}
	}

	for _, nullField := range []string{"commands", "routes", "kept"} {
		body := fmt.Sprintf(`{"name":"u","crate":"c","path":"p","switch":"s",%q:null}`, nullField)
		var got WiredUnit
		err := json.Unmarshal([]byte(body), &got)
		if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("field %q must not be null", nullField)) {
			t.Errorf("null %s: err = %v", nullField, err)
		}
	}
}

func TestWiredUnitKeepsAnExplicitEmptyUnitAndShadow(t *testing.T) {
	var unit WiredUnit
	body := `{"name":"u","crate":"c","path":"p","switch":"s","unit":"","shadow":"s","routes":["GET /x"],"kept":["k"]}`
	if err := json.Unmarshal([]byte(body), &unit); err != nil {
		t.Fatal(err)
	}
	if unit.Unit == nil || *unit.Unit != "" {
		t.Errorf("an explicit empty unit id must stay present: %+v", unit.Unit)
	}
	if unit.Shadow == nil || *unit.Shadow != "s" {
		t.Errorf("shadow was lost: %+v", unit.Shadow)
	}
	raw, err := json.Marshal(unit)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"unit":""`, `"shadow":"s"`, `"routes":["GET /x"]`, `"kept":["k"]`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("unit JSON is missing %s: %s", want, raw)
		}
	}
	var nullUnit WiredUnit
	if err := json.Unmarshal([]byte(`{"name":"u","crate":"c","path":"p","switch":"s","unit":null,"shadow":null}`), &nullUnit); err != nil {
		t.Fatal(err)
	}
	raw, err = json.Marshal(nullUnit)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "unit") || strings.Contains(string(raw), "shadow") {
		t.Errorf("null optional strings must be omitted on save: %s", raw)
	}
}

func TestAppKindDefaultsAndRejectsUnknownVariants(t *testing.T) {
	var zero AppKind
	if !zero.IsCLI() {
		t.Error("the empty AppKind must behave as cli")
	}
	raw, err := json.Marshal(zero)
	if err != nil || string(raw) != `"cli"` {
		t.Errorf("zero AppKind JSON = %s, %v; want \"cli\"", raw, err)
	}
	for _, kind := range []AppKind{AppCLI, AppHTTP, AppLibrary} {
		raw, err := json.Marshal(kind)
		if err != nil || string(raw) != fmt.Sprintf("%q", string(kind)) {
			t.Errorf("AppKind %q JSON = %s, %v", kind, raw, err)
		}
		var got AppKind
		if err := json.Unmarshal(raw, &got); err != nil || got != kind {
			t.Errorf("AppKind %q round-trip = %q, %v", kind, got, err)
		}
	}
	var kind AppKind
	if err := json.Unmarshal([]byte(`"server"`), &kind); err == nil || !strings.Contains(err.Error(), `unknown app kind "server"`) {
		t.Errorf("unknown variant: err = %v", err)
	}
	if err := json.Unmarshal([]byte(`null`), &kind); err == nil {
		t.Error("null must not be accepted as an app kind")
	}
	if _, err := json.Marshal(AppKind("server")); err == nil {
		t.Error("an invalid AppKind must not serialize")
	}
}

func TestFlagSerializesWithSerdeFieldNames(t *testing.T) {
	long, short := "--verbose", "v"
	raw, err := json.Marshal(Flag{Long: &long, Short: &short, TakesValue: true})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"long":"--verbose","short":"v","takes_value":true}`
	if string(raw) != want {
		t.Errorf("flag JSON = %s, want %s", raw, want)
	}
	raw, err = json.Marshal(Flag{})
	if err != nil {
		t.Fatal(err)
	}
	want = `{"long":null,"short":null,"takes_value":false}`
	if string(raw) != want {
		t.Errorf("zero flag JSON = %s, want %s", raw, want)
	}
}

func TestNoRecordedCasesNamesTheResolvedCasesDirectory(t *testing.T) {
	dir := t.TempDir()
	got := NoRecordedCases(dir, "my app")
	want := fmt.Sprintf(
		"no recorded cases in %s: run `golang-anything app record %s -- <command>` first",
		app.CasesDir(dir), app.CLIPath("my app"))
	if got != want {
		t.Errorf("message = %q, want %q", got, want)
	}

	newLayout := t.TempDir()
	cases := filepath.Join(newLayout, "spec", "cases")
	if err := os.MkdirAll(cases, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cases, "golang-anything.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	got = NoRecordedCases(newLayout, newLayout+" with space")
	if !strings.Contains(got, "no recorded cases in "+cases+": ") {
		t.Errorf("message does not name the new app layout's cases dir: %q", got)
	}
}

func TestWireHintHasAFormForEachAppKind(t *testing.T) {
	repo := "my app"
	r := app.CLIPath(repo)
	root := "my cli"
	cases := []struct {
		kind AppKind
		root *string
		want string
	}{
		{AppLibrary, nil, fmt.Sprintf("golang-anything app wire %s <unit crate>", r)},
		{AppHTTP, nil, fmt.Sprintf("golang-anything app wire %s <unit> --route %s", r, app.CLIArg("GET /path/{param}"))},
		{AppCLI, &root, fmt.Sprintf("golang-anything app wire %s <unit> --command %s", r, app.CLIPath(root))},
		{AppCLI, nil, fmt.Sprintf("golang-anything app wire %s <unit> --command <name>", r)},
		{"", nil, fmt.Sprintf("golang-anything app wire %s <unit> --command <name>", r)},
	}
	for _, tc := range cases {
		if got := WireHint(repo, tc.kind, tc.root); got != tc.want {
			t.Errorf("WireHint(%q, %v, %v) = %q, want %q", repo, tc.kind, tc.root, got, tc.want)
		}
	}
}

func TestKillSwitchIsTheCrateNameInUpperSnakeCase(t *testing.T) {
	cases := map[string]string{
		"dedupe-rs":        "GOLANG_ANYTHING_UNIT_DEDUPE",
		"fast-slug-rs":     "GOLANG_ANYTHING_UNIT_FAST_SLUG",
		"type-rs":          "GOLANG_ANYTHING_UNIT_TYPE",
		"123-rs":           "GOLANG_ANYTHING_UNIT_123",
		"unit_unit_foo-rs": "GOLANG_ANYTHING_UNIT_FOO",
		"":                 "GOLANG_ANYTHING_UNIT_",
	}
	for crate, want := range cases {
		if got := KillSwitch(crate); got != want {
			t.Errorf("KillSwitch(%q) = %q, want %q", crate, got, want)
		}
	}
}

func TestIdentEscapesEmptyNamesDigitsAndKeywords(t *testing.T) {
	cases := map[string]string{
		"Fast-Slug": "fast_slug",
		"type":      "unit_type",
		"":          "unit_",
		"9lives":    "unit_9lives",
		"ok_name":   "ok_name",
		"é":         "_",
	}
	for name, want := range cases {
		if got := ident(name); got != want {
			t.Errorf("ident(%q) = %q, want %q", name, got, want)
		}
	}
}
