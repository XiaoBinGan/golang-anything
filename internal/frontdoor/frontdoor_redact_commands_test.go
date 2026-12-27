package frontdoor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScaffoldExplicitCommandsSkipRecordedInference(t *testing.T) {
	dir := repo(t)
	out, err := Scaffold(Options{Repo: dir, Name: "prog", Commands: []string{"status", "--version", "status"}})
	if err != nil {
		t.Fatalf("Scaffold: %v", err)
	}
	if len(out.Commands) != 2 || out.Commands[0].Key != "status" || out.Commands[1].Key != "--version" {
		t.Fatalf("explicit commands = %+v, want status and --version once each", out.Commands)
	}
	table, err := os.ReadFile(filepath.Join(out.Dir, "commands.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(table), `{key: "status", argv: []string{"status"}`) {
		t.Errorf("explicit status command is missing:\n%s", table)
	}
	if strings.Contains(string(table), `{key: "--count a b"`) {
		t.Errorf("recorded command inference was not skipped:\n%s", table)
	}
}

func TestScaffoldExplicitCommandsDoNotApplyToALibrary(t *testing.T) {
	if _, err := Scaffold(Options{Repo: t.TempDir(), Library: true, Commands: []string{"status"}}); err == nil || !strings.Contains(err.Error(), "explicit commands") {
		t.Fatalf("library with explicit commands error = %v", err)
	}
}

func TestRedactLibraryReplayHidesCasesArgumentsAndDetail(t *testing.T) {
	out := LibraryReplayOutcome{Failures: []LibraryReplayFailure{{
		Case: "secret-unit: SECRET",
		Args: []string{"token=SECRET", "/private/path"},
		Problems: []LibraryReplayProblem{{
			Field: "result", Detail: "- SECRET\n+ other SECRET\n",
		}},
	}}}
	got := redactLibraryReplay(out)
	if len(got.Failures) != 1 {
		t.Fatalf("failure count = %d", len(got.Failures))
	}
	failure := got.Failures[0]
	if strings.Contains(failure.Case, "SECRET") || len(failure.Case) != 16 {
		t.Errorf("redacted case = %q, want a 16-digit hash", failure.Case)
	}
	if len(failure.Args) != 1 || len(failure.Args[0]) != 16 || strings.Contains(failure.Args[0], "SECRET") {
		t.Errorf("redacted args = %v, want one hash", failure.Args)
	}
	if failure.Problems[0].Detail != "shape differs\n" || failure.Problems[0].Field != "result" {
		t.Errorf("redacted problem = %+v", failure.Problems[0])
	}
}

func TestWireGeneratesLocalPortGlueThatBuilds(t *testing.T) {
	dir := repo(t)
	out, err := Scaffold(Options{Repo: dir, Name: "prog"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Wire(out.Dir, "--version", "runVersion", "", "example.com/prog/go-app/portstore", "Run"); err != nil {
		t.Fatalf("Wire: %v", err)
	}
	glue, err := os.ReadFile(filepath.Join(out.Dir, "portstore", "glue.go"))
	if err != nil {
		t.Fatalf("local port glue was not generated: %v", err)
	}
	if !strings.Contains(string(glue), "func Call(name string, args []any) (string, error)") ||
		!strings.Contains(string(glue), "not implemented") {
		t.Fatalf("generated glue is not the Call stub:\n%s", glue)
	}
	// A second wiring must keep the package and its user-edited file intact.
	custom := strings.Replace(string(glue), "return \"\", fmt.Errorf", "return \"custom\", fmt.Errorf", 1)
	if err := os.WriteFile(filepath.Join(out.Dir, "portstore", "glue.go"), []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Wire(out.Dir, "--count a b", "runCount", "", "example.com/prog/go-app/portstore", "Run"); err != nil {
		t.Fatalf("second Wire: %v", err)
	}
	kept, err := os.ReadFile(filepath.Join(out.Dir, "portstore", "glue.go"))
	if err != nil || string(kept) != custom {
		t.Fatalf("second Wire replaced the user's glue: %q, %v", kept, err)
	}
	if _, err := BuildFrontDoorBinary(out.Dir, "prog"); err != nil {
		t.Fatalf("wired front door does not build with its generated glue: %v", err)
	}
}
