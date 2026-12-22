package recording

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sourceAt(line json.Number) map[string]any {
	return map[string]any{"source": "inputs", "file": "cases.txt", "line": line}
}

func TestStampSourcesMatchesCallsAndPreservesSpelling(t *testing.T) {
	inputs := []map[string]any{
		{"fn": "f", "args": []any{json.Number("1")}, CaseSourceField: sourceAt("1")},
		{"fn": "f", "args": []any{json.Number("2")}, CaseSourceField: sourceAt("2")},
		{"class": "C", "ctor": []any{}, "calls": []any{}, CaseSourceField: sourceAt("3")},
	}
	text := `{"fn":"f","args":[1.0],"ok":1e21}` + "\n" +
		`{"fn":"f","args":[2]}` + "\n" +
		`{"class":"C","ctor":[],"calls":[],"ok":true}` + "\n"
	stamped, changed := StampSources(text, inputs, LangTS)
	if !changed {
		t.Fatal("StampSources reported no change despite source metadata")
	}
	lines := strings.Split(strings.TrimSuffix(stamped, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("stamped %d lines, want 3:\n%s", len(lines), stamped)
	}
	if !strings.Contains(lines[0], `"args":[1.0]`) || !strings.Contains(lines[0], `"ok":1e21`) {
		t.Fatalf("first line was re-encoded: %s", lines[0])
	}
	for i, line := range lines {
		from, ok := object(t, line)["from"].(map[string]any)
		if !ok {
			t.Fatalf("line %d has no from object: %s", i+1, line)
		}
		if got, want := from["line"], json.Number(string(rune('1'+i))); got != want {
			t.Errorf("line %d from line = %v, want %v", i+1, got, want)
		}
	}
}

func TestStampSourcesKeepsLanguageNumberIdentity(t *testing.T) {
	inputs := []map[string]any{
		{"fn": "f", "args": []any{json.Number("1")}, CaseSourceField: sourceAt("1")},
		{"fn": "f", "args": []any{json.Number("1.0")}, CaseSourceField: sourceAt("2")},
	}
	text := `{"fn":"f","args":[1.0]}` + "\n"
	fromLine := func(language Language) json.Number {
		stamped, ok := StampSources(text, inputs, language)
		if !ok {
			t.Fatal("StampSources reported no source metadata")
		}
		from, _ := object(t, rustLines(stamped)[0])["from"].(map[string]any)
		line, _ := from["line"].(json.Number)
		return line
	}
	if got := fromLine(LangTS); got != "1" {
		t.Fatalf("TypeScript 1.0 matched input line %s, want 1", got)
	}
	if got := fromLine(LangPython); got != "2" {
		t.Fatalf("Python 1.0 matched input line %s, want 2", got)
	}
}

func TestStampSourcesFallsBackToNextInputOfTheSameFunction(t *testing.T) {
	inputs := []map[string]any{
		{"fn": "f", "args": []any{json.Number("1")}, CaseSourceField: sourceAt("1")},
		{"fn": "f", "args": []any{json.Number("2")}, CaseSourceField: sourceAt("2")},
		{"fn": "g", "args": []any{}, CaseSourceField: sourceAt("3")},
	}
	text := `{"fn":"f","args":[1]}` + "\n" +
		`{"fn":"f","args":[99]}` + "\n" +
		`{"fn":"g","args":[]}` + "\n"
	stamped, ok := StampSources(text, inputs, LangTS)
	if !ok {
		t.Fatal("StampSources reported no source metadata")
	}
	lines := rustLines(stamped)
	want := []string{"1", "2", "3"}
	for i, line := range lines {
		from, _ := object(t, line)["from"].(map[string]any)
		if got := from["line"]; got != json.Number(want[i]) {
			t.Errorf("line %d from = %v, want %s", i+1, got, want[i])
		}
	}
}

func TestStampSourcesLeavesUnmatchedLinesAndSkipsSourcelessInputs(t *testing.T) {
	inputs := []map[string]any{
		{"fn": "f", "args": []any{json.Number("1")}},
		{"fn": "f", "args": []any{json.Number("2")}, CaseSourceField: sourceAt("2")},
	}
	text := `{"fn":"f","args":[1]}` + "\n" + `{"fn":"f","args":[2]}` + "\n"
	stamped, ok := StampSources(text, inputs, LangTS)
	if !ok {
		t.Fatal("StampSources reported no source metadata")
	}
	lines := rustLines(stamped)
	if strings.Contains(lines[0], `"from"`) {
		t.Fatalf("line matched a sourceless input and gained a from: %s", lines[0])
	}
	from, _ := object(t, lines[1])["from"].(map[string]any)
	if from["line"] != json.Number("2") {
		t.Fatalf("second line from = %v", from)
	}

	unmatched := `{"fn":"other","args":[]}` + "\n"
	same, ok := StampSources(unmatched, []map[string]any{
		{"fn": "f", "args": []any{}, CaseSourceField: sourceAt("1")},
	}, LangTS)
	if !ok || same != unmatched {
		t.Fatalf("unmatched line changed: %q", same)
	}
}

func TestStampSourcesAddsNullFromAndKeepsExistingFrom(t *testing.T) {
	inputs := []map[string]any{
		{"fn": "f", "args": []any{}, CaseSourceField: nil},
		{"fn": "g", "args": []any{}, CaseSourceField: sourceAt("2")},
	}
	text := `{"fn":"f","args":[]}` + "\n" +
		`{"fn":"g","args":[],"from":{"source":"tests"}}` + "\n"
	stamped, ok := StampSources(text, inputs, LangTS)
	if !ok {
		t.Fatal("StampSources reported no source metadata")
	}
	lines := rustLines(stamped)
	first := object(t, lines[0])
	if from, has := first["from"]; !has || from != nil {
		t.Fatalf("first line from = %v (present %v), want null", from, has)
	}
	secondFrom := object(t, lines[1])["from"].(map[string]any)
	if secondFrom["source"] != "tests" {
		t.Fatalf("existing from was replaced: %v", secondFrom)
	}
}

func TestStampSourcesWithoutAnyFromIsAReturnNoOp(t *testing.T) {
	text := `{"fn":"f","args":[]}`
	got, changed := StampSources(text, []map[string]any{{"fn": "f", "args": []any{}}}, LangTS)
	if changed || got != text {
		t.Fatalf("StampSources = %q, %v; want the original line and false", got, changed)
	}
}

func TestStampRecordingWritesOnlyWhenThereAreSources(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cases.jsonl")
	original := `{"fn":"f","args":[]}`
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := StampRecording(path, []map[string]any{{"fn": "f", "args": []any{}}}, LangTS); err != nil {
		t.Fatalf("StampRecording without sources: %v", err)
	}
	before, _ := os.ReadFile(path)
	if string(before) != original {
		t.Fatalf("StampRecording rewrote a file without sources: %q", before)
	}
	inputs := []map[string]any{{"fn": "f", "args": []any{}, CaseSourceField: sourceAt("7")}}
	if err := StampRecording(path, inputs, LangTS); err != nil {
		t.Fatalf("StampRecording: %v", err)
	}
	after, _ := os.ReadFile(path)
	if !strings.Contains(string(after), `"from":`) || !strings.HasSuffix(string(after), "\n") {
		t.Fatalf("stamped file = %q", after)
	}
}

func TestStampRecordingRefusesInvalidUTF8(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cases.jsonl")
	original := []byte{0xff, '{'}
	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatal(err)
	}
	inputs := []map[string]any{{"fn": "f", "args": []any{}, CaseSourceField: sourceAt("1")}}
	err := StampRecording(path, inputs, LangTS)
	if err == nil || !strings.Contains(err.Error(), "valid UTF-8") {
		t.Fatalf("StampRecording invalid UTF-8 error = %v", err)
	}
	after, _ := os.ReadFile(path)
	if string(after) != string(original) {
		t.Fatalf("invalid file was rewritten: %v", after)
	}
}

