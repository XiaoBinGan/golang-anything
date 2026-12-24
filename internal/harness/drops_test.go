package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func droppedCaseFromJSON(t *testing.T, raw string) map[string]any {
	t.Helper()
	value, err := parseDeep(raw)
	if err != nil {
		t.Fatalf("parseDeep(%q): %v", raw, err)
	}
	object, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("case is not an object: %#v", value)
	}
	return object
}

func countDroppedKind(dropped []DroppedCase, kind string) int {
	n := 0
	for _, item := range dropped {
		if item.Kind == kind {
			n++
		}
	}
	return n
}

func TestDroppedRefusalNamesTheCommandAndKeepsStatus(t *testing.T) {
	dropped := []DroppedCase{
		DroppedCaseFor("exit", map[string]any{"fn": "half", "args": []any{3}}),
		DroppedCaseFor("exit", map[string]any{"fn": "half", "args": []any{4}}),
	}
	dir := "rust/calc-rs"
	command := "`golang-anything record rust/calc-rs --allow-dropped 2`"
	kept := DroppedRefusal(25, dropped, dir, true, "")
	if !strings.Contains(kept, command) || !strings.HasSuffix(kept, "The previous cases.jsonl was kept.") {
		t.Fatalf("kept refusal = %q", kept)
	}
	first := DroppedRefusal(25, dropped, dir, false, "")
	if !strings.Contains(first, command) || strings.Contains(first, "previous") ||
		!strings.HasSuffix(first, "No cases.jsonl was written.") {
		t.Fatalf("first refusal = %q", first)
	}
	quoted := DroppedRefusal(25, dropped, "my crate", true, " --profile android")
	if !strings.Contains(quoted, "`golang-anything record 'my crate' --profile android --allow-dropped 2`") {
		t.Fatalf("quoted refusal = %q", quoted)
	}
}

func TestDroppedMessageStopsListingAfterTwenty(t *testing.T) {
	dropped := make([]DroppedCase, 23)
	for i := range dropped {
		dropped[i] = DroppedCase{Kind: "exit", Function: fmt.Sprintf("f%d", i), Input: "digest"}
	}
	message := DroppedMessage(30, dropped)
	if !strings.HasPrefix(message, "23 of 30 generated inputs are not in the recording, so no port is ever checked against them:") {
		t.Fatalf("message = %q", message)
	}
	if strings.Contains(message, "f20") || !strings.Contains(message, "  ... and 3 more") {
		t.Fatalf("message did not stop its listing at twenty: %q", message)
	}
	if strings.Count(message, "\n  - ") != 20 {
		t.Fatalf("listed %d drops, want 20: %q", strings.Count(message, "\n  - "), message)
	}
}

func TestCaseDigestUsesTheUnescapedSeparatorsSerdeJSONWrites(t *testing.T) {
	value := map[string]any{"args": []any{"\u2028", "\u2029"}}
	raw, err := compactJSON(value)
	if err != nil {
		t.Fatal(err)
	}
	want := "{\"args\":[\"\u2028\",\"\u2029\"]}"
	if string(raw) != want {
		t.Fatalf("compactJSON = %q, want %q", raw, want)
	}
	if got := caseDigest(value); got != "5e620cc0f7b28969" {
		t.Fatalf("caseDigest = %q, want the FNV-1a digest of serde_json's spelling", got)
	}
}

func TestMostlyThrewWarnsOnlyWhenMostCasesThrew(t *testing.T) {
	warning := MostlyThrew(12, 11)
	if !strings.HasPrefix(warning, "11 of 12 recorded cases threw") {
		t.Fatalf("warning = %q", warning)
	}
	if !strings.Contains(warning, "--inputs") || !strings.Contains(warning, "--from-tests") {
		t.Fatalf("warning lacks actionable flags: %q", warning)
	}
	for _, tc := range [][2]int{{12, 6}, {4, 4}, {5, 2}, {0, 0}} {
		if got := MostlyThrew(tc[0], tc[1]); got != "" {
			t.Fatalf("MostlyThrew(%d, %d) = %q, want no warning", tc[0], tc[1], got)
		}
	}
}

