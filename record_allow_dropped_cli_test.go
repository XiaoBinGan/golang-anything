package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The host CLI accepts lost inputs only up to its explicit allowance. Without the flag, or with
// too small an allowance, the old cases.jsonl survives; with enough allowance the recording is
// installed and recorded-from.json carries the generated and dropped counts.
func TestRecordCLIAllowDroppedHost(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "spin.py"), []byte(
		"def spin(n: int) -> int:\n    if n == 1000000:\n        while True:\n            pass\n    return n + 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	crate := filepath.Join(root, "port")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := map[string]any{
		"schema": "golang-anything/port@1", "unit": "spin.py", "crate": "pyspin/port",
		"files":   []string{"spin.py"},
		"exports": []map[string]any{{"name": "spin", "params": []string{"int"}, "returns": "int", "line": 1, "throw_lines": []int{}}},
	}
	rawManifest, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"), rawManifest, 0o644); err != nil {
		t.Fatal(err)
	}
	old := []byte(`{"fn":"old","args":[7],"ok":8}` + "\n")
	if err := os.WriteFile(filepath.Join(crate, "cases.jsonl"), old, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOLANG_ANYTHING_CASE_TIMEOUT", "0.2")
	t.Setenv("RUST_ANYTHING_CASE_TIMEOUT", "")
	if err := runRecord([]string{crate}); err == nil || !strings.Contains(err.Error(), "--allow-dropped 1") {
		t.Fatalf("record without allowance = %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(crate, "cases.jsonl")); err != nil || string(got) != string(old) {
		t.Fatalf("failed record changed the old recording: %q, %v", got, err)
	}
	if err := runRecord([]string{"--allow-dropped", "1", crate}); err != nil {
		t.Fatalf("record --allow-dropped 1: %v", err)
	}
	rawMeta, err := os.ReadFile(filepath.Join(crate, "recorded-from.json"))
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if err := json.Unmarshal(rawMeta, &meta); err != nil {
		t.Fatal(err)
	}
	if dropped, _ := meta["dropped"].(float64); dropped != 1 {
		t.Fatalf("recorded-from dropped = %v, want 1: %s", meta["dropped"], rawMeta)
	}
	if generated, _ := meta["generated"].(float64); generated <= 1 {
		t.Fatalf("recorded-from generated = %v, want more than the one dropped input: %s", meta["generated"], rawMeta)
	}
}
