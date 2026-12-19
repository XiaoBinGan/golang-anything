package record

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
)

func TestElixirBenchSourceTimesCalls(t *testing.T) {
	if _, err := exec.LookPath("elixir"); err != nil {
		t.Skip("elixir is not installed")
	}
	dir := t.TempDir()
	unit := filepath.Join(dir, "calc.ex")
	if err := os.WriteFile(unit, []byte("defmodule Calc do\n  def twice(n), do: n * 2\nend\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "bench.jsonl")
	src := ElixirBenchSource(unit, []cases.Case{{Fn: "twice", Args: []any{float64(3)}}}, 10, 2, map[string]string{"twice": "Calc.twice"})
	script := filepath.Join(dir, "bench.exs")
	if err := os.WriteFile(script, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, err := exec.Command("elixir", script, out).CombinedOutput(); err != nil {
		t.Fatalf("elixir: %v\n%s", err, b)
	}
	raw, _ := os.ReadFile(out)
	if !strings.Contains(string(raw), `"name":"twice"`) || !strings.Contains(string(raw), `"ns":`) {
		t.Fatalf("bench output = %s", raw)
	}
}