func TestAccountForNamesDroppedInputsByFunctionAndDigestOnly(t *testing.T) {
	caseFor := func(n int) map[string]any {
		return droppedCaseFromJSON(t, fmt.Sprintf(`{"fn":"f","args":[%d,"secret-value"]}`, n))
	}
	cases := make([]map[string]any, 0, 6)
	for n := 1; n <= 6; n++ {
		cases = append(cases, caseFor(n))
	}
	lineFor := func(n int) string {
		return fmt.Sprintf("{\"fn\":\"f\",\"args\":[%d,\"secret-value\"],\"ok\":%d}\n", n, n)
	}

	// Inputs 2 and 4 got no line, input 3 was marked inapplicable, and the driver
	// stopped after starting 5 of the 6 inputs it was given.
	dropped := AccountFor(cases, lineFor(1)+lineFor(5), 5, []int{2})
	if got := countDroppedKind(dropped, NotRun); got != 1 {
		t.Fatalf("NotRun count = %d, dropped = %#v", got, dropped)
	}
	if got := countDroppedKind(dropped, Inapplicable); got != 1 {
		t.Fatalf("Inapplicable count = %d, dropped = %#v", got, dropped)
	}
	lost := make([]DroppedCase, 0)
	for _, item := range dropped {
		if item.Kind == NotEncoded {
			lost = append(lost, item)
		}
	}
	if len(lost) != 2 {
		t.Fatalf("NotEncoded = %#v", lost)
	}
	for _, item := range lost {
		if item.Function != "f" || len(item.Input) != 16 {
			t.Fatalf("lost = %#v", lost)
		}
	}
	if rendered := fmt.Sprintf("%#v", dropped); strings.Contains(rendered, "secret-value") {
		t.Fatalf("dropped listing leaked the input value: %s", rendered)
	}
	if lost[0].Input != DroppedCaseFor("", caseFor(2)).Input {
		t.Fatalf("first digest = %s, want case 2", lost[0].Input)
	}
	if lost[1].Input != DroppedCaseFor("", caseFor(4)).Input {
		t.Fatalf("second digest = %s, want case 4", lost[1].Input)
	}
}

func TestAccountForWhenEveryInputWasRecordedDropsNothing(t *testing.T) {
	cases := make([]map[string]any, 0, 3)
	var written strings.Builder
	for n := 1; n <= 3; n++ {
		cases = append(cases, droppedCaseFromJSON(t, fmt.Sprintf(`{"fn":"f","args":[%d]}`, n)))
		fmt.Fprintf(&written, "{\"fn\":\"f\",\"args\":[%d],\"ok\":%d}\n", n, n)
	}
	if dropped := AccountFor(cases, written.String(), 3, nil); len(dropped) != 0 {
		t.Fatalf("dropped = %#v", dropped)
	}
}

func TestAccountForAlignsAJumpedLineToTheSkippedInput(t *testing.T) {
	cases := []map[string]any{
		droppedCaseFromJSON(t, `{"fn":"f","args":[1]}`),
		droppedCaseFromJSON(t, `{"fn":"f","args":[2]}`),
		droppedCaseFromJSON(t, `{"fn":"f","args":[3]}`),
		droppedCaseFromJSON(t, `{"fn":"f","args":[4]}`),
	}
	// Input 2 was not written. The lines for 3 and 4 still align because a later
	// case matches; only input 2 is reported missing.
	written := "{\"fn\":\"f\",\"args\":[1],\"ok\":1}\n" +
		"{\"fn\":\"f\",\"args\":[3],\"ok\":3}\n" +
		"{\"fn\":\"f\",\"args\":[4],\"ok\":4}\n"
	dropped := AccountFor(cases, written, 4, nil)
	if len(dropped) != 1 || dropped[0].Kind != NotEncoded ||
		dropped[0].Input != DroppedCaseFor("", cases[1]).Input {
		t.Fatalf("dropped = %#v", dropped)
	}
}

