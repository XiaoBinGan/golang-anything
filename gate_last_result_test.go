package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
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

func TestSaveLastGateOutcomePersistsGateEvidence(t *testing.T) {
	dir := t.TempDir()
	heldOut := &audit.HeldOutCounts{Requested: 5, Seed: 42, Fresh: 3, Accepted: 2, Failed: 1}
	checks := []audit.GateCheck{
		{Name: "behavior", Passed: true, Detail: "7/9 recorded cases match"},
		{
			Name: "tests baseline", Passed: false,
			Detail: ".golang-anything/tests.json is missing",
			Fix:    "restore .golang-anything/tests.json",
			OwnerOptions: "if you know why it is gone, run `golang-anything gate " +
				"crate --accept-missing-baseline \"<reason>\"`",
		},
		{Name: "held-out", Passed: true, Skipped: true, Detail: "skipped: known failures are listed"},
	}
	saveLastGateOutcome(dir, audit.GateOutcome{
		Passed:      false,
		Checks:      checks,
		Cases:       &audit.Count{Matched: 7, Total: 9},
		HeldOut:     heldOut,
		Notes:       []string{"accepted 1 known difference"},
		Comparison:  "float tolerance 1e-06",
		GateInputID: "inputs789",
		ReplayID:    "replay012",
	})

	raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(state.LastGate)))
	if err != nil {
		t.Fatalf("read last gate: %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("decode last gate: %v", err)
	}
	if _, nested := fields["stamp"]; nested {
		t.Fatalf("last gate = %s, want the stamp flattened like upstream GateOutcome", raw)
	}
	for _, key := range []string{
		"schema", "at", "port", "passed", "failed", "behavior", "checks",
		"held_out", "notes", "gate_input_id", "replay_id",
	} {
		if _, ok := fields[key]; !ok {
			t.Errorf("last gate has no %q field: %s", key, raw)
		}
	}
	var rawChecks []map[string]json.RawMessage
	if err := json.Unmarshal(fields["checks"], &rawChecks); err != nil {
		t.Fatalf("decode last gate checks: %v", err)
	}
	for _, key := range []string{"name", "passed", "outcome", "detail"} {
		if _, ok := rawChecks[0][key]; !ok {
			t.Errorf("first check has no %q field: %s", key, rawChecks[0])
		}
	}
	for _, key := range []string{"fix", "owner_options"} {
		if _, ok := rawChecks[1][key]; !ok {
			t.Errorf("failed check has no %q field: %s", key, rawChecks[1])
		}
	}
	if _, ok := rawChecks[0]["fix"]; ok {
		t.Errorf("passing check wrote empty advice: %s", rawChecks[0])
	}

	var saved lastGateResult
	if err := state.Load(dir, state.LastGate, &saved); err != nil {
		t.Fatalf("load last gate: %v", err)
	}
	if saved.Passed {
		t.Fatalf("saved = %+v, want failed", saved)
	}
	if saved.Schema != state.Schema("gate") || saved.At == "" || saved.Port != portVersion(dir) {
		t.Fatalf("stamp = %+v, want the gate schema, a time and the port version", saved.Stamp)
	}
	if !reflect.DeepEqual(saved.Failed, []string{"tests baseline"}) {
		t.Fatalf("failed checks = %v, want [tests baseline]", saved.Failed)
	}
	if saved.Behavior == nil || *saved.Behavior != (audit.Count{Matched: 7, Total: 9}) {
		t.Fatalf("behavior = %+v, want 7/9 recorded cases", saved.Behavior)
	}
	wantChecks := []lastGateCheck{
		{Name: "behavior", Passed: true, Outcome: "passed", Detail: "7/9 recorded cases match"},
		{
			Name: "tests baseline", Passed: false, Outcome: "failed",
			Detail:       ".golang-anything/tests.json is missing",
			Fix:          "restore .golang-anything/tests.json",
			OwnerOptions: "if you know why it is gone, run `golang-anything gate crate --accept-missing-baseline \"<reason>\"`",
		},
		{Name: "held-out", Passed: true, Outcome: "not_run", Detail: "skipped: known failures are listed", Skipped: true},
	}
	if !reflect.DeepEqual(saved.Checks, wantChecks) {
		t.Fatalf("checks = %+v, want %+v", saved.Checks, wantChecks)
	}
	if saved.HeldOut == nil || *saved.HeldOut != *heldOut {
		t.Fatalf("held_out = %+v, want %+v", saved.HeldOut, heldOut)
	}
	wantNotes := []string{"accepted 1 known difference", "float tolerance 1e-06"}
	if !reflect.DeepEqual(saved.Notes, wantNotes) {
		t.Fatalf("notes = %v, want %v", saved.Notes, wantNotes)
	}
	if saved.GateInputID != "inputs789" || saved.ReplayID != "replay012" {
		t.Fatalf("receipt ids = %q, %q", saved.GateInputID, saved.ReplayID)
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
	if saved.Behavior == nil || saved.Behavior.Total == 0 || saved.Behavior.Matched != saved.Behavior.Total {
		t.Fatalf("first saved behavior = %+v, want every recorded case to match", saved.Behavior)
	}
	if len(saved.Checks) == 0 {
		t.Fatal("first saved result has no checks")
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
	if saved.Behavior == nil || saved.Behavior.Total == 0 {
		t.Fatalf("failed gate lost its recorded cases: %+v", saved.Behavior)
	}
	foundAnneal := false
	for _, check := range saved.Checks {
		if check.Name == "anneal" {
			foundAnneal = !check.Passed
		}
	}
	if !foundAnneal {
		t.Fatalf("failed gate checks = %+v, want the failed anneal check", saved.Checks)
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
