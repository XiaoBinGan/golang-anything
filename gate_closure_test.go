package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A failed JUnit write is part of the gate verdict, not something printed after a pass. The
// complete JSON must still be emitted, name the failure, and no tests baseline may be banked.
func TestGateJUnitOutWriteFailureFailsTheRecordedVerdict(t *testing.T) {
	crate := heldOutGateFixture(t)
	unwritable := filepath.Join(t.TempDir(), "missing-parent", "gate.xml")
	out, runErr := captureGateStdout(t, []string{"--json", "--held-out-cases", "0", "--junit-out", unwritable, crate})
	if runErr == nil {
		t.Fatalf("gate passed although its JUnit output could not be written:\n%s", out)
	}
	var result lastGateResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("decode failed gate JSON after JUnit write error: %v\n%s", err, out)
	}
	if result.Passed || len(result.Failed) != 1 || result.Failed[0] != "junit" {
		t.Fatalf("gate result = passed %v failed %v, want only the junit output check failed", result.Passed, result.Failed)
	}
	found := false
	for _, check := range result.Checks {
		if check.Name == "junit" {
			found = true
			if check.Passed || strings.TrimSpace(check.Detail) == "" {
				t.Fatalf("junit check = %+v, want the write error", check)
			}
		}
	}
	if !found {
		t.Fatalf("JUnit write failure missing from checks: %+v", result.Checks)
	}
	if _, err := os.Stat(filepath.Join(crate, filepath.FromSlash(knownDiffBaselineFile))); !os.IsNotExist(err) {
		t.Fatalf("failed JUnit write still banked a tests baseline: %v", err)
	}
}
