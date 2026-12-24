package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/recording"
)

type cliRecordedCall struct {
	Fn   string         `json:"fn"`
	Args []any          `json:"args"`
	From map[string]any `json:"from"`
}

func readCLIRecordedCalls(t *testing.T, path string) []cliRecordedCall {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []cliRecordedCall
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		var call cliRecordedCall
		if err := json.Unmarshal([]byte(line), &call); err != nil {
			t.Fatalf("%s: %v: %s", path, err, line)
		}
		out = append(out, call)
	}
	return out
}

func TestRecordFromTestsCLI(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain is not installed")
	}
	root := t.TempDir()
	crate := filepath.Join(root, "port")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	const calc = `package calc

func Add(a, b int) int { return a + b }
`
	const testSource = `package calc
import "testing"
func TestAdd(t *testing.T) {
	if Add(21, 21) != 42 {
		t.Fatal("bad sum")
	}
}
`
	for name, body := range map[string]string{
		"go.mod":       "module example.com/clirecord\n\ngo 1.21\n",
		"calc.go":      calc,
		"calc_test.go": testSource,
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	manifest := map[string]any{
		"crate": "example.com/clirecord/port",
		"unit":  ".",
		"files": []string{"calc.go"},
		"exports": []map[string]any{{
			"name": "Add", "params": []string{"int", "int"}, "returns": "int", "line": 3,
			"throw_lines": []int{},
		}},
	}
	rawManifest, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"), rawManifest, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := runRecord([]string{"--from-tests"}); err == nil || !strings.Contains(err.Error(), "test command after `--`") {
		t.Fatalf("--from-tests without a command: %v", err)
	}
	if err := runRecord([]string{"--", "go", "test", "./..."}); err == nil || !strings.Contains(err.Error(), "add the flag") {
		t.Fatalf("a command after -- without --from-tests: %v", err)
	}
	if err := runRecord([]string{"--from-tests", crate, "--", "go", "test", "./..."}); err != nil {
		t.Fatalf("record --from-tests: %v", err)
	}

	inputs, err := os.ReadFile(filepath.Join(crate, "test-inputs.jsonl"))
	if err != nil {
		t.Fatalf("test-inputs.jsonl: %v", err)
	}
	if !strings.Contains(string(inputs), `"fn":"Add"`) || !strings.Contains(string(inputs), `"test":"TestAdd"`) {
		t.Fatalf("captured test inputs lack the call or its test source:\n%s", inputs)
	}
	captured := readCLIRecordedCalls(t, filepath.Join(crate, "test-inputs.jsonl"))
	if len(captured) != 1 || captured[0].Fn != "Add" || len(captured[0].Args) != 2 ||
		captured[0].Args[0] != float64(21) || captured[0].Args[1] != float64(21) {
		t.Fatalf("captured calls = %+v", captured)
	}
	if captured[0].From["source"] != "tests" || captured[0].From["test"] != "TestAdd" || captured[0].From["file"] != "calc_test.go" {
		t.Fatalf("captured source = %v", captured[0].From)
	}

	cases := readCLIRecordedCalls(t, filepath.Join(crate, "cases.jsonl"))
	found := false
	for _, call := range cases {
		if call.Fn == "Add" && len(call.Args) == 2 && call.Args[0] == float64(21) && call.Args[1] == float64(21) &&
			call.From["source"] == "tests" && call.From["test"] == "TestAdd" && call.From["file"] == "calc_test.go" {
			found = true
		}
	}
	if !found {
		t.Fatalf("cases.jsonl lacks the captured call with its test source:\n%+v", cases)
	}
	metaRaw, err := os.ReadFile(filepath.Join(crate, "recorded-from.json"))
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if err := json.Unmarshal(metaRaw, &meta); err != nil {
		t.Fatal(err)
	}
	if meta[recording.SourcesKeptField] != true {
		t.Fatalf("recorded-from.json did not mark kept sources: %s", metaRaw)
	}
	if got, err := os.ReadFile(filepath.Join(root, "calc.go")); err != nil || string(got) != calc {
		t.Fatalf("source changed during CLI recording: err=%v\n%s", err, got)
	}
	if _, err := os.Stat(filepath.Join(root, "golang_anything_capture.go")); !os.IsNotExist(err) {
		t.Fatalf("CLI recording left an instrumented source behind: %v", err)
	}
}
