package recording

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func knownDir(t *testing.T, text string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, KnownDiffsFile), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func knownEntries(t *testing.T, text string) []map[string]any {
	t.Helper()
	entries, err := KnownDiffs(knownDir(t, text))
	if err != nil {
		t.Fatalf("KnownDiffs: %v", err)
	}
	return entries
}

func rawValue(text string) json.RawMessage { return json.RawMessage(text) }

func TestKnownDiffsParsesBOMCommentsAndClasses(t *testing.T) {
	text := "\ufeff// reviewed differences\n\n" +
		`{"fn":"f","args":[1.0],"actual":{"ok":2},"reason":"fixed a bug"}` + "\n" +
		`{"fn":"add","when":"int-beyond-i64","reason":"i64 is enough"}` + "\n"
	dir := knownDir(t, text)
	located, err := KnownDiffsAt(dir)
	if err != nil {
		t.Fatalf("KnownDiffsAt: %v", err)
	}
	if len(located) != 2 || located[0].Line != 3 || located[1].Line != 4 {
		t.Fatalf("KnownDiffsAt = %#v, want entries on lines 3 and 4", located)
	}
	first := located[0].Entry
	if first["fn"] != "f" || first["reason"] != "fixed a bug" {
		t.Fatalf("first entry = %v", first)
	}
	if got := string(first["args"].(json.RawMessage)); got != "[1.0]" {
		t.Fatalf("args = %s, want the original spelling", got)
	}
	if got := string(first["actual"].(json.RawMessage)); got != `{"ok":2}` {
		t.Fatalf("actual = %s", got)
	}
	if got, want := EntryLabel(first), "f([1.0])"; got != want {
		t.Fatalf("EntryLabel = %q, want %q", got, want)
	}
	if got, want := EntryLabel(located[1].Entry), "add when int-beyond-i64"; got != want {
		t.Fatalf("EntryLabel = %q, want %q", got, want)
	}

	entries, err := KnownDiffs(dir)
	if err != nil {
		t.Fatalf("KnownDiffs: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("KnownDiffs returned %d entries", len(entries))
	}
	listed := Listed(entries[0])
	if _, hasActual := listed["actual"]; hasActual {
		t.Fatalf("Listed kept actual: %v", listed)
	}
	if _, hasArgs := listed["args"]; !hasArgs {
		t.Fatalf("Listed dropped args: %v", listed)
	}
	if listed["reason"] != "fixed a bug" {
		t.Fatalf("Listed reason = %v", listed["reason"])
	}
	if when := Listed(entries[1]); len(when) != 3 || when["when"] != IntBeyondI64 {
		t.Fatalf("Listed class entry = %v", when)
	}
}

func TestKnownDiffsValidatesEachLine(t *testing.T) {
	tests := []struct {
		line string
		want []string
	}{
		{`{"fn":"f","args":[1],"actual":2}`, []string{"reason"}},
		{`{"fn":"f","args":[1],"reason":"r"}`, []string{"actual"}},
		{`{"fn":"f","actual":2,"reason":"r"}`, []string{"args"}},
		{`{"args":[1],"actual":2,"reason":"r"}`, []string{"fn"}},
		{`{"fn":"f","when":"big","reason":"r"}`, []string{"`when`", IntBeyondI64}},
		{`{"fn":"f","when":"int-beyond-i64","args":[1],"reason":"r"}`, []string{"`when`", "`args`"}},
		{`{"fn":"f","when":"int-beyond-i64","actual":1,"reason":"r"}`, []string{"`when`", "`actual`"}},
		{`{"when":"int-beyond-i64","reason":"r"}`, []string{"`fn`"}},
		{`{"fn":"f","when":"int-beyond-i64"}`, []string{"reason"}},
		{`{"fn":"f","fn":"g","args":[1],"actual":2,"reason":"r"}`, []string{"not JSON", "duplicate JSON key"}},
		{`{not json}`, []string{"not JSON"}},
	}
	for _, tc := range tests {
		dir := knownDir(t, tc.line+"\n")
		_, err := KnownDiffs(dir)
		if err == nil {
			t.Errorf("KnownDiffs accepted %s", tc.line)
			continue
		}
		for _, want := range tc.want {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error for %s = %q, missing %q", tc.line, err, want)
			}
		}
	}
}

