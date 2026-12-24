package record

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

func requirePython(t *testing.T) string {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	return python
}

func readPythonCaptureLines(t *testing.T, path string) []map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		var object map[string]any
		if err := json.Unmarshal([]byte(line), &object); err != nil {
			t.Fatalf("capture line is not JSON: %q: %v", line, err)
		}
		out = append(out, object)
	}
	return out
}

func TestPythonCaptureHookCapturesReplayableCallsWithProvenance(t *testing.T) {
	python := requirePython(t)
	dir := t.TempDir()
	unitPath := filepath.Join(dir, "unit_mod.py")
	if err := os.WriteFile(unitPath, []byte(
		"def add(a, b):\n    return a + b\n\n"+
			"def pair(a, b):\n    return [a, b]\n\n"+
			"def kw(a, *, b):\n    return a + b\n\n"+
			"def bad(value):\n    return value\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sitecustomize.py"), []byte(pythonCaptureHook()), 0o644); err != nil {
		t.Fatal(err)
	}
	testPath := filepath.Join(dir, "test_unit.py")
	if err := os.WriteFile(testPath, []byte(
		"import unit_mod\n\n"+
			"def test_add():\n"+
			"    assert unit_mod.add(2, 3) == 5\n"+
			"    unit_mod.add(2, 3)\n"+
			"    assert unit_mod.pair([1, 2], {'x': True}) == [[1, 2], {'x': True}]\n"+
			"    assert unit_mod.kw(1, b=2) == 3\n"+
			"    unit_mod.bad({1, 2})\n\n"+
			"test_add()\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	capture := filepath.Join(dir, "capture.jsonl")
	want, err := json.Marshal(map[string][]string{
		canonicalCapturePath(unitPath): {"add", "pair", "kw", "bad"},
	})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(python, "test_unit.py")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"PYTHONPATH="+dir,
		"GOLANG_ANYTHING_CAPTURE="+capture,
		"GOLANG_ANYTHING_CAPTURE_FUNCS="+string(want),
		"GOLANG_ANYTHING_CAPTURE_MAX_BYTES=1048576",
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("python test failed: %v\n%s", err, output)
	}

	lines := readPythonCaptureLines(t, capture)
	if len(lines) != 2 {
		t.Fatalf("captured %d calls, want 2 (duplicate removed, keyword-only and set calls skipped): %v", len(lines), lines)
	}
	byKey := map[string]map[string]any{}
	for _, line := range lines {
		fn, _ := line["fn"].(string)
		args, _ := json.Marshal(line["args"])
		byKey[fn+string(args)] = line
		if _, has := line["kwargs"]; has {
			t.Fatalf("keyword call was captured: %v", line)
		}
	}
	for _, key := range []string{`add[2,3]`, `pair[[1,2],{"x":true}]`} {
		line, ok := byKey[key]
		if !ok {
			t.Fatalf("missing captured call %s; got %v", key, byKey)
		}
		from, ok := line["from"].(map[string]any)
		if !ok {
			t.Fatalf("%s has no provenance: %v", key, line)
		}
		if from["source"] != "tests" || from["file"] != "test_unit.py" || from["test"] != "test_add" {
			t.Errorf("%s provenance = %v, want source tests, file test_unit.py, test test_add", key, from)
		}
		if lineNo, ok := from["line"].(float64); !ok || lineNo <= 0 {
			t.Errorf("%s provenance line = %v, want a positive test line", key, from["line"])
		}
	}
	if _, found := byKey[`kw[1,2]`]; found {
		t.Fatal("keyword-only call kw(1, b=2) was captured; it cannot be replayed positionally in this port")
	}
}

func TestPythonCaptureHookStopsAtByteCap(t *testing.T) {
	python := requirePython(t)
	dir := t.TempDir()
	unitPath := filepath.Join(dir, "cap_mod.py")
	if err := os.WriteFile(unitPath, []byte("def echo(x):\n    return x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sitecustomize.py"), []byte(pythonCaptureHook()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "run.py"), []byte(
		"import cap_mod\ncap_mod.echo('first')\ncap_mod.echo('second')\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	capture := filepath.Join(dir, "capture.jsonl")
	want, err := json.Marshal(map[string][]string{canonicalCapturePath(unitPath): {"echo"}})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(python, "run.py")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"PYTHONPATH="+dir,
		"GOLANG_ANYTHING_CAPTURE="+capture,
		"GOLANG_ANYTHING_CAPTURE_FUNCS="+string(want),
		"GOLANG_ANYTHING_CAPTURE_MAX_BYTES=1",
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("python run failed: %v\n%s", err, output)
	}
	lines := readPythonCaptureLines(t, capture)
	if len(lines) != 1 {
		t.Fatalf("capture lines = %v, want only the capped marker", lines)
	}
	if lines[0]["__ga_capped"] != true {
		t.Fatalf("capture line = %v, want the capped marker", lines[0])
	}
}

func TestPythonCaptureHookCapturesImportedModule(t *testing.T) {
	python := requirePython(t)
	dir := t.TempDir()
	unitPath := filepath.Join(dir, "early_mod.py")
	if err := os.WriteFile(unitPath, []byte("def bump(x):\n    return x + 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sitecustomize.py"), []byte(pythonCaptureHook()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "run.py"), []byte(
		"import early_mod\nassert early_mod.bump(41) == 42\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	capture := filepath.Join(dir, "capture.jsonl")
	want, err := json.Marshal(map[string][]string{canonicalCapturePath(unitPath): {"bump"}})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(python, "run.py")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"PYTHONPATH="+dir,
		"GOLANG_ANYTHING_CAPTURE="+capture,
		"GOLANG_ANYTHING_CAPTURE_FUNCS="+string(want),
		"GOLANG_ANYTHING_CAPTURE_MAX_BYTES=1048576",
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("python run failed: %v\n%s", err, output)
	}
	lines := readPythonCaptureLines(t, capture)
	if len(lines) != 1 || lines[0]["fn"] != "bump" {
		t.Fatalf("capture lines = %v, want one bump call", lines)
	}
	args, _ := json.Marshal(lines[0]["args"])
	if string(args) != "[41]" {
		t.Fatalf("bump args = %s, want [41]", args)
	}
}

func TestCaptureFromTestsPythonSuiteFeedsSample(t *testing.T) {
	python := requirePython(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "calc.py"), []byte(
		"def add(a, b):\n    return a + b\n\n"+
			"def pair(a, b):\n    return [a, b]\n\n"+
			"def only_set(value):\n    return value\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "test_calc.py"), []byte(
		"import unittest\nimport calc\n\n"+
			"class T(unittest.TestCase):\n"+
			"    def test_add(self):\n"+
			"        self.assertEqual(calc.add(2, 3), 5)\n"+
			"        calc.add(2, 3)\n"+
			"        self.assertEqual(calc.add(1.5, 2.0), 3.5)\n"+
			"        self.assertEqual(calc.pair([1, 2], {'x': True}), [[1, 2], {'x': True}])\n"+
			"        self.assertEqual(calc.add(a=4, b=5), 9)\n"+
			"        calc.only_set({1, 2})\n\n"+
			"if __name__ == '__main__':\n    unittest.main(verbosity=0)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	unit := analyze.Unit{
		ID:    "calc.py",
		Files: []string{"calc.py"},
		Exports: []analyze.Export{
			{Name: "add"}, {Name: "pair"}, {Name: "only_set"},
		},
	}
	var output bytes.Buffer
	cap, err := CaptureFromTests(CaptureOptions{
		CrateDir: dir, Unit: unit,
		Command: []string{python, "-m", "unittest", "-q", "test_calc"},
		Output:  &output,
	})
	if err != nil {
		t.Fatalf("CaptureFromTests: %v\n%s", err, output.String())
	}
	defer os.Remove(cap.Inputs)
	if !cap.TestsPassed {
		t.Fatalf("TestsPassed = false, output:\n%s", output.String())
	}
	if got, want := len(cap.Skipped), 0; got != want {
		t.Errorf("Skipped = %v, want none", cap.Skipped)
	}
	if cap.PerFunction["add"] != 3 || cap.PerFunction["pair"] != 1 {
		t.Errorf("PerFunction = %v, want add:3 pair:1 (duplicate skipped; keyword spellings normalised to positional args)", cap.PerFunction)
	}
	if _, found := cap.PerFunction["only_set"]; found {
		t.Errorf("only_set captured a set argument, which the recorder cannot rebuild: %v", cap.PerFunction)
	}
	lines := readPythonCaptureLines(t, cap.Inputs)
	if len(lines) != 4 {
		t.Fatalf("sampled %d lines, want 4: %v", len(lines), lines)
	}
	for _, line := range lines {
		from, ok := line["from"].(map[string]any)
		if !ok || from["source"] != "tests" {
			t.Errorf("captured line lacks test provenance: %v", line)
			continue
		}
		if from["file"] != "test_calc.py" || from["test"] != "T.test_add" {
			t.Errorf("provenance = %v, want test_calc.py T.test_add", from)
		}
	}
}
