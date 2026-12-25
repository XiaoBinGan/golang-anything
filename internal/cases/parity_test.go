package cases

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/knownfailures"
	"github.com/XiaoBinGan/golang-anything/internal/recording"
	"github.com/XiaoBinGan/golang-anything/internal/replayjson"
	"github.com/XiaoBinGan/golang-anything/internal/restore"
)

func rawCases(t *testing.T, text string) []Recorded {
	t.Helper()
	var out []Recorded
	for i, line := range recordedLines(text) {
		if strings.TrimSpace(line) == "" {
			continue
		}
		value, err := replayjson.Parse([]byte(line))
		if err != nil {
			t.Fatalf("line %d: %v", i+1, err)
		}
		object, ok := value.(map[string]any)
		if !ok {
			t.Fatalf("line %d is not an object", i+1)
		}
		out = append(out, Recorded(object))
	}
	return out
}

func upstreamCases(t *testing.T) []Recorded {
	t.Helper()
	var lines []string
	add := func(text string) { lines = append(lines, text) }
	add(`{"fn": "parse", "args": ["1"], "ok": 1}`)
	add(`{"fn": "parse", "args": [{"$utf16": [55357]}], "ok": {"$num": "NaN"}}`)
	add(`{"fn": "parse", "args": [null], "error": "bad input", "error_type": "TypeError"}`)
	add(`{"fn": "parse", "args": [["a", 2]], "error": "bad input", "error_type": "TypeError"}`)
	add(`{"fn": "parse", "args": ["x"], "error": "Invalid regular expression: /x(/", "error_type": "SyntaxError"}`)
	add(`{"fn": "chunk", "args": [[1, 2.5, "a"], 2], "ok": [[1, 2.5], ["a"]]}`)
	add(`{"class": "Cache", "ctor": [3], "calls": [{"method": "get", "args": ["k"]}, {"method": "set", "args": ["k", {"$bigint": "1"}]}], "results": [{"ok": null}, {"error": "full"}]}`)
	for i := 0; i < 3; i++ {
		add(`{"fn": "chunk", "args": [[], 0], "error": "ValueError: size must be positive"}`)
	}
	return rawCases(t, strings.Join(lines, "\n")+"\n")
}

func TestSummariesCountClassFunctionsThrowsAndTopErrors(t *testing.T) {
	list := upstreamCases(t)
	summaries := Summaries(list)
	if got := []string{summaries[0].Name, summaries[1].Name, summaries[2].Name}; !reflect.DeepEqual(got, []string{"Cache", "chunk", "parse"}) {
		t.Fatalf("names = %v", got)
	}
	if summaries[0].Cases != 1 || summaries[0].Threw != 1 || summaries[0].TopErrors[0].Error != "full" {
		t.Errorf("Cache summary = %+v", summaries[0])
	}
	if summaries[1].Cases != 4 || summaries[1].Threw != 3 || summaries[1].TopErrors[0].Error != "ValueError: size must be positive" {
		t.Errorf("chunk summary = %+v", summaries[1])
	}
	if summaries[2].Cases != 5 || summaries[2].Threw != 3 {
		t.Errorf("parse summary = %+v", summaries[2])
	}
	want := []ThrownCount{{Error: "TypeError: bad input", Cases: 2}, {Error: "SyntaxError: Invalid regular expression: /x(/", Cases: 1}}
	if !reflect.DeepEqual(summaries[2].TopErrors, want) {
		t.Errorf("parse errors = %+v, want %+v", summaries[2].TopErrors, want)
	}
	lines := strings.Join(SummaryLines(summaries), "\n")
	for _, wantLine := range []string{
		"  parse: 5 cases, 3 threw (60%)",
		"    2 x TypeError: bad input",
	} {
		if !strings.Contains(lines, wantLine) {
			t.Errorf("summary lines missing %q:\n%s", wantLine, lines)
		}
	}
}

