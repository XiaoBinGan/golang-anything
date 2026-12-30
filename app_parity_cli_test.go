package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeAppParityCLIScript(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fixture is a POSIX shell script")
	}
	path := filepath.Join(t.TempDir(), "prog.sh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAppRecordJSONReportsDuplicateInputs(t *testing.T) {
	repo := t.TempDir()
	script := writeAppParityCLIScript(t, "echo \"args: $*\"\n")
	inputs := filepath.Join(repo, "inputs.jsonl")
	raw := "{\"name\":\"first\",\"argv\":[\"a\"]}\n" +
		"{\"name\":\"other\",\"argv\":[\"b\"]}\n" +
		"{\"name\":\"again\",\"argv\":[\"a\"]}\n"
	if err := os.WriteFile(inputs, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	out, errOut, err := runAppCaptured(t, "record", repo, "--inputs", inputs, "--no-traps", "--json", "--", "sh", script)
	if err != nil {
		t.Fatalf("app record --json: %v\nstderr: %s", err, errOut)
	}
	var got struct {
		Cases           int      `json:"cases"`
		Inputs          int      `json:"inputs"`
		DuplicateInputs []string `json:"duplicate_inputs"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("record JSON is not valid: %v\n%s", err, out)
	}
	if got.Inputs != 2 || got.Cases != 5 {
		t.Fatalf("inputs=%d cases=%d, want 2 and 5: %s", got.Inputs, got.Cases, out)
	}
	if len(got.DuplicateInputs) != 1 || got.DuplicateInputs[0] != "again (first)" {
		t.Fatalf("duplicate_inputs=%v: %s", got.DuplicateInputs, out)
	}
}

func TestAppRecordJSONWarnsWhenEveryCaseFailsAlike(t *testing.T) {
	repo := t.TempDir()
	script := writeAppParityCLIScript(t, "echo 'ModuleNotFoundError: no module' >&2\nexit 3\n")
	out, errOut, err := runAppCaptured(t, "record", repo, "--no-traps", "--json", "--", "sh", script)
	if err != nil {
		t.Fatalf("app record --json: %v\nstderr: %s", err, errOut)
	}
	var got struct {
		SameFailure string `json:"same_failure"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("record JSON is not valid: %v\n%s", err, out)
	}
	if got.SameFailure != "ModuleNotFoundError: no module" {
		t.Fatalf("same_failure=%q: %s", got.SameFailure, out)
	}
}

func TestAppRecordExitsWithNoRecordingWhenTheCommandTimesOut(t *testing.T) {
	repo := t.TempDir()
	script := writeAppParityCLIScript(t, "sleep 30\n")
	out, errOut, err := runAppCaptured(t, "record", repo, "--timeout", "1", "--no-traps", "--", "sh", script)
	if err == nil {
		t.Fatalf("a timed-out recording succeeded: %s", out)
	}
	if !strings.Contains(err.Error(), "recorded 0 cases") {
		t.Fatalf("error does not explain the missing recording: %v (stderr %q)", err, errOut)
	}
	if _, statErr := os.Stat(filepath.Join(repo, "golang-anything-cases", "cases.json")); !os.IsNotExist(statErr) {
		t.Fatalf("timed-out recording wrote cases.json: %v", statErr)
	}
}
