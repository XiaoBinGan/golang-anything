package recording

import (
	"strings"
	"testing"
)

func decodedCase(t *testing.T, text string) map[string]any {
	t.Helper()
	value, err := decodeJSONValue([]byte(text))
	if err != nil {
		t.Fatalf("decoding %s: %v", text, err)
	}
	object, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("%s is not an object", text)
	}
	return object
}

func TestOutcomeProblemFunctionClassAndSentinel(t *testing.T) {
	valid := []string{
		`{"fn":"f","args":[1],"ok":1}`,
		`{"fn":"f","args":[],"kwargs":{"x":1},"error":"bad","error_type":"E"}`,
		`{"fn":"f","args":[],"panic":"boom"}`,
		`{"fn":"f","args":[],"ok":null}`,
		`{"class":"C","ctor":[],"calls":[],"results":[{"ok":true}]}`,
		`{"class":"C","ctor":[1],"calls":[{"method":"m","args":[]}],"results":[{"ok":0},{"ok":1}]}`,
		`{"class":"C","ctor":[],"calls":[{"method":"m","args":[]}],"results":[{"error":"boom"}]}`,
		`{"class":"C","ctor":[],"calls":[],"results":[{"error":{"type":"E"}}]}`,
		`{"fn":"f","args":[],"error":"bad","sentinel_placeholder":true,"sentinel":"ErrSentinel"}`,
	}
	for _, line := range valid {
		if problem := OutcomeProblem(decodedCase(t, line)); problem != "" {
			t.Errorf("%s: unexpected problem %q", line, problem)
		}
	}

	invalid := []struct {
		line string
		want string
	}{
		{`{}`, "expected a case with one function or class name"},
		{`{"fn":"","args":[],"ok":1}`, "expected a case with one function or class name"},
		{`{"fn":null,"args":[],"ok":1}`, "expected a case with one function or class name"},
		{`{"fn":"f","args":{},"ok":1}`, "a function needs an argument array"},
		{`{"fn":"f","args":[],"kwargs":[],"ok":1}`, "a function needs an argument array"},
		{`{"fn":"f","args":[],"ok":1,"error":"x"}`, "expected exactly one of `ok`, `error` or `panic`"},
		{`{"fn":"f","args":[],"ok":1,"class":"C"}`, "expected a case with one function or class name"},
		{`{"class":"","ctor":[],"calls":[],"results":[{"ok":true}]}`, "expected a case with one function or class name"},
		{`{"class":"C","ctor":"bad","calls":[],"results":[{"ok":1}]}`, "a class needs a constructor argument array"},
		{`{"class":"C","ctor":[],"calls":[{"method":" ","args":[]}],"results":[{"ok":0},{"ok":1}]}`, "a class needs a constructor argument array"},
		{`{"class":"C","ctor":[],"calls":[]}`, "a class case needs `calls` and `results` arrays"},
		{`{"class":"C","ctor":[],"calls":[],"results":[]}`, "each class step needs an `ok` value or an `error`"},
		{`{"class":"C","ctor":[],"calls":[],"results":[{}]}`, "each class step needs an `ok` value or an `error`"},
		{`{"class":"C","ctor":[],"calls":[],"results":[{"error":1}]}`, "each class step needs an `ok` value or an `error`"},
		{`{"class":"C","ctor":[],"calls":[],"results":[{"ok":1},{"ok":2}]}`, "class results do not line up"},
		{`{"class":"C","ctor":[],"calls":[{"method":"m","args":[]}],"results":[{"ok":1}]}`, "class results do not line up"},
		{`{"fn":"f","args":[],"error":"bad","sentinel_placeholder":false,"sentinel":"ErrSentinel"}`, "a sentinel placeholder needs"},
		{`{"fn":"f","args":[],"error":"bad","sentinel_placeholder":true}`, "a sentinel placeholder needs"},
		{`{"fn":"f","args":[],"error":"bad","sentinel_placeholder":true,"sentinel":""}`, "a sentinel placeholder needs"},
		{`{"fn":"f","args":[],"error":1,"sentinel_placeholder":true,"sentinel":"ErrSentinel"}`, "a sentinel placeholder needs"},
		{`{"class":"C","ctor":[],"calls":[],"error":"bad","sentinel":true,"sentinel_placeholder":true}`, "a sentinel placeholder needs"},
	}
	for _, check := range invalid {
		problem := OutcomeProblem(decodedCase(t, check.line))
		if !strings.Contains(problem, check.want) {
			t.Errorf("%s: problem %q, want it to contain %q", check.line, problem, check.want)
		}
	}
}