func TestThrowWarningsUseTheStrictThirdBoundary(t *testing.T) {
	list := upstreamCases(t)
	summaries := Summaries(list)
	warnings := ThrowWarnings(summaries)
	if len(warnings) != 1 || !strings.HasPrefix(warnings[0],
		"`parse` threw on 3 of its 5 recorded cases (60%), most often `TypeError: bad input`") {
		t.Fatalf("warnings = %q", warnings)
	}
	summaries[2].Threw = 1
	summaries[2].Cases = 3
	if got := ThrowWarnings(summaries); len(got) != 0 {
		t.Fatalf("four cases, two threw should not warn: %q", got)
	}
	third := FunctionSummary{Name: "f", Cases: 6, Threw: 2}
	if got := ThrowWarnings([]FunctionSummary{third}); len(got) != 0 {
		t.Fatalf("exactly a third should not warn: %q", got)
	}
	over := third
	over.Threw = 3
	if got := ThrowWarnings([]FunctionSummary{over}); len(got) != 1 {
		t.Fatalf("more than a third should warn, got %q", got)
	}
}

func TestStatsCountArgumentKindsItemsResultsErrorsAndMarkers(t *testing.T) {
	list := upstreamCases(t)
	summaries := Summaries(list)
	stats := BuildStats(list, summaries)
	if len(stats) != 3 {
		t.Fatalf("stats = %+v", stats)
	}
	parse := stats[2]
	if parse.Name != "parse" || parse.Kind != "function" {
		t.Fatalf("parse = %+v", parse)
	}
	if got := parse.Args[0]; !reflect.DeepEqual(got, map[string]int{"string": 2, "$utf16": 1, "null": 1, "array": 1}) {
		t.Errorf("parse args[0] = %v", got)
	}
	if got := parse.Items[0]; !reflect.DeepEqual(got, map[string]int{"string": 1, "integer": 1}) {
		t.Errorf("parse items[0] = %v", got)
	}
	if got := parse.Results; !reflect.DeepEqual(got, map[string]int{"integer": 1, "$num": 1}) {
		t.Errorf("parse results = %v", got)
	}
	if got := parse.Errors; !reflect.DeepEqual(got, map[string]int{"TypeError": 2, "SyntaxError": 1}) {
		t.Errorf("parse errors = %v", got)
	}
	if got := parse.Markers; !reflect.DeepEqual(got, map[string]Placed{"$utf16": {Args: 1}, "$num": {Results: 1}}) {
		t.Errorf("parse markers = %v", got)
	}
	chunk := stats[1]
	if got := chunk.Items[0]; !reflect.DeepEqual(got, map[string]int{"integer": 1, "float": 1, "string": 1}) {
		t.Errorf("chunk items[0] = %v", got)
	}
	if got := chunk.Errors; !reflect.DeepEqual(got, map[string]int{"error": 3}) {
		t.Errorf("chunk errors = %v", got)
	}
	cache := stats[0]
	if cache.Kind != "class" {
		t.Errorf("cache kind = %q", cache.Kind)
	}
	if got := cache.Methods; !reflect.DeepEqual(got, map[string]int{"get": 1, "set": 1}) {
		t.Errorf("cache methods = %v", got)
	}
	if got := cache.Markers["$bigint"]; got != (Placed{Args: 1}) {
		t.Errorf("cache $bigint = %+v", got)
	}
	lines := strings.Join(StatsLines(stats), "\n")
	for _, want := range []string{
		"Cache (class): 1 case, 1 threw (100%)",
		"  args[0]: string 2, $utf16 1, array 1, null 1",
		"  markers: $num 0 in args, 1 in results; $utf16 1 in args, 0 in results",
	} {
		if !strings.Contains(lines, want) {
			t.Errorf("stats lines missing %q:\n%s", want, lines)
		}
	}
}

func TestStatsTreatEscapedObjectFieldsAsDataNotMarkers(t *testing.T) {
	list := rawCases(t, `{"fn":"f","args":[{"$object":{"$set":{"$bigint":"123"}}}],"ok":null}`+"\n")
	stats := BuildStats(list, Summaries(list))
	if got := stats[0].Markers; !reflect.DeepEqual(got, map[string]Placed{
		"$object": {Args: 1},
		"$bigint": {Args: 1},
	}) {
		t.Fatalf("markers = %v", got)
	}
}

