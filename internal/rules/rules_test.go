package rules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAddDeduplicatesAndWrites(t *testing.T) {
	dir := t.TempDir()
	out, err := Add(dir, []string{"keep  zero", "keep zero"})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Added) != 1 || len(out.Skipped) != 1 {
		t.Fatalf("outcome = %+v", out)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "RULES.md"))
	if !strings.Contains(string(raw), "- keep zero\n") {
		t.Fatalf("file = %s", raw)
	}
	got, _ := Read(dir)
	if len(got) != 1 || got[0] != "keep zero" {
		t.Fatalf("rules = %v", got)
	}
}
