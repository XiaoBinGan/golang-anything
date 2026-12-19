package bridge

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestScalaPortWrapperCallsPortctl(t *testing.T) {
	if _, err := exec.LookPath("scala-cli"); err != nil {
		t.Skip("scala-cli is not installed")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Port.scala"), []byte(ScalaSource([]string{"twice"})), 0o644); err != nil {
		t.Fatal(err)
	}
	portctl := filepath.Join(dir, "portctl")
	if err := os.WriteFile(portctl, []byte("#!/bin/sh\nread line\nprintf 'ok\\t6\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	runner := "object Main { def main(args: Array[String]): Unit = { println(GoPort.twice(3)) } }\n"
	script := filepath.Join(dir, "run.scala")
	if err := os.WriteFile(script, []byte(runner), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("scala-cli", "run", "--server=false", script, filepath.Join(dir, "Port.scala"))
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "JAVA_HOME=/opt/homebrew/opt/openjdk")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("scala-cli: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[len(lines)-1]) != "6" {
		t.Fatalf("wrapper answered %q, want 6", out)
	}
}
