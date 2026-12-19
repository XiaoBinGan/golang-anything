package record

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

func TestElixirRecorderRunsModuleFunction(t *testing.T) {
	if _, err := exec.LookPath("elixir"); err != nil {
		t.Skip("elixir is not installed")
	}
	dir := t.TempDir()
	unit := "defmodule Calc do\n  def twice(n), do: n * 2\nend\n"
	if err := os.WriteFile(filepath.Join(dir, "calc.ex"), []byte(unit), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := `{"unit":"calc.ex","crate":"example.com/calc","files":["calc.ex"],"exports":[{"name":"twice","params":["number"],"returns":"number","line":2,"blocked":"","receiver":"Calc"}]}`
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	u := analyze.Unit{ID: "calc.ex", Files: []string{"calc.ex"}, Exports: []analyze.Export{{Name: "twice", Method: true, Receiver: "Calc", Params: []ts.Param{{Name: "n", Type: "number"}}, Returns: "number", Line: 2}}}
	sum, err := Run(Options{CrateDir: dir, Unit: u})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if sum.Cases == 0 {
		t.Fatalf("no cases recorded")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"fn":"twice"`) || !strings.Contains(string(raw), `"ok":`) {
		t.Fatalf("unexpected cases: %s", raw)
	}
	cov, err := os.ReadFile(filepath.Join(dir, "coverage.json"))
	if err != nil {
		t.Fatalf("coverage: %v", err)
	}
	if !strings.Contains(string(cov), `"measured": true`) {
		t.Fatalf("unexpected coverage: %s", cov)
	}
}

func TestElixirAnswersSourceRunsSuppliedCalls(t *testing.T) {
	if _, err := exec.LookPath("elixir"); err != nil {
		t.Skip("elixir is not installed")
	}
	dir := t.TempDir()
	unit := filepath.Join(dir, "calc.ex")
	if err := os.WriteFile(unit, []byte("defmodule Calc do\n  def twice(n), do: n * 2\nend\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out.jsonl")
	script := filepath.Join(dir, "answers.exs")
	src := ElixirAnswersSource(unit, []ElixirCall{{Fn: "twice", Path: "Calc.twice", Args: []any{float64(3)}, Types: []string{"number"}}})
	if err := os.WriteFile(script, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, err := exec.Command("elixir", script, out).CombinedOutput(); err != nil {
		t.Fatalf("elixir: %v\n%s", err, b)
	}
	raw, _ := os.ReadFile(out)
	if !strings.Contains(string(raw), `"ok":6`) {
		t.Fatalf("answers = %s", raw)
	}
}
