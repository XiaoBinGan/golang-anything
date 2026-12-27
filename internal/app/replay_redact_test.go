package app

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func TestRedactReplayFailureHidesCaseNameAndDetail(t *testing.T) {
	out := Outcome{Cases: 2, Failed: []string{
		"token=SECRET /private/path: stdout differs",
		"case with path: header \"X-Secret\" differs; body at byte 1 has value SECRET",
	}}
	redactOutcomeFailures(&out)
	if len(out.Failed) != 2 {
		t.Fatalf("failures lost: %+v", out.Failed)
	}
	for _, failure := range out.Failed {
		for _, secret := range []string{"SECRET", "/private", "X-Secret", "token="} {
			if strings.Contains(failure, secret) {
				t.Errorf("redacted failure repeats %q: %q", secret, failure)
			}
		}
		if !regexp.MustCompile(`^[0-9a-f]{16}: (stdout|header|body) differs$`).MatchString(failure) {
			t.Errorf("redacted failure is not a hash and shape: %q", failure)
		}
	}
}

func TestReplayRedactKeepsSecretsOutOfFailuresAndReport(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture is a shell script")
	}
	repo := t.TempDir()
	bin := scriptOutput(t, "first\n")
	inputs := filepath.Join(t.TempDir(), "inputs.jsonl")
	if err := os.WriteFile(inputs, []byte("{\"name\":\"token=SECRET\",\"argv\":[]}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Record(Options{Repo: repo, Command: bin, Inputs: inputs}); err != nil {
		t.Fatalf("Record: %v", err)
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nprintf '%s' 'second SECRET'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := Replay(Options{Repo: repo, Command: bin, Redact: true})
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	if len(out.Failed) == 0 {
		t.Fatal("changed output was not reported")
	}
	for _, failure := range out.Failed {
		if strings.Contains(failure, "SECRET") {
			t.Errorf("redacted replay leaked a case name or value: %q", failure)
		}
		if len(failure) < 18 || failure[16:18] != ": " {
			t.Errorf("redacted replay failure is not a case hash and shape: %q", failure)
		}
	}
	raw, err := os.ReadFile(filepath.Join(CasesDir(repo), ReportFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "SECRET") {
		t.Fatalf("redacted report leaked a case name or value:\n%s", raw)
	}
}