func TestShapesKeepOrderSizeAndTextKindApart(t *testing.T) {
	shape := func(text string) string {
		value, err := replayjson.Parse([]byte(text))
		if err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		return shapeOfCase(value)
	}
	distinct := [][2]string{
		{`[1,2,3]`, `[3,1,2]`},
		{`5`, `9007199254740993`},
		{`5`, `-5`},
		{`1.0`, `1.5`},
		{`"ab"`, `"é"`},
		{`"ab"`, `" ab"`},
		{`""`, `" "`},
		{`{"a":1}`, `{"b":1}`},
	}
	for _, pair := range distinct {
		if shape(pair[0]) == shape(pair[1]) {
			t.Errorf("%s and %s have the same shape %q", pair[0], pair[1], shape(pair[0]))
		}
	}
	if shape(`"ab"`) != shape(`"cd"`) {
		t.Errorf("ascii short strings should share a shape")
	}
	if got := shape(`{"$num":"NaN"}`); got != "$num:NaN" {
		t.Errorf("marker shape = %q", got)
	}
}

const parityRecording = `{"fn":"f","args":[0,2],"ok":0}
{"fn":"f","args":[0,5],"ok":0}
{"fn":"f","args":[2,0],"ok":0}
{"fn":"f","args":[0,9],"ok":0,"from":{"source":"tests","line":3}}
{"fn":"f","args":[0,9],"ok":0,"from":{"source":"inputs","line":1}}
{"fn":"f","args":[0,4],"ok":0,"from":{"source":"tests","line":8}}
{"fn":"f","args":[0,3000000000],"ok":0}
{"fn":"f","args":[0,7],"error":"boom"}
{"fn":"f","args":[0,2],"ok":0}
`

func droppedLines(t *testing.T, text string, kept bool, known []map[string]any) [][3]int {
	t.Helper()
	dropped, _, err := PlanMinimization(text, kept, known, recording.LangTS, nil)
	if err != nil {
		t.Fatalf("PlanMinimization: %v", err)
	}
	var out [][3]int
	for _, d := range dropped {
		reason := 0
		if d.Reason == "same shape and outcome" {
			reason = 1
		}
		out = append(out, [3]int{d.Line, reason, d.SameAs})
	}
	return out
}

func TestMinimizingDropsOnlyGeneratedShapeRepeatsAndExactDuplicates(t *testing.T) {
	want := [][3]int{{1, 1, 4}, {2, 1, 4}, {5, 0, 4}, {9, 0, 1}}
	if got := droppedLines(t, parityRecording, true, nil); !reflect.DeepEqual(got, want) {
		t.Fatalf("dropped = %v, want %v", got, want)
	}
	withoutSources := [][3]int{{5, 0, 4}, {9, 0, 1}}
	if got := droppedLines(t, parityRecording, false, nil); !reflect.DeepEqual(got, withoutSources) {
		t.Fatalf("without sources dropped = %v, want %v", got, withoutSources)
	}
	known := []map[string]any{{"fn": "f", "args": []any{json.Number("0"), json.Number("5")}, "actual": map[string]any{"ok": json.Number("1")}}}
	withKnown := [][3]int{{1, 1, 4}, {5, 0, 4}, {9, 0, 1}}
	if got := droppedLines(t, parityRecording, true, known); !reflect.DeepEqual(got, withKnown) {
		t.Fatalf("with known diff dropped = %v, want %v", got, withKnown)
	}
}

func TestOfTwoExactDuplicatesTheOneFromATestStays(t *testing.T) {
	text := `{"fn":"f","args":[1],"ok":1}
{"fn":"f","args":[1],"ok":1,"from":{"source":"tests","line":2}}
{"fn":"f","args":[1],"ok":1}
`
	want := [][3]int{{1, 0, 2}, {3, 0, 2}}
	if got := droppedLines(t, text, true, nil); !reflect.DeepEqual(got, want) {
		t.Fatalf("dropped = %v, want %v", got, want)
	}
}

func TestClassScenariosAreNeverMergedByShape(t *testing.T) {
	text := `{"class":"C","ctor":[1],"calls":[],"results":[{"ok":true}]}
{"class":"C","ctor":[2],"calls":[],"results":[{"ok":true}]}
`
	if got := droppedLines(t, text, true, nil); len(got) != 0 {
		t.Fatalf("class cases were merged: %v", got)
	}
}