func TestOutcomeProblemPythonInitializedPreservesInputs(t *testing.T) {
	item := func(x any) map[string]any {
		return map[string]any{
			"$object": map[string]any{"$module": "pkg", "name": "Item"},
			"attrs":   map[string]any{"x": x},
		}
	}
	raw, saved := item(1), item(2)
	omitted := map[string]any{"$undefined": true}
	escaped := map[string]any{"$object": raw}
	base := func() map[string]any {
		return map[string]any{
			"fn":     "f",
			"args":   []any{[]any{raw, 7}, omitted},
			"kwargs": map[string]any{"v": raw, "literal": escaped},
			"ok":     true,
		}
	}
	if problem := OutcomeProblem(base()); problem != "" {
		t.Fatalf("raw case: %q", problem)
	}
	valid := []map[string]any{
		{"args": []any{[]any{saved, 7}, omitted}},
		{"kwargs": map[string]any{"v": saved, "literal": escaped}},
		{"args": []any{[]any{saved, 7}, omitted}, "kwargs": map[string]any{"v": saved, "literal": escaped}},
	}
	for _, snapshot := range valid {
		value := base()
		value["python_initialized"] = snapshot
		if field := UnknownCaseField(value); field != "" {
			t.Errorf("snapshot %v: unknown field %s", snapshot, field)
		}
		if problem := OutcomeProblem(value); problem != "" {
			t.Errorf("snapshot %v: unexpected problem %q", snapshot, problem)
		}
	}

	other := item(2)
	other["$object"].(map[string]any)["$module"] = "other"
	bad := []any{
		nil,
		map[string]any{},
		map[string]any{"ctor": []any{}},
		map[string]any{"arg": []any{}},
		map[string]any{"args": []any{[]any{saved, 7}}},
		map[string]any{"args": []any{[]any{saved, 7}, nil}},
		map[string]any{"args": []any{[]any{saved, 8}, omitted}},
		map[string]any{"args": []any{[]any{saved}, omitted}},
		map[string]any{"args": []any{[]any{other, 7}, omitted}},
		map[string]any{"kwargs": map[string]any{"v": saved, "extra": escaped}},
		map[string]any{"kwargs": map[string]any{"v": saved, "literal": map[string]any{"$object": saved}}},
		map[string]any{"kwargs": map[string]any{"v": map[string]any{"$repr": "Item"}, "literal": escaped}},
	}
	for _, snapshot := range bad {
		value := base()
		value["python_initialized"] = snapshot
		if problem := OutcomeProblem(value); problem == "" {
			t.Errorf("snapshot %v: accepted", snapshot)
		}
	}
}

