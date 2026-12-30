package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestLeanAnalyzeMatchesEngine verifies the lean analyze binary used by the dispatcher produces
// the same JSON report, text report and usage errors as the full engine.
func TestLeanAnalyzeMatchesEngine(t *testing.T) {
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	lean := filepath.Join(root, "bin", "golang-anything-analyze")
	engine := filepath.Join(root, "bin", "golang-anything-cgo")
	if _, err := os.Stat(lean); err != nil {
		t.Skip("lean analyze binary is not built")
	}
	if _, err := os.Stat(engine); err != nil {
		t.Skip("cgo engine binary is not built")
	}
	fixture := filepath.Join(root, "benchmarks", "fixtures", "ts-calc")
	for _, args := range [][]string{
		{"analyze", "--json", fixture},
		{"analyze", fixture},
		{"analyze", "--json", "--lang", "klingon", fixture},
		{"analyze", "--detail", "summary", fixture},
	} {
		gotLean, errLean := exec.Command(lean, args...).CombinedOutput()
		gotEngine, errEngine := exec.Command(engine, args...).CombinedOutput()
		if (errLean == nil) != (errEngine == nil) {
			t.Fatalf("args %v: lean error %v, engine error %v", args, errLean, errEngine)
		}
		normalize := func(s string) string {
			return strings.ReplaceAll(string(s), root, "<ROOT>")
		}
		if normalize(string(gotLean)) != normalize(string(gotEngine)) {
			t.Fatalf("args %v: lean output differs from engine\nlean:\n%s\nengine:\n%s", args, gotLean, gotEngine)
		}
	}
}