func TestCaseIDKeepsNumberAndKwargsSemantics(t *testing.T) {
	integer := map[string]any{"fn": "f", "args": []any{json.Number("1")}}
	float := map[string]any{"fn": "f", "args": []any{json.Number("1.0")}}
	if caseIDForLanguage(integer, LangTS) != caseIDForLanguage(float, LangTS) {
		t.Fatal("TypeScript 1 and 1.0 got different case ids")
	}
	if caseIDForLanguage(integer, LangPython) == caseIDForLanguage(float, LangPython) {
		t.Fatal("Python 1 and 1.0 got the same case id")
	}
	withKwargs := map[string]any{"fn": "f", "args": []any{json.Number("1")}, "kwargs": map[string]any{"k": 1}}
	withEmptyKwargs := map[string]any{"fn": "f", "args": []any{json.Number("1")}, "kwargs": map[string]any{}}
	base := caseIDForLanguage(integer, LangTS)
	if base == caseIDForLanguage(withKwargs, LangTS) {
		t.Fatal("positional args and non-empty kwargs got the same case id")
	}
	if base != caseIDForLanguage(withEmptyKwargs, LangTS) {
		t.Fatal("empty kwargs got a different case id from absent kwargs")
	}
}

func TestSourcesKeptReadsTheManifest(t *testing.T) {
	write := func(text string) string {
		dir := t.TempDir()
		if text != "" {
			if err := os.WriteFile(filepath.Join(dir, RecordedFromFile), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	if SourcesKept(write("")) {
		t.Fatal("a missing manifest reported sources kept")
	}
	if !SourcesKept(write(`{"sources":true}`)) {
		t.Fatal("sources:true was not read")
	}
	for _, text := range []string{`{"sources":false}`, `{"sources":"true"}`, `[]`, `{not json}`, "\ufeff{\"sources\":true}"} {
		if SourcesKept(write(text)) {
			t.Errorf("manifest %q reported sources kept", text)
		}
	}
}
