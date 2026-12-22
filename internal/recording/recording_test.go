package recording

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func object(t *testing.T, text string) map[string]any {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var out map[string]any
	if err := decoder.Decode(&out); err != nil {
		t.Fatalf("decode %s: %v", text, err)
	}
	return out
}

func TestCaseFieldContract(t *testing.T) {
	if got, want := len(CaseFields()), 24; got != want {
		t.Fatalf("CaseFields has %d entries, want %d", got, want)
	}
	if got, want := StepFields(), []string{"ok", "error", "error_type", "error_base"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("StepFields = %v, want %v", got, want)
	}
	fields := CaseFields()
	fields[0] = "changed"
	if CaseFields()[0] != "fn" {
		t.Fatal("CaseFields returned the package's backing slice")
	}

	known := []string{
		`{"fn":"f","args":[1],"ok":1}`,
		`{"fn":"f","args":[1],"error":"e","error_type":"TypeError","post":true,"args_after":[2],"stdout":"x"}`,
		`{"fn":"f","args":[],"kwargs":{"k":1},"ok":null,"post":true,"kwargs_after":{"k":2},"stdout_empty":true}`,
		`{"fn":"f","args":[],"ok":1,"output":"x","post":true}`,
		`{"fn":"f","args":[],"panic":"boom","sentinel":"io.EOF","missing":true}`,
		`{"fn":"f","args":[1],"ok":1,"from":{"source":"tests","test":"adds","file":"t.rb","line":3}}`,
		`{"class":"C","ctor":[],"calls":[{"method":"m","args":[],"anything":1}],"results":[{"ok":true},{"error":"e","error_type":"E"}],"state":{"x":1}}`,
		`{"fn":"f","args":[],"ok":1,"python_initialized":{"args":[]}}`,
		`{"fn":"f","args":[],"ok":1,"error_base":"E","sentinel_placeholder":true}`,
	}
	for _, line := range known {
		if field := UnknownCaseField(object(t, line)); field != "" {
			t.Errorf("UnknownCaseField(%s) = %s, want none", line, field)
		}
	}

	badTop := object(t, `{"fn":"f","args":[],"ok":1,"args_afer":[1]}`)
	if got, want := UnknownCaseField(badTop), "`args_afer`"; got != want {
		t.Fatalf("UnknownCaseField = %s, want %s", got, want)
	}
	badStep := object(t, `{"class":"C","ctor":[],"calls":[],"results":[{"ok":1},{"eror":"e"}]}`)
	if got, want := UnknownCaseField(badStep), "`results[1].eror`"; got != want {
		t.Fatalf("UnknownCaseField = %s, want %s", got, want)
	}
	both := object(t, `{"class":"C","ctor":[],"calls":[],"z":1,"a":2,"results":[{"nested":true}]}`)
	if got, want := UnknownCaseField(both), "`a`"; got != want {
		t.Fatalf("UnknownCaseField did not choose the first unknown field: %s", got)
	}
}

func TestUnknownFieldMessage(t *testing.T) {
	got := UnknownFieldMessage("`mesages`")
	for _, want := range []string{"unknown field `mesages`", "never compared", "newer rust-anything"} {
		if !strings.Contains(got, want) {
			t.Errorf("UnknownFieldMessage = %q, missing %q", got, want)
		}
	}
}

func TestFunctionResultAndClassSchedule(t *testing.T) {
	for _, tc := range []struct {
		value map[string]any
		want  bool
	}{
		{map[string]any{"ok": nil}, true},
		{map[string]any{"error": "e"}, true},
		{map[string]any{"panic": "boom"}, true},
		{map[string]any{}, false},
		{map[string]any{"ok": 1, "error": "e"}, false},
		{map[string]any{"ok": 1, "error": "e", "panic": "boom"}, false},
	} {
		if got := FunctionResult(tc.value); got != tc.want {
			t.Errorf("FunctionResult(%v) = %v, want %v", tc.value, got, tc.want)
		}
	}

	call := map[string]any{"method": " m ", "args": []any{}}
	if !ValidMethodCall(call) {
		t.Fatal("ValidMethodCall rejected a named method with an argument array")
	}
	for _, bad := range []map[string]any{
		{"method": "m"},
		{"method": "   ", "args": []any{}},
		{"method": 1, "args": []any{}},
		{"method": "m", "args": map[string]any{}},
		nil,
	} {
		if ValidMethodCall(bad) {
			t.Errorf("ValidMethodCall accepted %v", bad)
		}
	}
	if !ClassSchedule(map[string]any{"ctor": []any{}, "calls": []any{}}) {
		t.Fatal("ClassSchedule rejected an empty schedule")
	}
	if !ClassSchedule(map[string]any{"ctor": []any{1}, "calls": []any{call}}) {
		t.Fatal("ClassSchedule rejected a valid schedule")
	}
	for _, bad := range []map[string]any{
		{"ctor": []any{}, "calls": []any{map[string]any{"method": "m"}}},
		{"ctor": "no", "calls": []any{}},
		{"ctor": []any{}},
	} {
		if ClassSchedule(bad) {
			t.Errorf("ClassSchedule accepted %v", bad)
		}
	}
}

func TestAcceptedLine(t *testing.T) {
	if got, want := AcceptedLine(215, 215, 1), "214/215 cases match exactly, 1 more accepted as a known difference (known-diffs.jsonl)"; got != want {
		t.Fatalf("AcceptedLine = %q, want %q", got, want)
	}
	if got, want := AcceptedLine(10, 10, 2), "8/10 cases match exactly, 2 more accepted as known differences (known-diffs.jsonl)"; got != want {
		t.Fatalf("AcceptedLine = %q, want %q", got, want)
	}
	if got, want := AcceptedLine(1, 2, 3), "0/2 cases match exactly, 3 more accepted as known differences (known-diffs.jsonl)"; got != want {
		t.Fatalf("AcceptedLine = %q, want %q", got, want)
	}
}

