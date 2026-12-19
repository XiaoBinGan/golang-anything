package switched

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/bridge"
)

func TestScalaTakeoverWrapsAndRestores(t *testing.T) {
	if _, err := exec.LookPath("scala-cli"); err != nil {
		t.Skip("scala-cli is not installed")
	}
	dir := t.TempDir()
	unit := filepath.Join(dir, "Calc.scala")
	original := "object Calc {\n  def twice(n: Int): Int = n * 2\n}\n"
	if err := os.WriteFile(unit, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Port.scala"), []byte(bridge.ScalaSource([]string{"twice"})), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "portctl"), []byte("#!/bin/sh\nread line\nprintf 'ok\\t16\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	opts := Options{CrateDir: dir, Unit: "Calc.scala", Crate: "example.com/calc", Exports: []string{"twice"}, Params: map[string][]string{"twice": {"Int"}}, Returns: map[string]string{"twice": "Int"}}
	path, err := Enable(opts)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "def twice(a0: Int): Int = GoPort.twice(a0).toInt") {
		t.Fatalf("enabled file = %s", raw)
	}
	runner := "object Run { def main(args: Array[String]): Unit = println(Calc.twice(3)) }\n"
	runFile := filepath.Join(dir, "Run.scala")
	if err := os.WriteFile(runFile, []byte(runner), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("scala-cli", "run", "--server=false", unit, filepath.Join(dir, "Port.scala"), runFile)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "JAVA_HOME=/opt/homebrew/opt/openjdk")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("scala-cli: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[len(lines)-1]) != "16" {
		t.Fatalf("enabled calc answered %q, want 16", out)
	}
	if _, _, err := Disable(dir, "Calc.scala", "example.com/calc"); err != nil {
		t.Fatal(err)
	}
	back, _ := os.ReadFile(unit)
	if string(back) != original {
		t.Fatalf("disable did not restore bytes:\n%s", back)
	}
}
