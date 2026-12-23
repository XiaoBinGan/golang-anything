package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunFuzzReplaysAJournalAndReportsItsFailures(t *testing.T) {
	for _, tool := range []string{"node", "sh", "go"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is needed for the sample fixture: %v", tool, err)
		}
	}
	repo := t.TempDir()
	crate := filepath.Join(repo, "testdata", "sample", "port-rs")
	copyFixtureTree(t, filepath.Join("testdata", "sample", "port-rs"), crate)
	copyFixtureTree(t, filepath.Join("testdata", "sample", "src", "text.ts"), filepath.Join(repo, "testdata", "sample", "src", "text.ts"))
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module github.com/XiaoBinGan/golang-anything\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(crate, "shadow.jsonl")
	if err := os.WriteFile(journal, []byte(`{"fn":"count","args":["__journal_cli__"]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runFuzz([]string{"-journal", journal, crate}); err != nil {
		t.Fatalf("matching journal replay: %v", err)
	}
	if err := runFuzz([]string{"-journal", journal, "-seed", "7", crate}); err == nil ||
		!strings.Contains(err.Error(), "takes no `--generator`, `--seed` or `--time`") {
		t.Fatalf("journal with --seed error = %v, want the option conflict", err)
	}

	port := filepath.Join(crate, "port.go")
	source, err := os.ReadFile(port)
	if err != nil {
		t.Fatal(err)
	}
	const right = "return float64(n), nil"
	if strings.Count(string(source), right) != 1 {
		t.Fatal("sample port no longer has one count return to change")
	}
	if err := os.WriteFile(port, []byte(strings.Replace(string(source), right, "return float64(n + 1000), nil", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runFuzz([]string{"-journal", journal, crate}); err == nil ||
		!strings.Contains(err.Error(), "1 of 1 journaled calls differ (journal "+journal+")") {
		t.Fatalf("failing journal replay error = %v, want the journal mismatch", err)
	}
}
