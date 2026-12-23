package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestGateRejectsRecordedLiteralTable propagates upstream gate.rs's literals check through the
// real gate path: the port still answers every recorded call correctly, but three recorded
// arguments are also spelled out as constants the original never contains.
func TestGateRejectsRecordedLiteralTable(t *testing.T) {
	repo := t.TempDir()
	crate := filepath.Join(repo, "testdata", "sample", "port-rs")
	copyFixtureTree(t, filepath.Join("testdata", "sample", "port-rs"), crate)
	copyFixtureTree(t, filepath.Join("testdata", "sample", "src", "text.ts"), filepath.Join(repo, "testdata", "sample", "src", "text.ts"))
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module github.com/XiaoBinGan/golang-anything\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	portPath := filepath.Join(crate, "port.go")
	port, err := os.ReadFile(portPath)
	if err != nil {
		t.Fatal(err)
	}
	table := "\nvar recordedArgTable = []string{\"$5 apple\", \"naïve café\", \"cmd --flag | tee\"}\n"
	if err := os.WriteFile(portPath, append(port, []byte(table)...), 0o644); err != nil {
		t.Fatal(err)
	}
	err = runDiff([]string{crate}, true)
	if err == nil || !strings.Contains(err.Error(), "gate: literals: 3 recorded values") {
		t.Fatalf("gate with a recorded-literal table = %v, want the literals failure", err)
	}
}
