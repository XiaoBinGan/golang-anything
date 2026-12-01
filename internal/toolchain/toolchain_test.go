package toolchain

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// TestGoUsesTheGOROOTItWasGiven covers the case the package exists for: two installations on one machine, and a `go` on PATH that disagrees with GOROOT fails with "compile:
// version go1.22.5 does not match go tool version go1.26.2", which reads like a broken repository rather than a broken environment.
func TestGoUsesTheGOROOTItWasGiven(t *testing.T) {
	root := t.TempDir()
	name := "go"
	if runtime.GOOS == "windows" {
		name = "go.exe"
	}
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(root, "bin", name)
	if err := os.WriteFile(want, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOROOT", root)
	if got := Go(); got != want {
		t.Errorf("Go() = %q, want %q", got, want)
	}
}

// TestGoFallsBackToPath: a GOROOT that has no go binary must not answer a path that does not exist.
func TestGoFallsBackToPath(t *testing.T) {
	t.Setenv("GOROOT", filepath.Join(t.TempDir(), "empty"))
	if got := Go(); got != "go" {
		t.Errorf("Go() = %q, want the PATH answer", got)
	}
}

// TestTheAnswerRuns — whatever Go() says has to be runnable, or every command fails with a message about a missing binary rather than about the work.
func TestTheAnswerRuns(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the toolchain")
	}
	out, err := exec.Command(Go(), "version").Output()
	if err != nil {
		t.Fatalf("Go() = %q does not run: %v", Go(), err)
	}
	if len(out) == 0 {
		t.Errorf("%s version printed nothing", Go())
	}
}
