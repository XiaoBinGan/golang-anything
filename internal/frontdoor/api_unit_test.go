package frontdoor

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestAPIUnitUsesUpstreamShapeAndDefaultsEmptyExports(t *testing.T) {
	var unit APIUnit
	if err := json.Unmarshal([]byte(`{"unit":"src/textkit","module":"textkit","exports":[]}`), &unit); err != nil {
		t.Fatalf("valid API unit: %v", err)
	}
	if unit.Unit != "src/textkit" || unit.Module != "textkit" || unit.Exports == nil || len(unit.Exports) != 0 {
		t.Fatalf("decoded API unit = %#v, want empty exports list", unit)
	}
	var withExports APIUnit
	if err := json.Unmarshal([]byte(`{"unit":"src/net","module":"net","exports":["get","post"],"future":true}`), &withExports); err != nil {
		t.Fatalf("API unit with extra field: %v", err)
	}
	if strings.Join(withExports.Exports, ",") != "get,post" {
		t.Fatalf("exports = %v, want get,post", withExports.Exports)
	}
	raw, err := json.Marshal(APIUnit{Unit: "src/textkit", Module: "textkit"})
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"unit":"src/textkit","module":"textkit","exports":[]}` {
		t.Fatalf("marshaled API unit = %s", raw)
	}
}

func TestAPIUnitRejectsMissingNullAndWrongTypedFields(t *testing.T) {
	for _, tc := range []struct {
		name string
		text string
		want string
	}{
		{"missing unit", `{"module":"textkit","exports":[]}`, `missing field "unit"`},
		{"missing module", `{"unit":"src/textkit","exports":[]}`, `missing field "module"`},
		{"missing exports", `{"unit":"src/textkit","module":"textkit"}`, `missing field "exports"`},
		{"null unit", `{"unit":null,"module":"textkit","exports":[]}`, `field "unit" must not be null`},
		{"null module", `{"unit":"src/textkit","module":null,"exports":[]}`, `field "module" must not be null`},
		{"null exports", `{"unit":"src/textkit","module":"textkit","exports":null}`, `field "exports" must not be null`},
		{"numeric unit", `{"unit":1,"module":"textkit","exports":[]}`, "cannot unmarshal number"},
		{"exports not list", `{"unit":"src/textkit","module":"textkit","exports":"split"}`, "cannot unmarshal string"},
		{"export not string", `{"unit":"src/textkit","module":"textkit","exports":[1]}`, "cannot unmarshal number"},
		{"null entry", `null`, "API unit must be a JSON object"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var unit APIUnit
			err := json.Unmarshal([]byte(tc.text), &unit)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestStateLoadRefusesMalformedAPIEntriesAndRefusesToSaveThem(t *testing.T) {
	dir := stateRepo(t)
	raw := `{"schema":"` + StateSchema + `","name":"lib","commands":[],"kind":"library","api":[{"unit":"src/textkit","module":"textkit","exports":["split"]}]}`
	if err := os.WriteFile(StatePath(dir), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := LoadState(dir)
	if err != nil {
		t.Fatalf("loading a valid library state: %v", err)
	}
	units, err := got.APIUnits()
	if err != nil {
		t.Fatal(err)
	}
	if len(units) != 1 || units[0].Unit != "src/textkit" || strings.Join(units[0].Exports, ",") != "split" {
		t.Fatalf("APIUnits = %#v", units)
	}

	for _, problem := range []string{
		`{"name":"<api>","exports":[]}`,
		`{"unit":"<api>","module":"api"}`,
		`{"unit":"<api>","module":"api","exports":null}`,
	} {
		bad := `{"schema":"` + StateSchema + `","name":"lib","commands":[],"kind":"library","api":[` + problem + `]}`
		if err := os.WriteFile(StatePath(dir), []byte(bad), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadState(dir); err == nil || !strings.Contains(err.Error(), "api[0]") {
			t.Fatalf("loading api entry %s: error = %v, want an api[0] refusal", problem, err)
		}
	}

	invalid := State{
		Schema:   StateSchema,
		Name:     "lib",
		Commands: []string{},
		Kind:     AppLibrary,
		API:      []json.RawMessage{json.RawMessage(`{"name":"<api>","exports":[]}`)},
	}
	if err := invalid.Save(dir); err == nil || !strings.Contains(err.Error(), "api[0]") {
		t.Fatalf("saving a malformed API entry: error = %v, want an api[0] refusal", err)
	}
}

func TestAPIUnitsKeepRawFieldsOnRoundTrip(t *testing.T) {
	dir := stateRepo(t)
	state := State{
		Schema:   StateSchema,
		Name:     "lib",
		Commands: []string{},
		Kind:     AppLibrary,
		API: []json.RawMessage{
			json.RawMessage(`{"unit":"src/textkit","module":"textkit","exports":["split","<join>"],"future":{"kept":true}}`),
		},
	}
	if err := state.Save(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadState(dir); err != nil {
		t.Fatalf("reloading saved library state: %v", err)
	}
	raw, err := os.ReadFile(StatePath(dir))
	if err != nil {
		t.Fatal(err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"future":{"kept":true}`, `"exports":["split","<join>"]`} {
		if !strings.Contains(compact.String(), want) {
			t.Errorf("saved state lost %s:\n%s", want, raw)
		}
	}
}

func TestFindAPIUnitMatchesIgnoringTrailingSlashesAndNamesTheAvailableUnits(t *testing.T) {
	state := State{API: []json.RawMessage{
		json.RawMessage(`{"unit":"src/textkit/","module":"textkit","exports":["split"]}`),
		json.RawMessage(`{"unit":"src/net","module":"net","exports":["get"]}`),
	}}
	for _, wanted := range []string{"src/textkit", "src/textkit/", "src/textkit///"} {
		unit, err := FindAPIUnit(state, wanted)
		if err != nil {
			t.Fatalf("FindAPIUnit(%q): %v", wanted, err)
		}
		if unit.Module != "textkit" || strings.Join(unit.Exports, ",") != "split" {
			t.Fatalf("FindAPIUnit(%q) = %#v", wanted, unit)
		}
	}
	_, err := FindAPIUnit(state, "src/missing")
	if err == nil {
		t.Fatal("a unit outside the public API must be refused")
	}
	want := "`src/missing` is not part of the public API (units: src/textkit/, src/net)"
	if err.Error() != want {
		t.Fatalf("error = %q, want %q", err, want)
	}
	if _, err := FindAPIUnit(State{API: []json.RawMessage{json.RawMessage(`{"unit":"src/net"}`)}}, "src/net"); err == nil || !strings.Contains(err.Error(), "api[0]") {
		t.Fatalf("FindAPIUnit with a malformed entry: error = %v, want an api[0] refusal", err)
	}
}
