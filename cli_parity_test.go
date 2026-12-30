package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Command help goes to stdout with status 0, like clap's DisplayHelp. The single usage constant is
// still the source, so a command line cannot drift from --help.
func TestCommandHelpPrintsToStdout(t *testing.T) {
	for _, tc := range []struct {
		args    []string
		command string
	}{
		{[]string{"analyze", "--help"}, "analyze"},
		{[]string{"gate", "-h"}, "gate"},
		{[]string{"help", "gate"}, "gate"},
		{[]string{"app", "record", "--help"}, "app record"},
		{[]string{"app", "record", "-h"}, "app record"},
		{[]string{"help", "app", "inspect"}, "app inspect"},
	} {
		out, errOut := runWith(t, tc.args...)
		if strings.TrimSpace(errOut) != "" {
			t.Errorf("%v help wrote to stderr: %q", tc.args, errOut)
		}
		if !strings.Contains(out, "Usage:") || !strings.Contains(out, "golang-anything "+tc.command) {
			t.Errorf("%v help = %q, want usage for %s on stdout", tc.args, out, tc.command)
		}
	}
}

// A --help after the standalone -- separator belongs to a workload, not to this tool.
func TestCommandHelpStopsAtDoubleDash(t *testing.T) {
	if _, ok := requestedCommandHelp([]string{"profile", "repo", "--", "python3", "--help"}); ok {
		t.Error("requestedCommandHelp treated a workload's --help as command help")
	}
	if _, ok := requestedCommandHelp([]string{"profile", "--help", "repo"}); !ok {
		t.Error("requestedCommandHelp missed a flag before the positional")
	}
}

// A folder argument left out means the current folder, as every upstream default_value = "." does.
func TestCommandsUseCurrentFolderWhenTheDirectoryIsOmitted(t *testing.T) {
	t.Chdir(t.TempDir())
	checks := []struct {
		name string
		run  func() error
	}{
		{"build", func() error { return runBuild(nil) }},
		{"mutate", func() error { return runMutate(nil) }},
		{"equiv", func() error { return runEquiv(nil) }},
		{"refresh", func() error { return runRefresh(nil) }},
		{"enable", func() error { return runEnable(nil) }},
		{"disable", func() error { return runDisable(nil) }},
		{"shadow", func() error { return runShadow(nil, false) }},
		{"coverage", func() error { return runCoverage(nil) }},
		{"log", func() error { return runLog(nil) }},
		{"map", func() error { return runMap([]string{"--dry-run"}) }},
		{"clean", func() error { return runClean(nil) }},
		{"app record", func() error { return runAppRecord(nil) }},
		{"app replay", func() error { return runAppReplay(nil) }},
	}
	for _, tc := range checks {
		err := tc.run()
		if err != nil && (strings.Contains(err.Error(), "takes one") || strings.Contains(err.Error(), "takes at most one")) {
			t.Errorf("%s without a folder still demanded one: %v", tc.name, err)
		}
	}
}

