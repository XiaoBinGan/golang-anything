package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func writeAppParityProgram(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fixture is a POSIX shell script")
	}
	path := filepath.Join(t.TempDir(), "prog")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRecordSkipsDuplicateInputsAndNamesTheFirstCase(t *testing.T) {
	bin := writeAppParityProgram(t, "echo \"args: $*\"\n")
	repo := t.TempDir()
	inputs := filepath.Join(repo, "inputs.jsonl")
	raw := "{\"name\": \"first\", \"argv\": [\"a\"]}\n" +
		"{\"name\": \"other\", \"argv\": [\"b\"]}\n" +
		"{\"name\": \"again\", \"argv\": [\"a\"]}\n"
	if err := os.WriteFile(inputs, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Record(Options{Repo: repo, Command: bin, Inputs: inputs})
	if err != nil {
		t.Fatal(err)
	}
	if res.Inputs != 2 || res.Cases != len(Default)+2 {
		t.Fatalf("inputs=%d cases=%d, want 2 and %d: %+v", res.Inputs, res.Cases, len(Default)+2, res)
	}
	if len(res.DuplicateInputs) != 1 || res.DuplicateInputs[0] != "again (first)" {
		t.Fatalf("duplicate_inputs=%v, want [again (first)]", res.DuplicateInputs)
	}
	file, err := os.ReadFile(filepath.Join(repo, Dir, "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []Case
	if err := json.Unmarshal(file, &cases); err != nil {
		t.Fatal(err)
	}
	names := map[string]int{}
	for _, c := range cases {
		names[c.Name]++
	}
	if names["again"] != 0 || names["first"] != 1 || names["other"] != 1 {
		t.Fatalf("recorded names=%v, want first and other once and again absent", names)
	}
}

func TestRecordRefusesToWriteAnEnvironmentSecretFromStdout(t *testing.T) {
	bin := writeAppParityProgram(t, "printf '%s\\n' \"$API_TOKEN\"\n")
	repo := t.TempDir()
	secret := "sk-live-0123456789abcdef"
	t.Setenv("API_TOKEN", secret)
	_, err := Record(Options{Repo: repo, Command: bin})
	if err == nil {
		t.Fatal("recording a secret printed by the app must fail")
	}
	if !strings.Contains(err.Error(), "$API_TOKEN") {
		t.Fatalf("error does not name the variable: %v", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("error repeats the secret value: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(repo, Dir, "cases.json")); !os.IsNotExist(statErr) {
		t.Fatalf("secret recording wrote cases.json: %v", statErr)
	}
}

func TestRecordDropsTimedOutCasesAndRefusesTheSmallerRecording(t *testing.T) {
	bin := writeAppParityProgram(t, "sleep 30\n")
	repo := t.TempDir()
	_, err := Record(Options{Repo: repo, Command: bin, Timeout: 200 * time.Millisecond})
	if err == nil {
		t.Fatal("a recording with timed-out cases must fail")
	}
	for _, want := range []string{"recorded 0 cases", "no arguments", "RUST_ANYTHING_ALLOW_DROPPED"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not contain %q", err, want)
		}
	}
	if _, statErr := os.Stat(filepath.Join(repo, Dir, "cases.json")); !os.IsNotExist(statErr) {
		t.Fatalf("incomplete recording wrote cases.json: %v", statErr)
	}
}

func TestRecordKeepsAnsweredCasesWhenDroppedIsAllowed(t *testing.T) {
	bin := writeAppParityProgram(t, "case \"$1\" in --version) echo ok ;; *) sleep 30 ;; esac\n")
	repo := t.TempDir()
	t.Setenv("RUST_ANYTHING_ALLOW_DROPPED", "1")
	res, err := Record(Options{Repo: repo, Command: bin, Timeout: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if res.Cases != 1 || len(res.TimedOut) != 2 {
		t.Fatalf("cases=%d timed_out=%v, want 1 answered and 2 dropped", res.Cases, res.TimedOut)
	}
	raw, err := os.ReadFile(filepath.Join(repo, Dir, "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []Case
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) != 1 || cases[0].Name != "--version" {
		t.Fatalf("recorded cases=%v, want only --version", cases)
	}
}

func TestRecordWarnsWhenEveryCaseFailsTheSameWay(t *testing.T) {
	bin := writeAppParityProgram(t, "echo 'ModuleNotFoundError: no module' >&2\nexit 4\n")
	repo := t.TempDir()
	res, err := Record(Options{Repo: repo, Command: bin})
	if err != nil {
		t.Fatal(err)
	}
	if res.SameFailure != "ModuleNotFoundError: no module" {
		t.Fatalf("same_failure=%q", res.SameFailure)
	}
}
