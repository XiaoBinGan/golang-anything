package bridge

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestElixirPortWrapperCallsPortctl(t *testing.T) {
	if _, err := exec.LookPath("elixir"); err != nil {
		t.Skip("elixir is not installed")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "port.exs"), []byte(ElixirSource([]string{"twice"})), 0o644); err != nil {
		t.Fatal(err)
	}
	portctl := filepath.Join(dir, "portctl")
	if err := os.WriteFile(portctl, []byte("#!/bin/sh\ncat >/dev/null\nprintf '{\"ok\":6}\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	runner := "Code.require_file(\"port.exs\")\nIO.write(GoPort.twice(3))\n"
	script := filepath.Join(dir, "run.exs")
	if err := os.WriteFile(script, []byte(runner), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("elixir", script)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("elixir: %v\n%s", err, out)
	}
	if strings.TrimSpace(string(out)) != "6" {
		t.Fatalf("wrapper answered %q, want 6", out)
	}
}