func TestOutcomeProblemPythonInitializedCanonicalMethodIndices(t *testing.T) {
	raw := map[string]any{
		"$object": map[string]any{"$module": "pkg", "name": "Item"},
		"attrs":   map[string]any{},
	}
	saved := map[string]any{
		"$object": map[string]any{"$module": "pkg", "name": "Item"},
		"attrs":   map[string]any{"x": 5},
	}
	base := func() map[string]any {
		return map[string]any{
			"class": "Reader",
			"ctor":  []any{raw},
			"calls": []any{
				map[string]any{"method": "first", "args": []any{}},
				map[string]any{"method": "second", "args": []any{raw}},
			},
			"results": []any{
				map[string]any{"ok": true},
				map[string]any{"ok": 1},
				map[string]any{"ok": 2},
			},
		}
	}
	valid := []map[string]any{
		{"ctor": []any{saved}},
		{"calls": map[string]any{"1": []any{saved}}},
		{"ctor": []any{saved}, "calls": map[string]any{"1": []any{saved}}},
	}
	for _, snapshot := range valid {
		value := base()
		value["python_initialized"] = snapshot
		if problem := OutcomeProblem(value); problem != "" {
			t.Errorf("snapshot %v: unexpected problem %q", snapshot, problem)
		}
	}
	bad := []map[string]any{
		{"ctor": []any{}},
		{"args": []any{saved}},
		{"calls": map[string]any{}},
		{"calls": []any{[]any{saved}}},
		{"calls": map[string]any{"01": []any{saved}}},
		{"calls": map[string]any{"+1": []any{saved}}},
		{"calls": map[string]any{"2": []any{saved}}},
		{"calls": map[string]any{"0": []any{saved}}},
		{"calls": map[string]any{"1": []any{}}},
	}
	for _, snapshot := range bad {
		value := base()
		value["python_initialized"] = snapshot
		if problem := OutcomeProblem(value); problem == "" {
			t.Errorf("snapshot %v: accepted", snapshot)
		}
	}
	value := base()
	value["results"] = []any{map[string]any{"error": "constructor failed"}}
	value["python_initialized"] = map[string]any{"calls": map[string]any{"1": []any{saved}}}
	if problem := OutcomeProblem(value); problem == "" {
		t.Error("calls snapshot after a throwing constructor was accepted")
	}
}

func TestCaseLinesKeepsPhysicalNumbersAndIgnoresOnlyLeadingBOM(t *testing.T) {
	text := "\ufeff{\"a\":1}\r\n\n  \n{\"b\":2}\n"
	lines := CaseLines(text)
	if len(lines) != 2 {
		t.Fatalf("got %d lines: %v", len(lines), lines)
	}
	if lines[0].Number != 1 || lines[0].Text != `{"a":1}` {
		t.Errorf("first line = %+v", lines[0])
	}
	if lines[1].Number != 4 || lines[1].Text != `{"b":2}` {
		t.Errorf("second line = %+v", lines[1])
	}
	if got := CaseLines(""); len(got) != 0 {
		t.Errorf("empty text gave %v", got)
	}
}

func TestInspectCasesNamesLineWithUnknownFieldAndCountsAllLines(t *testing.T) {
	text := "{\"fn\":\"f\",\"args\":[1],\"ok\":1}\n\n{\"fn\":\"f\",\"args\":[2],\"okk\":2}\n"
	manifest := InspectionManifest{Language: LangTS, Exports: []string{"f"}}
	v := InspectCases(text, manifest, false, "demo")
	if v.Cases != 2 {
		t.Fatalf("cases = %d, want 2 nonblank lines", v.Cases)
	}
	if len(v.Problems) != 1 || !strings.HasPrefix(v.Problems[0], "cases.jsonl line 3: unknown field `okk`") {
		t.Fatalf("problems = %#v", v.Problems)
	}
	if v.OK() || v.Refusal() != v.Problems[0] {
		t.Errorf("OK/Refusal disagree with problems: %v %q", v.OK(), v.Refusal())
	}
}

func TestInspectCasesReportsAtMostThreeProblemsButCountsTheRest(t *testing.T) {
	text := strings.Join([]string{
		`not json`,
		`[]`,
		`{}`,
		`{"fn":"f","args":[],"ok":1,"error":2}`,
		`{"fn":"g","args":[],"ok":1}`,
	}, "\n")
	v := InspectCases(text, InspectionManifest{Language: LangTS}, false, "demo")
	if v.Cases != 5 {
		t.Fatalf("cases = %d, want 5", v.Cases)
	}
	if len(v.Problems) != 3 {
		t.Fatalf("problems = %#v", v.Problems)
	}
	if !strings.HasPrefix(v.Problems[0], "cases.jsonl line 1: invalid JSON") {
		t.Errorf("first problem = %q", v.Problems[0])
	}
	if !strings.HasPrefix(v.Problems[1], "cases.jsonl line 2: expected a case with one function or class name") {
		t.Errorf("second problem = %q", v.Problems[1])
	}
	if !strings.HasPrefix(v.Problems[2], "cases.jsonl line 3: expected a case with one function or class name") {
		t.Errorf("third problem = %q", v.Problems[2])
	}
}