func TestPythonNumbersStayDistinctWhileJavaScriptNumbersMerge(t *testing.T) {
	python := `{"fn":"is_odd","args":[3],"ok":true}
{"fn":"is_odd","args":[3.0],"ok":true}
{"fn":"is_odd","args":[36028797018963969],"ok":true}
{"fn":"is_odd","args":[36028797018963971],"ok":true}
`
	dropped, _, err := PlanMinimization(python, false, nil, recording.LangPython, nil)
	if err != nil || len(dropped) != 0 {
		t.Fatalf("python dropped = %v, err = %v", dropped, err)
	}
	ts := `{"fn":"f","args":[3],"ok":true}
{"fn":"f","args":[3.0],"ok":true}
`
	dropped, _, err = PlanMinimization(ts, false, nil, recording.LangTS, nil)
	if err != nil || len(dropped) != 1 || dropped[0].Line != 2 || dropped[0].SameAs != 1 {
		t.Fatalf("ts dropped = %v, err = %v", dropped, err)
	}
}

func TestTornLastLineStopsMinimizing(t *testing.T) {
	_, _, err := PlanMinimization("{\"fn\":\"f\",\"args\":[],\"ok\":1}\n{\"fn\":\"f\"", true, nil, recording.LangTS, nil)
	if err == nil || !strings.Contains(err.Error(), "recording may be running") {
		t.Fatalf("error = %v", err)
	}
}

func casesHash(text string, n int) string {
	h := fnv.New64a()
	lines := recordedLines(text)
	for i, line := range lines {
		if i >= n {
			break
		}
		_, _ = h.Write([]byte(line + "\n"))
	}
	return fmt.Sprintf("%016x", h.Sum64())
}

func TestMinimizeWritesOnlyWhenAskedAndKeepsTheRecordingTrusted(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, RecordedCasesFile), []byte(parityRecording), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, RecordedManifestFile), []byte(`{"language":"python"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	meta, _ := json.Marshal(map[string]any{
		"sources":    true,
		"cases":      9,
		"cases_hash": casesHash(parityRecording, 9),
	})
	if err := os.WriteFile(filepath.Join(dir, recording.RecordedFromFile), meta, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := recording.CasesTampered(dir); got != "" {
		t.Fatalf("fresh recording reported tampered: %s", got)
	}
	dry, err := MinimizeCrate(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if dry.Cases != 9 || dry.Kept != 5 || dry.Written || len(dry.Dropped) != 4 {
		t.Fatalf("dry report = %+v", dry)
	}
	untouched, _ := os.ReadFile(filepath.Join(dir, RecordedCasesFile))
	if string(untouched) != parityRecording {
		t.Fatal("dry run rewrote cases.jsonl")
	}
	wrote, err := MinimizeCrate(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(filepath.Join(dir, RecordedCasesFile))
	if !wrote.Written || len(recordedLines(string(after))) != 5 {
		t.Fatalf("wrote report = %+v, lines=%d", wrote, len(recordedLines(string(after))))
	}
	if !strings.Contains(string(after), `{"fn":"f","args":[0,3000000000],"ok":0}`) {
		t.Fatal("minimization lost the 32-bit-boundary case")
	}
	if got := recording.CasesTampered(dir); got != "" {
		t.Fatalf("minimized recording reported tampered: %s", got)
	}
	again, err := MinimizeCrate(dir, false)
	if err != nil || len(again.Dropped) != 0 {
		t.Fatalf("second dry report = %+v, err = %v", again, err)
	}
	text := MinimizeText(dry)
	for _, want := range []string{
		"4 of 9 cases add nothing new",
		"line 1: generated, same shape and outcome (same as line 4)",
		"run again with --write",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("minimize text missing %q:\n%s", want, text)
		}
	}
	kept, err := ReadRecorded(dir)
	if err != nil {
		t.Fatal(err)
	}
	summaries := Summaries(kept)
	CountSources(summaries, kept, recording.SourcesKept(dir))
	if got := summaries[0].Sources; !reflect.DeepEqual(got, map[string]int{"generated": 3, "tests": 2}) {
		t.Errorf("sources = %v", got)
	}
	if lines := strings.Join(SummaryLines(summaries), "\n"); !strings.Contains(lines, "    from: generated 3, tests 2") {
		t.Errorf("summary lines missing sources:\n%s", lines)
	}
	stats := BuildStats(kept, summaries)
	if lines := strings.Join(StatsLines(stats), "\n"); !strings.Contains(lines, "  from: generated 3, tests 2") {
		t.Errorf("stats lines missing sources:\n%s", lines)
	}
}

func TestKnownFailureLineIsRetainedFromShapeDropping(t *testing.T) {
	dir := t.TempDir()
	text := `{"fn":"f","args":[2],"ok":0,"from":{"source":"generated"}}
{"fn":"f","args":[4],"ok":0,"from":{"source":"generated"}}
{"fn":"f","args":[6],"ok":0,"from":{"source":"generated"}}
`
	if err := os.WriteFile(filepath.Join(dir, RecordedCasesFile), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	listing, _ := knownfailures.Listing([]knownfailures.Mismatch{{Fn: "f", Args: []any{4}}})
	if err := os.WriteFile(filepath.Join(dir, knownfailures.File), []byte(listing), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := MinimizeCrate(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, dropped := range report.Dropped {
		if dropped.Line == 2 {
			t.Fatalf("listed known failure on line 2 was dropped: %+v", report.Dropped)
		}
	}
	if len(report.Dropped) != 1 || report.Dropped[0].Line != 3 {
		t.Fatalf("dropped = %+v, want only line 3", report.Dropped)
	}
}

func TestMalformedKnownDiffsStopsMinimizingWithoutWriting(t *testing.T) {
	dir := t.TempDir()
	text := `{"fn":"f","args":[2],"ok":0,"from":{"source":"generated"}}
{"fn":"f","args":[4],"ok":0,"from":{"source":"generated"}}
`
	if err := os.WriteFile(filepath.Join(dir, RecordedCasesFile), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, recording.KnownDiffsFile),
		[]byte(`{"fn":"f","args":[4],"actual":0}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := MinimizeCrate(dir, true)
	if err == nil || !strings.Contains(err.Error(), "`reason`") {
		t.Fatalf("error = %v", err)
	}
	after, _ := os.ReadFile(filepath.Join(dir, RecordedCasesFile))
	if string(after) != text {
		t.Fatal("recording changed after refused minimization")
	}
}