func TestSourceKindAndLabel(t *testing.T) {
	tests := map[string]any{"source": "tests", "test": "adds two", "file": "t.test.ts", "line": json.Number("12")}
	if got, want := SourceKind(tests, true), "tests"; got != want {
		t.Fatalf("SourceKind = %q, want %q", got, want)
	}
	if got, want := SourceLabel(tests, true), `tests "adds two" (t.test.ts:12)`; got != want {
		t.Fatalf("SourceLabel = %q, want %q", got, want)
	}

	fuzz := map[string]any{"source": "fuzz", "seed": 7, "round": uint64(2)}
	if got, want := SourceLabel(fuzz, true), "fuzz seed 7 round 2"; got != want {
		t.Fatalf("SourceLabel = %q, want %q", got, want)
	}
	if got, want := SourceLabel(nil, true), "generated"; got != want {
		t.Fatalf("SourceLabel(nil, true) = %q, want %q", got, want)
	}
	if got, want := SourceLabel(nil, false), "unknown"; got != want {
		t.Fatalf("SourceLabel(nil, false) = %q, want %q", got, want)
	}
	if got, want := SourceLabel(map[string]any{}, true), "unknown"; got != want {
		t.Fatalf("SourceLabel(present without source) = %q, want %q", got, want)
	}

	for _, tc := range []struct {
		from map[string]any
		want string
	}{
		{map[string]any{"source": "inputs", "file": "cases.txt", "line": 3}, "inputs (cases.txt:3)"},
		{map[string]any{"source": "inputs", "file": "cases.txt"}, "inputs (cases.txt)"},
		{map[string]any{"source": "inputs", "line": json.Number("4")}, "inputs (line 4)"},
		{map[string]any{"source": "fuzz", "seed": 0, "round": json.Number("0")}, "fuzz seed 0 round 0"},
		{map[string]any{"source": "fuzz", "seed": 1.5, "line": 2.5}, "fuzz"},
		{map[string]any{"source": "tests", "test": `adds "two"`}, `tests "adds \"two\""`},
	} {
		if got := SourceLabel(tc.from, true); got != tc.want {
			t.Errorf("SourceLabel(%v) = %q, want %q", tc.from, got, tc.want)
		}
	}
}

func TestRedactFrom(t *testing.T) {
	from := map[string]any{
		"source": "tests",
		"test":   "adds two",
		"file":   "t.test.ts",
		"line":   json.Number("12"),
		"seed":   7,
		"round":  2,
		"extra":  "journal data",
	}
	got := RedactFrom(from)
	want := map[string]any{
		"source": "tests",
		"file":   "t.test.ts",
		"line":   json.Number("12"),
		"seed":   7,
		"round":  2,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("RedactFrom = %v, want %v", got, want)
	}
	if from["test"] != "adds two" {
		t.Fatal("RedactFrom mutated its input")
	}
	if RedactFrom(nil) != nil {
		t.Fatal("RedactFrom(nil) should stay nil")
	}
}

func TestWithFromKeepsTheLineAndPutsFromLast(t *testing.T) {
	from := map[string]any{"source": "inputs", "line": 3}
	line := `{"fn":"f","args":[1.0],"ok":1e21}`
	got := WithFrom(line, from)
	prefix := `{"fn":"f","args":[1.0],"ok":1e21,"from":`
	if !strings.HasPrefix(got, prefix) || !strings.HasSuffix(got, "}") {
		t.Fatalf("WithFrom = %s, want prefix %s and a closing brace", got, prefix)
	}
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal([]byte(got), &decoded); err != nil {
		t.Fatalf("WithFrom produced invalid JSON: %v\n%s", err, got)
	}
	if string(decoded["args"]) != "[1.0]" || string(decoded["ok"]) != "1e21" {
		t.Fatalf("WithFrom re-encoded the case's numbers: %s", got)
	}
	var gotFrom map[string]any
	if err := json.Unmarshal(decoded[CaseSourceField], &gotFrom); err != nil {
		t.Fatal(err)
	}
	if gotFrom["source"] != "inputs" || gotFrom["line"] != float64(3) {
		t.Fatalf("WithFrom recorded %v", gotFrom)
	}

	had := `{"fn":"f","args":[],"from":{"source":"tests"}}`
	if got := WithFrom(had, from); got != had {
		t.Fatalf("WithFrom replaced an existing from: %s", got)
	}
	if got := WithFrom("{}", from); !strings.HasPrefix(got, `{"from":`) || strings.HasPrefix(got, `{,"from"`) {
		t.Fatalf("WithFrom on an empty object = %s", got)
	}
	for _, unchanged := range []string{"", "[1]", "{not json}", "null", `{"fn":"f"} trailing`, "\n"} {
		if got := WithFrom(unchanged, from); got != unchanged {
			t.Errorf("WithFrom(%q) = %q, want it unchanged", unchanged, got)
		}
	}

	escaped := WithFrom(`{"fn":"f","args":[],"ok":"<old>&"}`, map[string]any{"source": "tests <new>&"})
	if !strings.Contains(escaped, `"ok":"<old>&"`) || !strings.Contains(escaped, `"source":"tests <new>&"`) {
		t.Fatalf("WithFrom HTML-escaped the line or source: %s", escaped)
	}
	bad := `{"fn":"f","args":[]}`
	if got := WithFrom(bad, func() {}); got != bad {
		t.Fatalf("WithFrom with an unencodable source = %q, want unchanged", got)
	}
}