func TestKnownDiffsMissingAndNonUTF8(t *testing.T) {
	entries, err := KnownDiffs(t.TempDir())
	if err != nil || len(entries) != 0 {
		t.Fatalf("missing file = %v, %v", entries, err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, KnownDiffsFile), []byte{0xff, 0xfe, '{'}, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = KnownDiffs(dir)
	if err == nil {
		t.Fatal("invalid UTF-8 was accepted")
	}
	for _, want := range []string{KnownDiffsFile, "not UTF-8"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, missing %q", err, want)
		}
	}
}

func TestEntryLabelFallsBackToCase(t *testing.T) {
	entry := map[string]any{"fn": "f", "case": "#abc123", "reason": "redacted"}
	if got, want := EntryLabel(entry), `f("#abc123")`; got != want {
		t.Fatalf("EntryLabel = %q, want %q", got, want)
	}
	if got, want := EntryLabel(map[string]any{}), "?(null)"; got != want {
		t.Fatalf("EntryLabel(empty) = %q, want %q", got, want)
	}
}

func TestApplyKnownCountsOnlyListedResults(t *testing.T) {
	entries := knownEntries(t,
		`{"fn":"f","args":[1],"actual":{"ok":2},"reason":"fixed a bug"}`+"\n"+
			`{"fn":"f","args":[2],"actual":{"ok":4},"reason":"other result"}`+"\n"+
			`{"fn":"g","args":[],"actual":{"ok":0},"reason":"gone"}`+"\n")
	outcome := DiffOutcome{
		Total:  3,
		Passed: 1,
		Failed: 2,
		Mismatches: []map[string]any{
			{"fn": "f", "args": rawValue("[1]"), "expected": rawValue(`{"ok":1}`), "actual": rawValue(`{"ok":2}`)},
			{"fn": "f", "args": rawValue("[2]"), "expected": rawValue(`{"ok":1}`), "actual": rawValue(`{"ok":3}`)},
		},
	}
	out := ApplyKnown(outcome, entries)
	if out.Passed != 2 || out.Failed != 1 || out.Accepted != 1 {
		t.Fatalf("counts = passed %d, failed %d, accepted %d", out.Passed, out.Failed, out.Accepted)
	}
	if len(out.Mismatches) != 1 || string(out.Mismatches[0]["args"].(json.RawMessage)) != "[2]" {
		t.Fatalf("remaining mismatches = %v", out.Mismatches)
	}
	if len(out.StaleKnown) != 2 {
		t.Fatalf("stale entries = %v", out.StaleKnown)
	}
	if got, want := EntryLabel(out.StaleKnown[0]), "f([2])"; got != want {
		t.Fatalf("stale label = %q, want %q", got, want)
	}

	empty := ApplyKnown(outcome, nil)
	if !reflect.DeepEqual(empty, outcome) {
		t.Fatalf("ApplyKnown with no entries changed the outcome: %#v", empty)
	}
}

