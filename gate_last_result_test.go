package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/audit"
	"github.com/XiaoBinGan/golang-anything/internal/state"
)

func TestSaveLastGateResultKeepsOnlyFailedChecks(t *testing.T) {
	dir := t.TempDir()
	saveLastGateResult(dir, []audit.GateCheck{
		{Name: "api", Passed: true},
		{Name: "tests baseline", Passed: false},
		{Name: "notes", Passed: true, Skipped: true},
	}, false)

	var saved lastGateResult
	if err := state.Load(dir, state.LastGate, &saved); err != nil {
		t.Fatalf("load last gate: %v", err)
	}
	if saved.Passed {
		t.Fatalf("saved = %+v, want failed", saved)
	}
	if len(saved.Failed) != 1 || saved.Failed[0] != "tests baseline" {
		t.Fatalf("failed checks = %v, want [tests baseline]", saved.Failed)
	}
	if saved.Schema != state.Schema("gate") || saved.At == "" {
		t.Fatalf("stamp = %+v, want a gate stamp with a time", saved.Stamp)
	}

	saveLastGateResult(dir, []audit.GateCheck{{Name: "api", Passed: true}}, true)
	if err := state.Load(dir, state.LastGate, &saved); err != nil {
		t.Fatalf("load passing last gate: %v", err)
	}
	if !saved.Passed || saved.Failed == nil || len(saved.Failed) != 0 {
		t.Fatalf("passing saved = %+v, want passed with an empty failed list", saved)
	}
}

func TestGateSavesLastResultAndMissingBaselineUsesItWithoutTheAuditLog(t *testing.T) {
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
	if got, err := count("a b"); err != nil || got != 1 {
		t.Fatalf("count = %v, %v", got, err)
	}
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runDiff([]string{crate}, true); err != nil {
		t.Fatalf("first gate: %v", err)
	}
	var saved lastGateResult
	if err := state.Load(crate, state.LastGate, &saved); err != nil {
		t.Fatalf("first gate saved no last result: %v", err)
	}
	if !saved.Passed || len(saved.Failed) != 0 {
		t.Fatalf("first saved result = %+v, want passed", saved)
	}

	// A gate-settings failure is recorded too, both in the audit log and in the saved result:
	// the next run must not mistake an earlier pass for the current verdict.
	writeGateSettings(t, crate, `{"anneal":"require"}`)
	err := runDiff([]string{crate}, true)
	if err == nil || !strings.Contains(err.Error(), "gate: anneal:") {
		t.Fatalf("gate with required Anneal = %v", err)
	}
	if err := state.Load(crate, state.LastGate, &saved); err != nil {
		t.Fatalf("failed gate saved no last result: %v", err)
	}
	if saved.Passed || !sameStrings(saved.Failed, []string{"anneal"}) {
		t.Fatalf("saved settings failure = %+v, want only anneal failed", saved)
	}
	entry := gateAuditEntryForTest(t, crate)
	if entry.Gate == nil || entry.Gate.Passed || !containsAuditName(entry.Gate.Failed, "anneal") {
		t.Fatalf("settings failure audit = %+v, want anneal named", entry.Gate)
	}
	if err := os.Remove(filepath.Join(crate, gateSettingsFile)); err != nil {
		t.Fatal(err)
	}
	if err := runDiff([]string{crate}, true); err != nil {
		t.Fatalf("gate after removing the required Anneal setting: %v", err)
	}

	baseline := filepath.Join(crate, filepath.FromSlash(knownDiffBaselineFile))
	if err := os.Remove(baseline); err != nil {
		t.Fatal(err)
	}
	// Remove the audit fallback too: the saved last result alone must keep the missing baseline
	// rule active, as upstream's last-gate receipt does.
	if err := os.Remove(filepath.Join(crate, filepath.FromSlash(audit.File))); err != nil {
		t.Fatal(err)
	}
	err = runDiff([]string{crate}, true)
	if err == nil || !strings.Contains(err.Error(), "tests baseline: "+knownDiffBaselineFile+" is missing although the last gate here passed") {
		t.Fatalf("gate with a deleted baseline = %v", err)
	}
	if err := state.Load(crate, state.LastGate, &saved); err != nil {
		t.Fatalf("failed gate saved no last result: %v", err)
	}
	if saved.Passed || len(saved.Failed) == 0 || !sameStrings(saved.Failed, []string{"tests baseline"}) {
		t.Fatalf("failed saved result = %+v, want tests baseline named", saved)
	}

	if err := runDiff([]string{"--accept-missing-baseline", "the baseline was removed by the test", crate}, true); err != nil {
		t.Fatalf("gate accepting the missing baseline: %v", err)
	}
	if err := state.Load(crate, state.LastGate, &saved); err != nil {
		t.Fatalf("accepted gate saved no last result: %v", err)
	}
	if !saved.Passed || len(saved.Failed) != 0 {
		t.Fatalf("accepted saved result = %+v, want passed", saved)
	}
}
