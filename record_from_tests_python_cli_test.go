package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRecordFromTestsCLIPython(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	root := t.TempDir()
	crate := filepath.Join(root, "port")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "calc.py"), []byte(
		"def add(a, b):\n    return a + b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "test_calc.py"), []byte(
		"import calc\n\n"+
			"def test_add():\n"+
			"    assert calc.add(2, 3) == 5\n\n"+
			"test_add()\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := map[string]any{
		"crate":   "pycalc/port",
		"unit":    "calc.py",
		"files":   []string{"calc.py"},
		"exports": []map[string]any{{"name": "add", "params": []string{"any", "any"}, "line": 1, "throw_lines": []int{}}},
	}
	rawManifest, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"), rawManifest, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := runRecord([]string{"--from-tests", crate, "--", python, "test_calc.py"}); err != nil {
		t.Fatalf("record --from-tests Python: %v", err)
	}
	captured := readCLIRecordedCalls(t, filepath.Join(crate, "test-inputs.jsonl"))
	if len(captured) != 1 || captured[0].Fn != "add" || len(captured[0].Args) != 2 ||
		captured[0].Args[0] != float64(2) || captured[0].Args[1] != float64(3) {
		t.Fatalf("captured calls = %+v", captured)
	}
	if captured[0].From["source"] != "tests" || captured[0].From["test"] != "test_add" || captured[0].From["file"] != "test_calc.py" {
		t.Fatalf("captured source = %v", captured[0].From)
	}
	found := false
	for _, call := range readCLIRecordedCalls(t, filepath.Join(crate, "cases.jsonl")) {
		if call.Fn == "add" && len(call.Args) == 2 && call.Args[0] == float64(2) && call.Args[1] == float64(3) &&
			call.From["source"] == "tests" && call.From["test"] == "test_add" && call.From["file"] == "test_calc.py" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("cases.jsonl lacks the recorded call with its test provenance")
	}
}
