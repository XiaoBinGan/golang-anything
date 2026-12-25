package diff

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
)

func writeDiffCases(t *testing.T, dir, name, text string) []cases.Case {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	list, err := cases.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func writeDiffKnown(t *testing.T, dir, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "known-diffs.jsonl"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCompareOutcomeAcceptsKnownDifferences(t *testing.T) {
	dir := t.TempDir()
	recorded := writeDiffCases(t, dir, "cases.jsonl", `{"fn":"f","args":[1],"ok":1}`+"\n")
	answers := writeDiffCases(t, dir, "answers.jsonl", `{"fn":"f","args":[1],"ok":2}`+"\n")
	writeDiffKnown(t, dir, `{"fn":"f","args":[1],"actual":{"ok":2},"reason":"the port returns the reviewed value"}`+"\n")
	out, err := CompareOutcome(dir, recorded, answers, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Accepted != 1 || out.Matched != 1 || out.Cases != 1 || len(out.Mismatch) != 0 || len(out.StaleKnown) != 0 {
		t.Fatalf("outcome = %+v", out)
	}
	if !out.Passed() {
		t.Fatalf("an accepted case must pass the diff: %+v", out)
	}
	data, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"accepted":1`) {
		t.Fatalf("JSON lost the accepted count: %s", data)
	}
}

func TestCompareOutcomeKnownDiffNeedsTheExactCallAndResult(t *testing.T) {
	dir := t.TempDir()
	recorded := writeDiffCases(t, dir, "cases.jsonl", `{"fn":"f","args":[{"b":2,"a":1}],"ok":1}`+"\n")
	answers := writeDiffCases(t, dir, "answers.jsonl", `{"fn":"f","args":[{"b":2,"a":1}],"ok":{"y":2,"x":1}}`+"\n")
	writeDiffKnown(t, dir, `{"fn":"f","args":[{"b":2,"a":1}],"actual":{"ok":{"y":2,"x":1}},"reason":"reviewed"}`+"\n")
	out, err := CompareOutcome(dir, recorded, answers, Options{Shown: 5})
	if err != nil {
		t.Fatal(err)
	}
	if out.Accepted != 1 || len(out.Mismatch) != 0 {
		t.Fatalf("the reviewed spelling was not accepted: %+v", out)
	}

	// Reordered arguments are a different reviewed input, and reordered actual fields are a
	// different reviewed answer. Neither may inherit the permission.
	for _, tc := range []struct {
		name, args, actual string
	}{
		{"args order", `[{"a":1,"b":2}]`, `{"ok":{"y":2,"x":1}}`},
		{"actual order", `[{"b":2,"a":1}]`, `{"ok":{"x":1,"y":2}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			recorded := writeDiffCases(t, dir, "cases.jsonl", `{"fn":"f","args":`+tc.args+`,"ok":1}`+"\n")
			answers := writeDiffCases(t, dir, "answers.jsonl", `{"fn":"f","args":`+tc.args+`,"ok":2}`+"\n")
			writeDiffKnown(t, dir, `{"fn":"f","args":`+tc.args+`,"actual":`+tc.actual+`,"reason":"reviewed"}`+"\n")
			out, err := CompareOutcome(dir, recorded, answers, Options{})
			if err != nil {
				t.Fatal(err)
			}
			if out.Accepted != 0 || len(out.Mismatch) != 1 || len(out.StaleKnown) != 1 {
				t.Fatalf("a changed reviewed value was accepted: %+v", out)
			}
		})
	}
}

func TestCompareOutcomeAcceptsKnownDifferenceOutsideShownWindow(t *testing.T) {
	dir := t.TempDir()
	recorded := writeDiffCases(t, dir, "cases.jsonl",
		`{"fn":"f","args":[1],"ok":1}`+"\n"+`{"fn":"f","args":[2],"ok":2}`+"\n"+`{"fn":"f","args":[3],"ok":3}`+"\n")
	answers := writeDiffCases(t, dir, "answers.jsonl",
		`{"fn":"f","args":[1],"ok":9}`+"\n"+`{"fn":"f","args":[2],"ok":8}`+"\n"+`{"fn":"f","args":[3],"ok":7}`+"\n")
	writeDiffKnown(t, dir, `{"fn":"f","args":[3],"actual":{"ok":7},"reason":"reviewed last"}`+"\n")
	out, err := CompareOutcome(dir, recorded, answers, Options{Shown: 1})
	if err != nil {
		t.Fatal(err)
	}
	if out.Accepted != 1 || out.Matched != 1 || len(out.Mismatch) != 1 || !out.Truncated {
		t.Fatalf("accepted entry outside the shown window was lost: %+v", out)
	}
	if out.Mismatch[0].Args[0] != float64(1) {
		t.Fatalf("remaining mismatch = %+v", out.Mismatch[0])
	}
}

func TestCompareOutcomeKnownDiffDoesNotAcceptAMissingExport(t *testing.T) {
	dir := t.TempDir()
	recorded := writeDiffCases(t, dir, "cases.jsonl", `{"fn":"f","args":[1],"ok":1}`+"\n")
	answers := writeDiffCases(t, dir, "answers.jsonl", `{"fn":"f","args":[1],"error":"not ported: f"}`+"\n")
	writeDiffKnown(t, dir, `{"fn":"f","args":[1],"actual":{"ok":2},"reason":"reviewed"}`+"\n")
	out, err := CompareOutcome(dir, recorded, answers, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Accepted != 0 || len(out.Mismatch) != 1 || len(out.StaleKnown) != 1 || len(out.Missing) != 1 {
		t.Fatalf("a missing export was accepted: %+v", out)
	}
}

func TestCompareOutcomeStaleKnownDifferenceIsReported(t *testing.T) {
	dir := t.TempDir()
	recorded := writeDiffCases(t, dir, "cases.jsonl", `{"fn":"f","args":[1],"ok":1}`+"\n")
	answers := writeDiffCases(t, dir, "answers.jsonl", `{"fn":"f","args":[1],"ok":1}`+"\n")
	writeDiffKnown(t, dir, `{"fn":"f","args":[1],"actual":{"ok":2},"reason":"no longer needed"}`+"\n")
	out, err := CompareOutcome(dir, recorded, answers, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Accepted != 0 || len(out.StaleKnown) != 1 {
		t.Fatalf("stale known difference = %+v", out)
	}
	if got := recordingLabel(out.StaleKnown[0]); got != "f([1])" {
		t.Fatalf("stale label = %q", got)
	}
}

func recordingLabel(entry map[string]any) string {
	if fn, ok := entry["fn"].(string); ok {
		if raw, ok := entry["args"]; ok {
			if b, err := json.Marshal(raw); err == nil {
				if rawArgs, ok := raw.(json.RawMessage); ok {
					return fn + "(" + string(rawArgs) + ")"
				}
				return fn + "(" + string(b) + ")"
			}
		}
	}
	return "?"
}

func TestCompareOutcomeRejectsMalformedKnownDifferences(t *testing.T) {
	dir := t.TempDir()
	recorded := writeDiffCases(t, dir, "cases.jsonl", `{"fn":"f","args":[1],"ok":1}`+"\n")
	answers := writeDiffCases(t, dir, "answers.jsonl", `{"fn":"f","args":[1],"ok":1}`+"\n")
	writeDiffKnown(t, dir, `{"fn":"f","args":[1],"reason":"no actual"}`+"\n")
	if _, err := CompareOutcome(dir, recorded, answers, Options{}); err == nil || !strings.Contains(err.Error(), "known-diffs.jsonl") {
		t.Fatalf("malformed known-diffs.jsonl err = %v", err)
	}
}
