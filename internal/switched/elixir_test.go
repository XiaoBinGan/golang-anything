package switched

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/bridge"
)

func TestElixirTakeoverWrapsAndRestores(t *testing.T) {
	dir := t.TempDir()
	unit := filepath.Join(dir, "calc.ex")
	original := "defmodule Calc do\n  def twice(n), do: n * 2\nend\n"
	if err := os.WriteFile(unit, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "port.exs"), []byte(bridge.ElixirSource([]string{"twice"})), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "portctl"), []byte("#!/bin/sh\nread line\nprintf '{\"ok\":16}\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	opts := Options{CrateDir: dir, Unit: "calc.ex", Crate: "example.com/calc", Exports: []string{"twice"}, Params: map[string][]string{"twice": {"number"}}}
	path, err := Enable(opts)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "defoverridable twice: 1") || !strings.Contains(string(raw), "GoPort.twice(a1)") {
		t.Fatalf("enabled file = %s", raw)
	}
	if _, err := exec.LookPath("elixir"); err == nil {
		runner := filepath.Join(dir, "run.exs")
		if err := os.WriteFile(runner, []byte("Code.require_file(\"calc.ex\")\nIO.write(Calc.twice(3))\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("elixir", runner)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("elixir: %v\n%s", err, out)
		}
		if strings.TrimSpace(string(out)) != "16" {
			t.Fatalf("enabled calc answered %q, want 16", out)
		}
	}
	if _, _, err := Disable(dir, "calc.ex", "example.com/calc"); err != nil {
		t.Fatal(err)
	}
	back, _ := os.ReadFile(unit)
	if string(back) != original {
		t.Fatalf("disable did not restore bytes:\n%s", back)
	}
}
