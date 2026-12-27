package record

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLimitGeneratedCasesKeepsCountPerFunctionAndAllSourcedCases(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cases.jsonl")
	lines := []string{
		`{"fn":"g","args":[1],"ok":1}`,
		`{"fn":"g","args":[2],"ok":2}`,
		`{"fn":"g","args":[3],"ok":3}`,
		`{"fn":"h","args":[1],"ok":1}`,
		`{"fn":"g","args":[9],"ok":9,"from":{"source":"inputs"}}`,
		`{"fn":"g","args":[10],"ok":10,"from":{"source":"fuzz"}}`,
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	kept, err := limitGeneratedCases(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	// First generated case of each function, plus both sourced cases.
	if len(kept) != 4 {
		t.Fatalf("kept %d cases, want 4: %+v", len(kept), kept)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{`"args":[1]`, `"args":[9]`, `"args":[10]`} {
		if !strings.Contains(text, want) {
			t.Errorf("rewritten cases lack %s:\n%s", want, text)
		}
	}
	if strings.Contains(text, `"args":[2]`) || strings.Contains(text, `"args":[3]`) {
		t.Errorf("rewritten cases kept a generated case past the limit:\n%s", text)
	}
}
