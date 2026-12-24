package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeObligationCLIFile(t *testing.T, root, rel, text string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestObligationsCLIServesLedgerEvidenceAndActions(t *testing.T) {
	root := t.TempDir()
	writeObligationCLIFile(t, root, "script.py", "print('x')\n")
	writeObligationCLIFile(t, root, "rust/obligations-source.toml", "lang = \"python\"\nentry = [\"script.py\"]\ncommands = [\"serve\"]\n")
	out, _ := runWith(t, "obligations", root, "--json")
	if !strings.Contains(out, `"schema": "rust-anything/obligations@1"`) || !strings.Contains(out, "command:script.py#serve") {
		t.Fatalf("ledger JSON = %q", out)
	}
	out, _ = runWith(t, "obligations", root, "--evidence")
	if !strings.Contains(out, "Recorded cases for the obligations") || !strings.Contains(out, "command:script.py#serve") {
		t.Fatalf("evidence text = %q", out)
	}
	if err := runObligations([]string{"waive", "command:script.py#serve", "--reason", "covered by the library", "--repo", root}); err != nil {
		t.Fatalf("waive: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "rust", "obligations-decisions.toml")); err != nil {
		t.Fatalf("waive wrote no decisions: %v", err)
	}
	if err := runObligations([]string{"attest", "command", "--reason", "the table is generated", "--repo", root}); err != nil {
		t.Fatalf("attest: %v", err)
	}
	// --check reads the language from the source declaration; a mismatched --lang is refused
	// before the standing runs.
	if err := runObligations([]string{root, "--check", "--lang", "ts"}); err == nil || !strings.Contains(err.Error(), "obligations-source.toml") {
		t.Fatalf("language mismatch error = %v", err)
	}
}