func TestReadRecordedRejectsUnknownFieldsWithLineAndMissingCrate(t *testing.T) {
	dir := t.TempDir()
	body := "{\"fn\":\"f\",\"args\":[],\"ok\":1,\"from\":{\"source\":\"tests\"}}\n{\"fn\":\"f\",\"args\":[],\"eror\":\"e\"}\n"
	if err := os.WriteFile(filepath.Join(dir, RecordedCasesFile), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRecorded(dir); err == nil || !strings.HasPrefix(err.Error(), "cases.jsonl line 2: unknown field `eror`") {
		t.Fatalf("unknown field error = %v", err)
	}
	if _, err := ReadRecorded(t.TempDir()); err == nil || !strings.Contains(err.Error(), "no golang-anything.json in") {
		t.Fatalf("unbridged folder error = %v", err)
	}
	empty := t.TempDir()
	if err := os.WriteFile(filepath.Join(empty, RecordedManifestFile), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRecorded(empty); err == nil || !strings.Contains(err.Error(), "no cases.jsonl in") {
		t.Fatalf("unrecorded crate error = %v", err)
	}
}

func TestLongAndMultilineErrorsAreCutConsistently(t *testing.T) {
	long := strings.Repeat("x", 300)
	s := Summaries(rawCases(t, fmt.Sprintf(`{"fn":"f","args":[],"error":%q}`+"\n", long)))
	if got := len([]rune(s[0].TopErrors[0].Error)); got != MessageChars+3 {
		t.Fatalf("cut error has %d chars", got)
	}
	s = Summaries(rawCases(t, `{"fn":"f","args":[],"error":"first\nsecond"}`+"\n"))
	if s[0].TopErrors[0].Error != "first..." {
		t.Fatalf("multiline error = %q", s[0].TopErrors[0].Error)
	}
}

func TestMinimizeTextSingularizesOneCaseLeft(t *testing.T) {
	report := Minimized{
		Schema:       "golang-anything/minimize@1",
		File:         RecordedCasesFile,
		Cases:        2,
		Kept:         1,
		Dropped:      []Dropped{{Line: 2, Function: "f", Source: "generated", Reason: "exact duplicate", SameAs: 1}},
		SourcesKnown: true,
		Written:      true,
	}
	if text := MinimizeText(report); !strings.Contains(text, "Wrote cases.jsonl: 1 case left.") {
		t.Fatalf("minimize text = %q", text)
	}
}

func minimizeRecoveryFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, RecordedCasesFile), []byte(parityRecording), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, RecordedManifestFile), []byte(`{"language":"python"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	meta, _ := json.Marshal(map[string]any{
		"sources":    true,
		"cases":      9,
		"cases_hash": casesHash(parityRecording, 9),
	})
	if err := os.WriteFile(filepath.Join(dir, recording.RecordedFromFile), meta, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestMinimizeWriteRecoversAnInterruptedFuzzRoundBeforeReading(t *testing.T) {
	dir := minimizeRecoveryFixture(t)
	if _, err := restore.SavePoint(dir); err != nil {
		t.Fatalf("SavePoint: %v", err)
	}
	// The killed round left a line no reader accepts. Minimizing must put the
	// recording recorded-from.json names back before it plans or rewrites.
	if err := os.WriteFile(filepath.Join(dir, RecordedCasesFile), []byte("not a case line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := MinimizeCrate(dir, true)
	if err != nil {
		t.Fatalf("MinimizeCrate: %v", err)
	}
	if report.Cases != 9 || report.Kept != 5 || len(report.Dropped) != 4 || !report.Written {
		t.Fatalf("report = %+v", report)
	}
	after, err := os.ReadFile(filepath.Join(dir, RecordedCasesFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(after), "not a case line") || len(recordedLines(string(after))) != 5 {
		t.Fatalf("cases.jsonl after recovery and minimize = %q", after)
	}
	if !strings.Contains(string(after), `{"fn":"f","args":[0,3000000000],"ok":0}`) {
		t.Fatal("minimization lost the 32-bit-boundary case")
	}
	if got := recording.CasesTampered(dir); got != "" {
		t.Fatalf("minimized recording reported tampered: %s", got)
	}
	if _, err := os.Stat(restore.Dir(dir)); !os.IsNotExist(err) {
		t.Fatalf("restore snapshot still exists: %v", err)
	}
}

func TestMinimizeWriteWaitsForTheRecordingLock(t *testing.T) {
	dir := minimizeRecoveryFixture(t)
	unlock, err := restore.LockRecording(dir)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := MinimizeCrate(dir, true)
		done <- err
	}()
	select {
	case err := <-done:
		unlock()
		t.Fatalf("MinimizeCrate finished while the recording lock was held: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	unlock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("MinimizeCrate after lock release: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("MinimizeCrate did not continue after the recording lock was released")
	}
	after, err := os.ReadFile(filepath.Join(dir, RecordedCasesFile))
	if err != nil {
		t.Fatal(err)
	}
	if got := len(recordedLines(string(after))); got != 5 {
		t.Fatalf("cases.jsonl has %d lines after a locked minimize, want 5", got)
	}
	if got := recording.CasesTampered(dir); got != "" {
		t.Fatalf("minimized recording reported tampered: %s", got)
	}
}

func TestMinimizeCrateLeavesAVerifiableReceipt(t *testing.T) {
	dir := t.TempDir()
	unit := "unit.ts"
	if err := os.WriteFile(filepath.Join(dir, unit), []byte("export function f(a: number, b: number) { return a + b }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, RecordedManifestFile), []byte(`{"language":"typescript"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, RecordedCasesFile), []byte(parityRecording), 0o644); err != nil {
		t.Fatal(err)
	}
	snapshot, err := recording.SnapshotFiles(dir, []string{unit})
	if err != nil {
		t.Fatal(err)
	}
	manifest := recording.VerifyManifest{
		InspectionManifest: recording.InspectionManifest{Language: recording.LangTS},
		Root:               dir,
		Unit:               unit,
	}
	if err := recording.SaveRecordedFrom(dir, manifest, snapshot, nil, map[string]any{"sources": true}); err != nil {
		t.Fatal(err)
	}
	report, err := MinimizeCrate(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Written || len(report.Dropped) != 4 {
		t.Fatalf("minimize report = %+v", report)
	}
	verdict := recording.Verify(dir, manifest, recording.VerifyOptions{})
	if !verdict.OK() || verdict.Cases != 5 {
		t.Fatalf("verify after minimize = %+v", verdict)
	}
	receipt, ok := verdict.MinimizedFrom(9)
	if !ok || receipt.From != 9 || receipt.Dropped != 4 || receipt.RecordedCases != 5 {
		t.Fatalf("minimization receipt = %+v, ok=%v", receipt, ok)
	}
	// Negative control: a before-count that does not match the recording is never credited.
	if _, ok := verdict.MinimizedFrom(8); ok {
		t.Fatal("a receipt was credited for the wrong original case count")
	}
}