func TestAccountForComparesClassIdentityWithoutItsOutcome(t *testing.T) {
	first := droppedCaseFromJSON(t, `{"class":"C","ctor":[1],"calls":[{"method":"m","args":[]}],"results":[{"ok":2}]}`)
	second := droppedCaseFromJSON(t, `{"class":"C","ctor":[2],"calls":[{"method":"m","args":[]}],"results":[{"ok":3}]}`)
	// The one written line belongs to the second input. Its outcome differs from
	// the input's, but ctor and calls identify the input, so the first is dropped
	// rather than the second.
	written := `{"class":"C","ctor":[2],"calls":[{"method":"m","args":[]}],"results":[{"ok":9}]}` + "\n"
	dropped := AccountFor([]map[string]any{first, second}, written, 2, nil)
	if len(dropped) != 1 || dropped[0].Kind != NotEncoded || dropped[0].Function != "C" {
		t.Fatalf("dropped = %#v", dropped)
	}
	if dropped[0].Input != DroppedCaseFor("", first).Input {
		t.Fatalf("dropped input = %s, want the first class input", dropped[0].Input)
	}
}

func TestAccountForCountsUnparseableLinesAndPadsUnknownInputs(t *testing.T) {
	cases := []map[string]any{
		droppedCaseFromJSON(t, `{"fn":"f","args":[1]}`),
		droppedCaseFromJSON(t, `{"fn":"f","args":[2]}`),
	}
	dropped := AccountFor(cases, "not json\n", 2, nil)
	if len(dropped) != 1 || dropped[0].Kind != NotEncoded ||
		dropped[0].Input != DroppedCaseFor("", cases[0]).Input {
		t.Fatalf("dropped = %#v", dropped)
	}

	// reached clamps to the inputs given; invalid positions outside it are ignored.
	dropped = AccountFor(cases, "", 99, []int{-1, 2, 99})
	if countDroppedKind(dropped, Inapplicable) != 0 ||
		countDroppedKind(dropped, NotEncoded) != 2 {
		t.Fatalf("clamped dropped = %#v", dropped)
	}
}

