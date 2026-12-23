package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/audit"
	"github.com/XiaoBinGan/golang-anything/internal/state"
)

func writeMissingBaselineBaseline(t *testing.T, dir string) {
	t.Helper()
	zero := 0
	if err := state.Write(dir, knownDiffBaselineFile, knownDiffBaseline{Tests: &zero}); err != nil {
		t.Fatal(err)
	}
}

func TestMissingBaselineCheckNeedsAPriorPassingGate(t *testing.T) {
	dir := t.TempDir()
	if got := checkMissingBaseline(dir, nil); got != nil {
		t.Fatalf("first gate without a baseline = %+v, want no check", got)
	}
	reason := "the baseline was deleted while cleaning CI"
	if got := checkMissingBaseline(dir, &reason); got != nil {
		t.Fatalf("accepted reason without a prior passing gate = %+v, want no check", got)
	}
}

func TestMissingBaselineCheckFailsAfterAPassingGate(t *testing.T) {
	dir := t.TempDir()
	if !state.Save(dir, state.LastGate, struct {
		Passed bool `json:"passed"`
	}{Passed: true}) {
		t.Fatal("could not save the last gate result")
	}
	got := checkMissingBaseline(dir, nil)
	if got == nil || got.Passed {
		t.Fatalf("missing baseline after a passing gate = %+v, want a failure", got)
	}
	if !strings.Contains(got.Detail, knownDiffBaselineFile+" is missing although the last gate here passed") {
		t.Fatalf("detail = %q, want the missing-baseline explanation", got.Detail)
	}
	if !strings.Contains(got.failureLine(), "--accept-missing-baseline") {
		t.Fatalf("failure line = %q, want the owner option", got.failureLine())
	}
	empty := "   "
	if got := checkMissingBaseline(dir, &empty); got == nil || got.Passed {
		t.Fatalf("blank acceptance reason = %+v, want the failure to remain", got)
	}
	reason := "deleted by the test fixture"
	accepted := checkMissingBaseline(dir, &reason)
	if accepted == nil || !accepted.Passed ||
		!strings.Contains(accepted.Note, "accepted with --accept-missing-baseline: deleted by the test fixture") {
		t.Fatalf("accepted missing baseline = %+v, want a note carrying the reason", accepted)
	}
	writeMissingBaselineBaseline(t, dir)
	if got := checkMissingBaseline(dir, nil); got != nil {
		t.Fatalf("restored baseline = %+v, want no check", got)
	}
}

func TestMissingBaselineCheckKeepsFailingAfterTheBaselineFail(t *testing.T) {
	dir := t.TempDir()
	if !state.Save(dir, state.LastGate, struct {
		Passed bool     `json:"passed"`
		Failed []string `json:"failed"`
	}{Failed: []string{"tests baseline"}}) {
		t.Fatal("could not save the failed gate result")
	}
	got := checkMissingBaseline(dir, nil)
	if got == nil || got.Passed {
		t.Fatalf("missing baseline after a gate failed on it = %+v, want a failure", got)
	}
}

func TestMissingBaselineCheckReadsGateAuditForItsCrate(t *testing.T) {
	dir := t.TempDir()
	manifest := `{"unit":"src/a.ts","crate":"example.com/a"}`
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if lastGatePassedHere(dir) {
		t.Fatal("a crate with no gate history passed")
	}
	audit.Gate(dir, audit.GateOutcome{Passed: true})
	if !lastGatePassedHere(dir) {
		t.Fatal("a passing gate in the audit log was not found")
	}
	got := checkMissingBaseline(dir, nil)
	if got == nil || got.Passed {
		t.Fatalf("missing baseline after an audited passing gate = %+v, want a failure", got)
	}
}