// --detail narrows a JSON delivery; upstream requires --json for it, and clap reports that as a
// usage error (exit 2), not as a failed analysis.
func TestAnalyzeDetailRequiresJSON(t *testing.T) {
	err := runAnalyze([]string{"--detail", "summary", t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "--detail requires --json") {
		t.Fatalf("analyze --detail without --json error = %v", err)
	}
	var usage usageError
	if !errors.As(err, &usage) {
		t.Errorf("analyze --detail error = %T, want a usageError", err)
	}
}

// --history is a terminal report and --json-events a live stream; upstream declares them conflicts.
func TestGateHistoryAndJSONEventsConflict(t *testing.T) {
	err := runDiff([]string{"--history", "--json-events", t.TempDir()}, true)
	if err == nil || !strings.Contains(err.Error(), "cannot be combined") {
		t.Fatalf("gate --history --json-events error = %v", err)
	}
	var usage usageError
	if !errors.As(err, &usage) {
		t.Errorf("gate conflict error = %T, want a usageError", err)
	}
}

// The process-level contract clap exposes: help is status 0 on stdout, a bad or unknown flag and an
// unknown subcommand are status 2 on stderr, and -V answers version.
func TestCLIProcessExitStatuses(t *testing.T) {
	for _, tc := range []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{"help", []string{"--help"}, 0, "golang-anything", ""},
		{"command help", []string{"analyze", "--help"}, 0, "golang-anything analyze", ""},
		{"version short", []string{"-V"}, 0, "golang-anything ", ""},
		{"unknown subcommand", []string{"nonsense"}, 2, "", "unrecognized subcommand"},
		{"unknown subcommand help", []string{"nonsense", "--help"}, 2, "", "unrecognized subcommand"},
		{"unknown flag", []string{"analyze", "--bogus"}, 2, "", "flag provided but not defined"},
		{"flag conflict", []string{"analyze", "--detail", "summary"}, 2, "", "--detail requires --json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestCLIProcessHelper$")
			cmd.Env = append(os.Environ(), "GA_CLI_PROCESS=1", "GA_CLI_ARGS="+strings.Join(tc.args, "\x1f"))
			var stdout, stderr strings.Builder
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err := cmd.Run()
			code := 0
			if exitErr, ok := err.(*exec.ExitError); ok {
				code = exitErr.ExitCode()
			} else if err != nil {
				t.Fatalf("run helper: %v", err)
			}
			if code != tc.wantCode {
				t.Errorf("exit code = %d, want %d; stdout=%q stderr=%q", code, tc.wantCode, stdout.String(), stderr.String())
			}
			if tc.wantStdout != "" && !strings.Contains(stdout.String(), tc.wantStdout) {
				t.Errorf("stdout = %q, want %q", stdout.String(), tc.wantStdout)
			}
			if tc.wantStdout == "" && stdout.Len() != 0 {
				t.Errorf("stdout = %q, want empty", stdout.String())
			}
			if tc.wantStderr != "" && !strings.Contains(stderr.String(), tc.wantStderr) {
				t.Errorf("stderr = %q, want %q", stderr.String(), tc.wantStderr)
			}
			if tc.wantStderr == "" && stderr.Len() != 0 {
				t.Errorf("stderr = %q, want empty", stderr.String())
			}
		})
	}
}

// TestCLIProcessHelper is not a test: it runs main() in a child process so the test can see the
// exit status and the two streams exactly as a user's shell does.
func TestCLIProcessHelper(t *testing.T) {
	if os.Getenv("GA_CLI_PROCESS") != "1" {
		return
	}
	args := strings.Split(os.Getenv("GA_CLI_ARGS"), "\x1f")
	os.Args = append([]string{"golang-anything"}, args...)
	main()
	// main returns normally after a successful command. Exit here so the test binary does not
	// append its own PASS line to the CLI's stdout, which a caller reads as one JSON document.
	os.Exit(0)
}

// A failed diff prints its report and exits 1 without a second error line. The command returns the
// silent verdict sentinel so main can keep that contract.
func TestDiffMismatchIsAVerdictNotARuntimeError(t *testing.T) {
	for _, tool := range []string{"go", "node"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is needed for the sample fixture: %v", tool, err)
		}
	}
	repo := t.TempDir()
	crate := filepath.Join(repo, "testdata", "sample", "port-rs")
	copyFixtureTree(t, filepath.Join("testdata", "sample", "port-rs"), crate)
	copyFixtureTree(t, filepath.Join("testdata", "sample", "src", "text.ts"), filepath.Join(repo, "testdata", "sample", "src", "text.ts"))
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module github.com/XiaoBinGan/golang-anything\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	port := filepath.Join(crate, "port.go")
	source, err := os.ReadFile(port)
	if err != nil {
		t.Fatal(err)
	}
	const right = "return float64(n), nil"
	if strings.Count(string(source), right) != 1 {
		t.Fatal("sample port no longer has one count return to change")
	}
	if err := os.WriteFile(port, []byte(strings.Replace(string(source), right, "return float64(n + 1000), nil", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	err = runDiff([]string{crate}, false)
	if !errors.Is(err, errVerdictFailed) {
		t.Fatalf("diff with a mismatch error = %v, want errVerdictFailed", err)
	}
}