func TestDroppedFileRoundTripAndLastDropped(t *testing.T) {
	crate := t.TempDir()
	work := filepath.Join(crate, WorkDir)
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	dropped := []DroppedCase{
		{Kind: NotEncoded, Function: "f", Input: "0123456789abcdef"},
		{Kind: Inapplicable, Function: "f", Input: "fedcba9876543210"},
	}
	if err := WriteDropped(work, 7, dropped); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(work, DroppedFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(raw), `{"dropped":[`) || !strings.Contains(string(raw), `"generated":7`) {
		t.Fatalf("dropped.json = %s", raw)
	}
	if strings.HasSuffix(string(raw), "\n") {
		t.Fatal("dropped.json has a trailing newline")
	}
	generated, got, ok := ReadDropped(work)
	if !ok || generated != 7 || !reflect.DeepEqual(got, dropped) {
		t.Fatalf("ReadDropped = %d, %#v, %v", generated, got, ok)
	}
	if n := LastDropped(crate); n != 1 {
		t.Fatalf("LastDropped = %d, want 1 (inapplicable is not a drop)", n)
	}

	if err := WriteDropped(work, 0, nil); err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(filepath.Join(work, DroppedFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"dropped":[]`) {
		t.Fatalf("nil dropped list encoded as %s", raw)
	}
}

func TestReadDroppedRejectsMalformedOrIncompleteFiles(t *testing.T) {
	bad := map[string]string{
		"bad json":             `{`,
		"not object":           `[]`,
		"negative generated":   `{"generated":-1,"dropped":[]}`,
		"fractional count":     `{"generated":1.5,"dropped":[]}`,
		"exponent count":       `{"generated":1e2,"dropped":[]}`,
		"missing generated":    `{"dropped":[]}`,
		"missing dropped":      `{"generated":1}`,
		"dropped not array":    `{"generated":1,"dropped":{}}`,
		"dropped entry scalar": `{"generated":1,"dropped":["x"]}`,
		"missing input":        `{"generated":1,"dropped":[{"kind":"k","function":"f"}]}`,
		"wrong function type":  `{"generated":1,"dropped":[{"kind":"k","function":1,"input":"x"}]}`,
	}
	for name, raw := range bad {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, DroppedFile), []byte(raw), 0o644); err != nil {
				t.Fatal(err)
			}
			if generated, dropped, ok := ReadDropped(dir); ok || generated != 0 || dropped != nil {
				t.Fatalf("ReadDropped = %d, %#v, %v", generated, dropped, ok)
			}
		})
	}
	if _, _, ok := ReadDropped(t.TempDir()); ok {
		t.Fatal("missing dropped.json was reported present")
	}
}

func TestDropsUsesTheDriverCountBeforeTheFallback(t *testing.T) {
	crate := t.TempDir()
	work := filepath.Join(crate, WorkDir)
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	saved := []DroppedCase{{Kind: Ended, Function: "f", Input: "0123456789abcdef"}}
	if err := WriteDropped(work, 9, saved); err != nil {
		t.Fatal(err)
	}
	recorded := filepath.Join(crate, "cases.jsonl")
	if err := os.WriteFile(recorded, []byte(strings.Repeat("{}\n", 10)), 0o644); err != nil {
		t.Fatal(err)
	}
	generated, dropped := Drops(crate, recorded, 10)
	if generated != 9 || !reflect.DeepEqual(dropped, saved) {
		t.Fatalf("Drops = %d, %#v", generated, dropped)
	}
}

func TestDropsFallsBackToMissingLinesAfterClearingStaleTimeouts(t *testing.T) {
	crate := t.TempDir()
	work := filepath.Join(crate, WorkDir)
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	recorded := filepath.Join(crate, "cases.jsonl")
	if err := os.WriteFile(recorded, []byte(strings.Repeat("{}\n", 8)), 0o644); err != nil {
		t.Fatal(err)
	}
	stale := `[{"fn":"f","args":[1]},{"fn":"f","args":[2]}]`
	if err := os.WriteFile(filepath.Join(work, TimedOutFile), []byte(stale), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, dropped := Drops(crate, recorded, 10); len(dropped) != 0 {
		t.Fatalf("stale timeouts hid the two missing inputs: %#v", dropped)
	}
	if err := ClearTimedOut(work); err != nil {
		t.Fatal(err)
	}
	generated, dropped := Drops(crate, recorded, 10)
	if generated != 10 || len(dropped) != 2 {
		t.Fatalf("Drops after clear = %d, %#v", generated, dropped)
	}
	want := DroppedCase{Kind: NotEncoded, Function: "?", Input: ""}
	for _, item := range dropped {
		if item != want {
			t.Fatalf("unknown dropped item = %#v, want %#v", item, want)
		}
	}
	if err := ClearTimedOut(work); err != nil {
		t.Fatalf("clearing an absent timeout list: %v", err)
	}
}

func TestClearTimedOutRefusesADirectoryAndKeepsIt(t *testing.T) {
	work := t.TempDir()
	path := filepath.Join(work, TimedOutFile)
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	err := ClearTimedOut(work)
	if err == nil || !strings.Contains(err.Error(), "could not be cleared") {
		t.Fatalf("ClearTimedOut error = %v", err)
	}
	if info, statErr := os.Stat(path); statErr != nil || !info.IsDir() {
		t.Fatalf("stale timeout directory was altered: %v, %v", info, statErr)
	}
}
