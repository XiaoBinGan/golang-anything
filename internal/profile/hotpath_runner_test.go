package profile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestHotpathPrimarySpanFollowsMacroExpansionsIntoSource(t *testing.T) {
	message := map[string]any{
		"spans": []any{
			map[string]any{
				"is_primary": true,
				"file_name":  "/rustc/library/core/src/macros.rs",
				"line_start": json.Number("3"),
				"expansion": map[string]any{
					"span": map[string]any{"file_name": "src/main.rs", "line_start": json.Number("12")},
				},
			},
		},
	}
	file, line, ok := hotpathPrimarySpan(message)
	if !ok || file != "src/main.rs" || line != 12 {
		t.Fatalf("primary span = (%q, %d, %v), want (src/main.rs, 12, true)", file, line, ok)
	}

	message["spans"] = []any{
		map[string]any{"is_primary": false, "file_name": "src/port.rs", "line_start": json.Number("2")},
		map[string]any{"is_primary": true, "file_name": "src/port.rs", "line_start": json.Number("7")},
	}
	file, line, ok = hotpathPrimarySpan(message)
	if !ok || file != "src/port.rs" || line != 7 {
		t.Fatalf("primary span = (%q, %d, %v), want (src/port.rs, 7, true)", file, line, ok)
	}
}

func TestHotpathPrimarySpanRejectsMissingOrInvalidSourceSpans(t *testing.T) {
	cases := []map[string]any{
		{},
		{"spans": []any{map[string]any{"is_primary": true, "file_name": "/rustc/macro.rs", "line_start": json.Number("1")}}},
		{"spans": []any{map[string]any{"is_primary": true, "file_name": "src/port.rs", "line_start": json.Number("1.5")}}},
		{"spans": []any{map[string]any{"is_primary": true, "file_name": "src/port.rs", "line_start": json.Number("-1")}}},
		{"spans": []any{map[string]any{"is_primary": false, "file_name": "src/port.rs", "line_start": json.Number("1")}}},
	}
	for i, message := range cases {
		if file, line, ok := hotpathPrimarySpan(message); ok {
			t.Errorf("case %d: unexpected span (%q, %d)", i, file, line)
		}
	}
}

func TestParseHotpathBuildErrorsFiltersManifestAndErrorLevel(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "Cargo.toml")
	if err := os.WriteFile(manifest, []byte("[package]\nname = \"x\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	diagnostic := func(manifestPath, level, message string, spans string) string {
		return `{"reason":"compiler-message","manifest_path":` + strconv.Quote(manifestPath) +
			`,"message":{"level":` + strconv.Quote(level) + `,"message":` + strconv.Quote(message) +
			`,"rendered":"rendered ` + message + `","spans":` + spans + `}}`
	}
	lines := []string{
		diagnostic(manifest, "error", "mismatched types",
			`[{"is_primary":true,"file_name":"src/port.rs","line_start":12}]`),
		diagnostic(manifest, "error", "macro error",
			`[{"is_primary":true,"file_name":"/rustc/macros.rs","line_start":4,"expansion":{"span":{"file_name":"src/main.rs","line_start":41}}}]`),
		diagnostic(manifest, "warning", "unused variable",
			`[{"is_primary":true,"file_name":"src/port.rs","line_start":2}]`),
		diagnostic(filepath.Join(dir, "dependency", "Cargo.toml"), "error", "other crate",
			`[{"is_primary":true,"file_name":"src/port.rs","line_start":3}]`),
		diagnostic(manifest, "error", "no location", `[]`),
		`{"reason":"build-script-executed","manifest_path":` + strconv.Quote(manifest) + `}`,
		`not json`,
		`{`,
	}
	errors := parseHotpathBuildErrors([]byte(strings.Join(lines, "\n")), manifest)
	if len(errors) != 3 {
		t.Fatalf("errors = %+v, want 3", errors)
	}
	want := []hotpathBuildError{
		{file: "src/port.rs", line: 12, message: "mismatched types", rendered: "rendered mismatched types"},
		{file: "src/main.rs", line: 41, message: "macro error", rendered: "rendered macro error"},
		{file: "", line: 0, message: "no location", rendered: "rendered no location"},
	}
	for i := range want {
		if errors[i] != want[i] {
			t.Errorf("error %d = %+v, want %+v", i, errors[i], want[i])
		}
	}
	if got := parseHotpathBuildErrors([]byte(strings.Join(lines, "\n")), filepath.Join(dir, "missing.toml")); len(got) != 0 {
		t.Fatalf("errors for another manifest = %+v", got)
	}
}

func TestHotpathMeasuredLineForErrorChoosesTheInjectedFunctionAtOrBeforeIt(t *testing.T) {
	measured := []int{5, 9, 13}
	cases := []struct {
		line int
		want int
		ok   bool
	}{
		{4, 0, false},
		{5, 5, true},
		{12, 9, true},
		{13, 13, true},
		{100, 13, true},
	}
	for _, tt := range cases {
		got, ok := hotpathMeasuredLineForError(measured, tt.line)
		if got != tt.want || ok != tt.ok {
			t.Errorf("hotpathMeasuredLineForError(%v, %d) = (%d, %v), want (%d, %v)", measured, tt.line, got, ok, tt.want, tt.ok)
		}
	}
	if _, ok := hotpathMeasuredLineForError(nil, 1); ok {
		t.Fatal("no measured functions should not choose a line")
	}
}

func TestHotpathReplayNameAndTypeHelpers(t *testing.T) {
	patternCases := []struct {
		js, rust, want string
	}{
		{"type", "r#type", strconv.Quote("type")},
		{"default", "r#type", strconv.Quote("default") + " | " + strconv.Quote("type")},
		{"add", "sum", strconv.Quote("add") + " | " + strconv.Quote("sum")},
	}
	for _, tt := range patternCases {
		if got := hotpathPattern(tt.js, tt.rust); got != tt.want {
			t.Errorf("hotpathPattern(%q, %q) = %q, want %q", tt.js, tt.rust, got, tt.want)
		}
	}

	lifetimeCases := map[string]string{
		"&'a str":       "&'a str",
		"'a str":        "str",
		"  'a &'b [u8]": "&'b [u8]",
		"String":        "String",
		"'a":            "'a",
	}
	for input, want := range lifetimeCases {
		if got := hotpathWithoutLifetime(input); got != want {
			t.Errorf("hotpathWithoutLifetime(%q) = %q, want %q", input, got, want)
		}
	}

	ownedCases := map[string]string{
		"str":          "String",
		"[u32]":        "Vec<u32>",
		"[u8; 4]":      "[u8; 4]",
		"Option<&str>": "Option<&str>",
	}
	for input, want := range ownedCases {
		if got := hotpathOwned(input); got != want {
			t.Errorf("hotpathOwned(%q) = %q, want %q", input, got, want)
		}
	}
	if got := hotpathOwned(hotpathWithoutLifetime("'a str")); got != "String" {
		t.Errorf("owned without lifetime = %q, want String", got)
	}
}