func TestMissingBaselineCheckResolvesRootManifestRepository(t *testing.T) {
	repo := t.TempDir()
	crateA := filepath.Join(repo, "ports", "a")
	crateB := filepath.Join(repo, "ports", "b")
	for _, crate := range []string{crateA, crateB} {
		if err := os.MkdirAll(crate, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	manifest := func(name string) string {
		return `{"root":` + strconv.Quote(repo) + `,"unit":"src/a.ts","crate":` + strconv.Quote(name) + `}`
	}
	if err := os.WriteFile(filepath.Join(crateA, "golang-anything.json"), []byte(manifest("example.com/a")), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crateB, "golang-anything.json"), []byte(manifest("example.com/b")), 0o644); err != nil {
		t.Fatal(err)
	}
	audit.Gate(crateB, audit.GateOutcome{Passed: true})
	if lastGatePassedHere(crateA) {
		t.Fatal("another crate's passing gate in the shared repository log excused crate A")
	}
	audit.Gate(crateA, audit.GateOutcome{Passed: true})
	if !lastGatePassedHere(crateA) {
		t.Fatal("crate A's passing gate in the repository log was not found")
	}
}

func TestGateRejectsMissingBaselineFlagOnDiffAndEmptyReason(t *testing.T) {
	err := runDiff([]string{"--accept-missing-baseline", "deleted", "crate"}, false)
	if err == nil || !strings.Contains(err.Error(), "diff does not support --accept-missing-baseline") {
		t.Fatalf("diff with the gate-only flag = %v", err)
	}
	err = runDiff([]string{"--accept-missing-baseline=", "crate"}, true)
	if err == nil || !strings.Contains(err.Error(), "--accept-missing-baseline needs a reason") {
		t.Fatalf("gate with an empty acceptance reason = %v", err)
	}
}

func TestGateFailsWhenTheBaselineDisappearsAfterPassing(t *testing.T) {
	repo := t.TempDir()
	crate := filepath.Join(repo, "testdata", "sample", "port-rs")
	copyFixtureTree(t, filepath.Join("testdata", "sample", "port-rs"), crate)
	copyFixtureTree(t, filepath.Join("testdata", "sample", "src", "text.ts"), filepath.Join(repo, "testdata", "sample", "src", "text.ts"))
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module github.com/XiaoBinGan/golang-anything\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testPath := filepath.Join(crate, "port_test.go")
	if err := os.WriteFile(testPath, []byte(`package port
import "testing"
func TestCount(t *testing.T) {
	if _, err := count(""); err != nil {
		t.Fatalf("bad answer: %v", err)
	}
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runDiff([]string{crate}, true); err != nil {
		t.Fatalf("first gate: %v", err)
	}
	baselinePath := filepath.Join(crate, filepath.FromSlash(knownDiffBaselineFile))
	if _, err := os.Stat(baselinePath); err != nil {
		t.Fatalf("first passing gate saved no baseline: %v", err)
	}
	if err := os.Remove(baselinePath); err != nil {
		t.Fatal(err)
	}
	err := runDiff([]string{crate}, true)
	if err == nil || !strings.Contains(err.Error(), "gate: tests baseline: "+knownDiffBaselineFile+" is missing although the last gate here passed") ||
		!strings.Contains(err.Error(), "restore "+knownDiffBaselineFile) {
		t.Fatalf("gate with a deleted baseline = %v", err)
	}
	failed := gateAuditEntryForTest(t, crate)
	if failed.Gate == nil || failed.Gate.Passed || !containsAuditName(failed.Gate.Failed, "tests baseline") {
		t.Fatalf("failed gate audit = %+v, want tests baseline in failed checks", failed.Gate)
	}
	if _, err := os.Stat(baselinePath); !os.IsNotExist(err) {
		t.Fatalf("failed gate recreated the deleted baseline: %v", err)
	}
	const reason = "the baseline was deleted while cleaning CI"
	if err := runDiff([]string{"--accept-missing-baseline", reason, crate}, true); err != nil {
		t.Fatalf("gate accepting the missing baseline: %v", err)
	}
	if _, err := os.Stat(baselinePath); err != nil {
		t.Fatalf("accepted gate did not save a new baseline: %v", err)
	}
	accepted := gateAuditEntryForTest(t, crate)
	if accepted.Gate == nil || !accepted.Gate.Passed || !strings.Contains(strings.Join(accepted.Notes, " "), "accepted with --accept-missing-baseline: "+reason) {
		t.Fatalf("accepted gate audit = %+v, want a passing entry with the acceptance note", accepted)
	}
}
