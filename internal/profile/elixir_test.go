package profile

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestElixirProfilerFindsHotFunction(t *testing.T) {
	elixir, err := exec.LookPath("elixir")
	if err != nil {
		t.Skip("elixir is not installed")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "hot.exs")
	src := "defmodule Hot do\n  def twice(n), do: n * 2\nend\nfor i <- 1..2000, do: Hot.twice(i)\n"
	if err := os.WriteFile(script, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := Run(Options{Repo: dir, Command: []string{elixir, script}, Top: 5})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range rep.Hot {
		if h.Function == "twice" && h.File == "hot.exs" {
			return
		}
	}
	t.Fatalf("profile did not report twice in hot.exs: %+v", rep.Hot)
}
