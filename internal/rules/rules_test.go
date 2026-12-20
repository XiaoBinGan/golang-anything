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

func TestReadDoesNotCreateRulesFile(t *testing.T) {
	dir := t.TempDir()
	out, err := Add(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Rules) != 0 || len(out.Added) != 0 {
		t.Fatalf("outcome = %+v", out)
	}
	if _, err := os.Stat(File(dir)); !os.IsNotExist(err) {
		t.Fatalf("reading rules created %s (err=%v)", File(dir), err)
	}
	if got, err := Read(dir); err != nil || len(got) != 0 {
		t.Fatalf("Read = %v, %v", got, err)
	}
	if _, err := os.Stat(File(dir)); !os.IsNotExist(err) {
		t.Fatalf("Read created %s (err=%v)", File(dir), err)
	}
}

func TestAddRejectsEmptyRule(t *testing.T) {
	dir := t.TempDir()
	if _, err := Add(dir, []string{"keep zero", "   "}); err == nil {
		t.Fatal("Add accepted an empty rule")
	}
	if _, err := os.Stat(File(dir)); !os.IsNotExist(err) {
		t.Fatalf("a rejected add wrote %s", File(dir))
	}
}
