package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/pin"
)

// A failed record must put the manifest and pinned-clock settings back. Saving them before the
// recorder starts is what lets a later gate trust the old recording instead of half a new policy.
func TestRunRecordRestoresSettingsAfterAFailedRecording(t *testing.T) {
	repo := t.TempDir()
	crate := filepath.Join(repo, "go-ports", "unit-go")
	if err := os.MkdirAll(filepath.Join(repo, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "src", "unit.ts"),
		[]byte("export function clock(n: number): number { return n }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := map[string]any{
		"schema": "golang-anything/port@1",
		"unit":   "src/unit.ts",
		"crate":  "example.com/record-settings/unit-go",
		"files":  []string{"src/unit.ts"},
		"exports": []map[string]any{{
			"name": "clock", "params": []string{"number"}, "returns": "number", "line": 1,
			"throw_lines": []int{}, "blocked": "", "receiver": "",
		}},
	}
	manifestPath := filepath.Join(crate, "golang-anything.json")
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifestPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	// No recorder on PATH: record.Run validates the crate and writes pinned.json, then the
	// unfinished recorder fails. The pinned files must not outlive that failure.
	t.Setenv("PATH", t.TempDir())
	err = runRecord([]string{"--pin-clock", crate})
	if err == nil {
		t.Fatal("record succeeded without a recorder on PATH")
	}
	if !strings.Contains(err.Error(), "recording failed") {
		t.Fatalf("record error = %v, want the recorder failure", err)
	}
	for _, name := range []string{pin.File, pin.Helper} {
		if _, statErr := os.Stat(filepath.Join(crate, filepath.FromSlash(name))); !os.IsNotExist(statErr) {
			t.Fatalf("%s survived a failed record: %v", name, statErr)
		}
	}
	got, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(raw) {
		t.Fatalf("failed record changed golang-anything.json:\n%s", got)
	}
}