func TestInspectCasesPythonInitializedRequiresPython(t *testing.T) {
	line := `{"fn":"f","args":[1],"ok":1,"python_initialized":{"args":[1]}}`
	ts := InspectCases(line, InspectionManifest{Language: LangTS}, false, "demo")
	if ts.OK() || len(ts.Problems) != 1 || !strings.Contains(ts.Problems[0], "Python") {
		t.Fatalf("TS problems = %#v", ts.Problems)
	}
	python := InspectCases(line, InspectionManifest{Language: LangPython}, false, "demo")
	if !python.OK() || python.Cases != 1 {
		t.Fatalf("Python verification = %#v", python)
	}
}

func TestInspectCasesPerExportNamesMissingFunctionsAndClasses(t *testing.T) {
	text := `{"fn":"f","args":[1],"ok":1}` + "\n" +
		`{"class":"C","ctor":[],"calls":[],"results":[{"ok":true}]}` + "\n"
	manifest := InspectionManifest{
		Language: LangTS,
		Kind:     "napi",
		Exports:  []string{"f", "g"},
		Classes:  []string{"C", "D"},
	}
	v := InspectCases(text, manifest, true, "demo")
	if v.Cases != 2 || len(v.Problems) != 1 {
		t.Fatalf("verification = %#v", v)
	}
	problem := v.Problems[0]
	for _, want := range []string{
		"no recorded case for g, D:",
		"a port nothing checks proves nothing",
		"`rust-anything record demo --inputs <file>`",
	} {
		if !strings.Contains(problem, want) {
			t.Errorf("problem %q does not contain %q", problem, want)
		}
	}
	if !InspectCases(text+`{"fn":"g","args":[],"ok":1}`+"\n"+`{"class":"D","ctor":[],"calls":[],"results":[{"ok":true}]}`+"\n", manifest, true, "demo").OK() {
		t.Error("all exports with cases failed per-export coverage")
	}
	// Without per-export coverage no export is required.
	if !InspectCases(text, manifest, false, "demo").OK() {
		t.Error("per-export coverage ran when it was not asked for")
	}
}

func TestInspectCasesCAabiNeedsACaseThePortCanRun(t *testing.T) {
	skipped := "{\"fn\":\"f\",\"args\":[],\"error\":\"crash: SIGABRT\"}\n" +
		"{\"fn\":\"f\",\"args\":[],\"error\":\"returns a pointer outside its arguments\"}\n" +
		"{\"fn\":\"f\",\"args\":[],\"error\":\"writes a pointer outside its arguments\"}\n"
	manifest := InspectionManifest{Language: LangC, Exports: []string{"f"}}
	// Other drivers can compare an ordinary error with exactly this message.
	if v := InspectCases(skipped, manifest, true, "demo"); !v.OK() {
		t.Errorf("non-C-ABI manifest: %#v", v.Problems)
	}
	manifest.Kind = KindCAbi
	v := InspectCases(skipped, manifest, true, "demo")
	if v.Cases != 3 || v.OK() {
		t.Fatalf("C-ABI verification = %#v", v)
	}
	if len(v.Problems) != 1 || !strings.Contains(v.Problems[0], "no replayable C case for f") {
		t.Fatalf("problems = %#v", v.Problems)
	}
	mixed := skipped + "{\"fn\":\"f\",\"args\":[],\"ok\":0}\n"
	if v := InspectCases(mixed, manifest, true, "demo"); !v.OK() || v.Cases != 4 {
		t.Errorf("mixed C-ABI verification = %#v", v)
	}
}

func TestInspectCasesEmptyRecordingHasNoCaseProblem(t *testing.T) {
	v := InspectCases("", InspectionManifest{Language: LangTS, Exports: []string{"f"}}, true, "demo")
	if !v.OK() || v.Cases != 0 {
		t.Fatalf("empty recording = %#v", v)
	}
}
