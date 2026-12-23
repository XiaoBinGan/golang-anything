package recording

import (
	"reflect"
	"strings"
	"testing"
)

func TestRuntimeNoteNamesAnotherRuntimeWithoutFailing(t *testing.T) {
	dir := "/repo/rust/a-rs"
	saved := map[string]any{"runtime": map[string]any{"program": "node", "version": "v22.11.0"}}
	if note, ok := runtimeNote(saved, map[string]any{"program": "node", "version": "v22.11.0"}, dir); ok || note != "" {
		t.Fatalf("same runtime produced a note: %q", note)
	}
	note, ok := runtimeNote(saved, map[string]any{"program": "node", "version": "v24.1.0"}, dir)
	if !ok || !strings.Contains(note, "made under `node` (v22.11.0) and this run uses `node` (v24.1.0)") ||
		!strings.Contains(note, "`rust-anything record /repo/rust/a-rs`") {
		t.Fatalf("runtime note = %q, %v", note, ok)
	}
	python3 := map[string]any{"runtime": map[string]any{"program": "python3", "version": "Python 3.12.3"}}
	if note, ok := runtimeNote(python3, map[string]any{"program": "python", "version": "Python 3.12.3"}, dir); !ok || note == "" {
		t.Fatal("another program for the same language was not noted")
	}
	if note, ok := runtimeNote(map[string]any{}, map[string]any{"program": "node", "version": "v24.1.0"}, dir); ok || note != "" {
		t.Fatalf("missing saved runtime produced a note: %q", note)
	}
	if note, ok := runtimeNote(saved, nil, dir); ok || note != "" {
		t.Fatalf("missing current runtime produced a note: %q", note)
	}
}

func TestRuntimeNoteReportsChangedICUTZUnicodeAndCLDRData(t *testing.T) {
	dir := "/repo/rust/a-rs"
	was := map[string]any{
		"program": "node", "version": "v24.15.0", "v8": "13.6", "icu": "77.1",
		"unicode": "16.0", "tz": "2025b", "cldr": "46",
	}
	saved := map[string]any{"runtime": was}
	same := map[string]any{
		"program": "node", "version": "v24.15.0", "v8": "13.6", "icu": "77.1",
		"unicode": "16.0", "tz": "2025b", "cldr": "46",
	}
	if note, ok := runtimeNote(saved, same, dir); ok || note != "" {
		t.Fatalf("same runtime data produced a note: %q", note)
	}
	system := map[string]any{
		"program": "node", "version": "v24.15.0", "v8": "13.6", "icu": "74.2",
		"unicode": "16.0", "tz": "2024a", "cldr": "46",
	}
	note, ok := runtimeNote(saved, system, dir)
	if !ok || !strings.Contains(note, "made under `node` v24.15.0 with other data than this run's (ICU 77.1 -> 74.2, tz data 2025b -> 2024a)") {
		t.Fatalf("data note = %q, %v", note, ok)
	}
	unknown := map[string]any{"program": "node", "version": "v24.15.0", "v8": "13.6", "unicode": "16.0", "tz": "2025b", "cldr": "46"}
	if note, ok := runtimeNote(saved, unknown, dir); ok || note != "" {
		t.Fatalf("unknown data version produced a note: %q", note)
	}
}

func TestLocaleKeepsUnsetEmptyAndSetVariablesDistinct(t *testing.T) {
	locale := localeOf(func(name string) (string, bool) {
		switch name {
		case "LANG":
			return "tr_TR.UTF-8", true
		case "LC_ALL":
			return "", true
		default:
			return "", false
		}
	})
	want := map[string]any{
		"LC_ALL": "", "LC_CTYPE": nil, "LC_MESSAGES": nil, "LANG": "tr_TR.UTF-8",
	}
	if !reflect.DeepEqual(locale, want) {
		t.Fatalf("localeOf = %#v, want %#v", locale, want)
	}
}

func TestNodeRuntimeIdentityReportsVersionsAndIntlLocale(t *testing.T) {
	now := RuntimeIdentity(LangTS)
	if now == nil {
		t.Skip("node does not run here")
	}
	if now["program"] != "node" {
		t.Fatalf("program = %v, want node", now["program"])
	}
	version, _ := now["version"].(string)
	if !strings.HasPrefix(version, "v") {
		t.Fatalf("version = %q, want a v-prefixed Node version", version)
	}
	for _, key := range []string{"v8", "icu", "unicode", "tz", "intl_locale"} {
		if _, ok := now[key].(string); !ok {
			t.Errorf("runtime identity has no %s string: %#v", key, now)
		}
	}
	if banner, ok := runtimeProbe("node", []string{"--version"}); !ok || banner != version {
		t.Fatalf("probe = %q, %v; want the identity version %q", banner, ok, version)
	}
}

func TestVerifyNotesRuntimeOnlyWhenAsked(t *testing.T) {
	_, crate, manifest, saved := newVerifyFixture(t, verifyCases)
	now := RuntimeIdentity(manifest.Language)
	if now == nil {
		t.Skip("node does not run here")
	}
	saved["runtime"] = map[string]any{"program": now["program"], "version": "v0.0.1 (not this one)"}
	writeSaved(t, crate, saved)

	asked := Verify(crate, manifest, VerifyOptions{Runtime: true})
	if !asked.OK() {
		t.Fatalf("a runtime note failed the recording: %v", asked.Problems)
	}
	if !notesContain(asked.Notes, "made under `node` (v0.0.1 (not this one))") {
		t.Fatalf("asked notes = %#v, want the runtime note", asked.Notes)
	}
	quiet := Verify(crate, manifest, VerifyOptions{})
	if notesContain(quiet.Notes, "made under") {
		t.Fatalf("runtime note appeared without asking: %#v", quiet.Notes)
	}

	saved["runtime"] = now
	writeSaved(t, crate, saved)
	same := Verify(crate, manifest, VerifyOptions{Runtime: true})
	if notesContain(same.Notes, "made under") {
		t.Fatalf("same runtime produced a note: %#v", same.Notes)
	}
}

func TestRuntimeMismatchComparesSavedRuntimeWithThisMachine(t *testing.T) {
	_, crate, manifest, saved := newVerifyFixture(t, verifyCases)
	now := RuntimeIdentity(manifest.Language)
	if now == nil {
		t.Skip("node does not run here")
	}
	if got := RuntimeMismatch(crate, manifest); got != "" {
		t.Fatalf("unsaved runtime mismatch = %q", got)
	}
	saved["runtime"] = map[string]any{"program": "node", "version": "v0.0.1"}
	writeSaved(t, crate, saved)
	if got := RuntimeMismatch(crate, manifest); !strings.Contains(got, "made under `node` (v0.0.1)") {
		t.Fatalf("runtime mismatch = %q, want the saved runtime named", got)
	}
	saved["runtime"] = now
	writeSaved(t, crate, saved)
	if got := RuntimeMismatch(crate, manifest); got != "" {
		t.Fatalf("same runtime mismatch = %q", got)
	}
}

func notesContain(notes []string, want string) bool {
	for _, note := range notes {
		if strings.Contains(note, want) {
			return true
		}
	}
	return false
}