func TestApplyKnownChecksListedObjectOrder(t *testing.T) {
	entries := knownEntries(t,
		`{"fn":"f","args":[{"a":1,"b":2}],"actual":{"ok":{"x":1,"y":2}},"reason":"intentional"}`+"\n")
	mismatch := map[string]any{
		"fn":       "f",
		"args":     rawValue(`[{"a":1,"b":2}]`),
		"expected": rawValue(`{"ok":1}`),
		"actual":   rawValue(`{"ok":{"x":1,"y":2}}`),
	}
	apply := func(change func(map[string]any)) DiffOutcome {
		current := make(map[string]any, len(mismatch))
		for key, value := range mismatch {
			current[key] = value
		}
		change(current)
		return ApplyKnown(DiffOutcome{Total: 1, Failed: 1, Mismatches: []map[string]any{current}}, entries)
	}
	accepted := apply(func(map[string]any) {})
	if accepted.Accepted != 1 || accepted.Failed != 0 {
		t.Fatalf("exact entry was not accepted: %#v", accepted)
	}
	reorderedArgs := apply(func(m map[string]any) { m["args"] = rawValue(`[{"b":2,"a":1}]`) })
	if reorderedArgs.Accepted != 0 || len(reorderedArgs.Mismatches) != 1 || len(reorderedArgs.StaleKnown) != 1 {
		t.Fatalf("reordered args were accepted: %#v", reorderedArgs)
	}
	reorderedActual := apply(func(m map[string]any) {
		m["actual"] = rawValue(`{"ok":{"y":2,"x":1}}`)
	})
	if reorderedActual.Accepted != 0 || len(reorderedActual.Mismatches) != 1 {
		t.Fatalf("reordered actual was accepted: %#v", reorderedActual)
	}
}

func TestApplyKnownKeepsSerdeJSONNumberDistinctions(t *testing.T) {
	entries := knownEntries(t, `{"fn":"f","args":[1],"actual":{"ok":1.0},"reason":"float result"}`+"\n")
	obs := func(actual string) DiffOutcome {
		return ApplyKnown(DiffOutcome{
			Total: 1, Failed: 1,
			Mismatches: []map[string]any{{
				"fn": "f", "args": rawValue("[1]"),
				"expected": rawValue(`{"ok":2}`), "actual": rawValue(actual),
			}},
		}, entries)
	}
	if out := obs(`{"ok":1}`); out.Accepted != 0 || len(out.Mismatches) != 1 {
		t.Fatalf("integer 1 matched listed float 1.0: %#v", out)
	}
	if out := obs(`{"ok":1.0}`); out.Accepted != 1 || len(out.Mismatches) != 0 {
		t.Fatalf("listed float 1.0 did not match: %#v", out)
	}
	if out := obs(`{"ok":1e0}`); out.Accepted != 1 || len(out.Mismatches) != 0 {
		t.Fatalf("another spelling of float 1 did not match: %#v", out)
	}
}

func TestApplyKnownCountsEveryRecordedCopy(t *testing.T) {
	entry := knownEntries(t, `{"fn":"f","args":[1],"actual":{"ok":2},"reason":"fixed"}`+"\n")
	mismatch := func() map[string]any {
		return map[string]any{
			"fn": "f", "args": rawValue("[1]"),
			"expected": rawValue(`{"ok":1}`), "actual": rawValue(`{"ok":2}`),
		}
	}
	twice := DiffOutcome{Total: 3, Passed: 1, Failed: 2, Mismatches: []map[string]any{mismatch(), mismatch()}}
	out := ApplyKnown(twice, entry)
	if out.Passed != 3 || out.Failed != 0 || out.Accepted != 2 || len(out.Mismatches) != 0 || len(out.StaleKnown) != 0 {
		t.Fatalf("one entry over two copies = %#v", out)
	}
	out = ApplyKnown(twice, []map[string]any{entry[0], entry[0]})
	if out.Passed != 3 || out.Failed != 0 || out.Accepted != 2 || len(out.StaleKnown) != 0 {
		t.Fatalf("two entries for the same case = %#v", out)
	}
}

func TestApplyKnownDoesNotAcceptMissingResults(t *testing.T) {
	entries := knownEntries(t, `{"fn":"f","args":[1],"actual":{"ok":2},"reason":"fixed"}`+"\n")
	actualMissing := map[string]any{
		"fn": "f", "args": rawValue("[1]"),
		"expected": rawValue(`{"ok":1}`), "actual": rawValue(`{"missing":true}`),
	}
	out := ApplyKnown(DiffOutcome{Total: 2, Failed: 2, Mismatches: []map[string]any{actualMissing}}, entries)
	if out.Accepted != 0 || len(out.Mismatches) != 1 || len(out.StaleKnown) != 1 {
		t.Fatalf("missing actual was accepted: %#v", out)
	}
	listedMissing := map[string]any{
		"fn": "f", "args": rawValue("[1]"),
		"expected": rawValue(`{"ok":1}`), "actual": rawValue(`{"ok":2}`),
	}
	out = ApplyKnown(DiffOutcome{
		Total: 1, Failed: 1, Missing: []string{"f"}, Mismatches: []map[string]any{listedMissing},
	}, entries)
	if out.Accepted != 0 || len(out.Mismatches) != 1 || len(out.StaleKnown) != 1 {
		t.Fatalf("export named missing was accepted: %#v", out)
	}
}

func TestApplyKnownIntBeyondI64(t *testing.T) {
	entries := knownEntries(t, `{"fn":"add","when":"int-beyond-i64","reason":"i64 is enough"}`+"\n")
	mismatch := func(fn, expected string) map[string]any {
		return map[string]any{
			"fn": fn, "args": rawValue("[9223372036854775807,41]"),
			"expected": rawValue(expected), "actual": rawValue(`{"ok":"-1"}`),
		}
	}
	accepted := []string{
		`{"$int":"9223372036854775848"}`,
		`{"ok":{"$int":"9223372036854775848"}}`,
		`{"ok":[1,{"n":{"$int":"-9223372036854775809"}}]}`,
		`{"error":{"$int":"9223372036854775848"}}`,
		`{"ok":{"$int":"9223372036854775848"},"args_after":[1]}`,
		`{"ok":{"stdout":{"$int":"9223372036854775848"}}}`,
		`[{"ok":true},{"ok":{"$int":"9223372036854775848"}}]`,
	}
	for _, expected := range accepted {
		out := ApplyKnown(DiffOutcome{
			Total: 4, Passed: 3, Failed: 1, Mismatches: []map[string]any{mismatch("add", expected)},
		}, entries)
		if out.Passed != 4 || out.Failed != 0 || out.Accepted != 1 || len(out.StaleKnown) != 0 {
			t.Errorf("expected %s was not accepted: %#v", expected, out)
		}
	}
	rejected := []string{
		`5`,
		`{"ok":5}`,
		`{"ok":{"$int":"9223372036854775807"}}`,
		`{"ok":{"$int":"-9223372036854775808"}}`,
		`{"ok":"9223372036854775848"}`,
		`{"ok":{"$int":"9223372036854775848","other":1}}`,
		`{"ok":5,"args_after":[{"$int":"9223372036854775848"}]}`,
		`{"ok":5,"kwargs_after":{"n":{"$int":"9223372036854775848"}}}`,
		`{"ok":5,"stdout":{"$int":"9223372036854775848"}}`,
		`[{"ok":true},{"ok":5}]`,
	}
	for _, expected := range rejected {
		out := ApplyKnown(DiffOutcome{
			Total: 4, Passed: 3, Failed: 1, Mismatches: []map[string]any{mismatch("add", expected)},
		}, entries)
		if out.Passed != 3 || out.Failed != 1 || out.Accepted != 0 || len(out.Mismatches) != 1 || len(out.StaleKnown) != 1 {
			t.Errorf("expected %s was accepted: %#v", expected, out)
		}
	}
	other := ApplyKnown(DiffOutcome{
		Total: 4, Passed: 3, Failed: 1,
		Mismatches: []map[string]any{mismatch("sub", `{"ok":{"$int":"9223372036854775848"}}`)},
	}, entries)
	if other.Accepted != 0 || other.Failed != 1 || len(other.StaleKnown) != 1 {
		t.Fatalf("an entry explained another function: %#v", other)
	}
}
