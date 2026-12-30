package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/audit"
	"github.com/XiaoBinGan/golang-anything/internal/diff"
	"github.com/XiaoBinGan/golang-anything/internal/fuzz"
)

func newSwitchAuditCrate(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"crate":"example.com/u","unit":"src/u.rb","exports":[{"name":"f"},{"name":"g"}]}`
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	unit := "def f\n  1\nend\n\ndef g\n  2\nend\n"
	if err := os.WriteFile(filepath.Join(dir, "src", "u.rb"), []byte(unit), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"port.rb", "portctl"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestEnableDisableRecordUpstreamAuditEntries(t *testing.T) {
	dir := newSwitchAuditCrate(t)
	if err := runEnable([]string{"--force", dir}); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if err := runEnable([]string{"--force", dir}); err != nil {
		t.Fatalf("second enable: %v", err)
	}
	if err := runDisable([]string{dir}); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if err := runDisable([]string{dir}); err != nil {
		t.Fatalf("second disable: %v", err)
	}
	log, err := audit.ReadLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(log.Entries) != 4 {
		t.Fatalf("entries = %d, want 4: %#v", len(log.Entries), log.Entries)
	}
	first := log.Entries[0]
	if first.Command != "enable" || first.Change != "on" || first.Unit != "src/u.rb" ||
		first.CrateName != "example.com/u" || first.CrateDir != "." || first.Version != audit.Version {
		t.Fatalf("first enable = %#v", first)
	}
	if want := []string{"f", "g"}; !reflect.DeepEqual(first.Functions, want) {
		t.Fatalf("first functions = %#v, want %#v", first.Functions, want)
	}
	if want := []string{"src/u.rb"}; !reflect.DeepEqual(first.Files, want) {
		t.Fatalf("first files = %#v, want %#v", first.Files, want)
	}
	if first.Selection != "" || !first.Forced || first.Cases != nil {
		t.Fatalf("first switch fields = %#v", first)
	}
	if len(first.Notes) == 0 || !strings.Contains(first.Notes[0], "forced:") {
		t.Fatalf("forced enable notes = %#v, want the skipped diff recorded", first.Notes)
	}

	second := log.Entries[1]
	if second.Change != "on" || second.Files != nil {
		t.Fatalf("enable that was already on = %#v, want no files", second)
	}
	if want := []string{"f", "g"}; !reflect.DeepEqual(second.Functions, want) {
		t.Fatalf("already-on functions = %#v, want %#v", second.Functions, want)
	}

	third := log.Entries[2]
	if third.Command != "disable" || third.Change != "off" || third.Files == nil {
		t.Fatalf("disable = %#v, want changed file", third)
	}
	fourth := log.Entries[3]
	if fourth.Command != "disable" || fourth.Change != "off" || fourth.Files != nil || fourth.Functions != nil {
		t.Fatalf("disable that was not on = %#v, want a recorded no-op", fourth)
	}
	if out, errOut := runWith(t, "log", dir); !strings.Contains(out, "switched on") || !strings.Contains(out, "switched off") {
		t.Fatalf("log text did not describe the new-format entries: stdout=%q stderr=%q", out, errOut)
	}
}

func TestEnableOnlyRecordsSelectionAndFunctions(t *testing.T) {
	dir := newSwitchAuditCrate(t)
	if err := runEnable([]string{"--force", "--only", "f", dir}); err != nil {
		t.Fatalf("enable --only: %v", err)
	}
	log, err := audit.ReadLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(log.Entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(log.Entries))
	}
	entry := log.Entries[0]
	if entry.Selection != "only" || !entry.Forced || !reflect.DeepEqual(entry.Functions, []string{"f"}) {
		t.Fatalf("--only entry = %#v", entry)
	}
}

func TestGateAuditCarriesChecksCasesAndHeldOutCounts(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"),
		[]byte(`{"crate":"example.com/u","unit":"src/u.rb"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	out := diff.Outcome{Cases: 5, Matched: 4, KnownFailing: 1}
	checks := gateBaseChecks(out, 0)
	checks = append(checks,
		audit.GateCheck{Name: "api", Passed: true},
		audit.GateCheck{Name: "coverage", Passed: false},
		audit.GateCheck{Name: "held-out", Passed: true},
	)
	heldOut := heldOutCounts(4, fuzz.Result{Seed: 7, Calls: 5, Matched: 4, Skipped: 1})
	notes := gateAuditNotes(1e-6, 2)
	recordGateAudit(dir, out, checks, heldOut, notes, false)

	log, err := audit.ReadLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(log.Entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(log.Entries))
	}
	entry := log.Entries[0]
	if entry.Command != "gate" || entry.Change != "gate" || entry.Version != audit.Version {
		t.Fatalf("entry = %#v", entry)
	}
	if entry.Cases == nil || entry.Cases.Matched != 4 || entry.Cases.Total != 5 {
		t.Fatalf("cases = %#v", entry.Cases)
	}
	wantGate := &audit.GateResult{
		Passed:       false,
		ChecksPassed: 5,
		Checks:       6,
		Failed:       []string{"coverage"},
	}
	if !reflect.DeepEqual(entry.Gate, wantGate) {
		t.Fatalf("gate = %#v, want %#v", entry.Gate, wantGate)
	}
	if entry.HeldOut == nil || entry.HeldOut.Requested != 4 || entry.HeldOut.Seed != 7 ||
		entry.HeldOut.Fresh != 4 || entry.HeldOut.Accepted != 0 || entry.HeldOut.Failed != 0 ||
		entry.HeldOut.Unanswered != 1 {
		t.Fatalf("held_out = %#v", entry.HeldOut)
	}
	wantNotes := []string{"float tolerance 1e-06", "accepted 2 known differences"}
	if !reflect.DeepEqual(entry.Notes, wantNotes) {
		t.Fatalf("notes = %#v, want %#v", entry.Notes, wantNotes)
	}
	if entry.Unit != "src/u.rb" || entry.CrateName != "example.com/u" || entry.CrateDir != "." {
		t.Fatalf("base = %#v", entry)
	}

	// Failed gate evidence is recorded too: a held-out failure carries its counts.
	res := fuzz.Result{Seed: 3, Calls: 2, Matched: 1}
	recordGateAudit(dir, diff.Outcome{Cases: 2, Matched: 1},
		[]audit.GateCheck{{Name: "held-out", Passed: false}}, heldOutCounts(2, res), nil, false)
	log, err = audit.ReadLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(log.Entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(log.Entries))
	}
	failed := log.Entries[1]
	if failed.Gate == nil || failed.Gate.Passed || failed.HeldOut == nil || failed.HeldOut.Failed != 1 {
		t.Fatalf("failed gate = %#v", failed)
	}
	if failed.Unit != "src/u.rb" || failed.CrateName != "example.com/u" {
		t.Fatalf("failed gate lost its manifest base: %#v", failed)
	}
}

func TestGateAuditWithoutManifestRecordsNothing(t *testing.T) {
	dir := t.TempDir()
	recordGateAudit(dir, diff.Outcome{Cases: 1, Matched: 1},
		gateBaseChecks(diff.Outcome{Cases: 1, Matched: 1}, 0), nil, nil, true)
	if _, err := os.Stat(filepath.Join(dir, audit.File)); !os.IsNotExist(err) {
		t.Fatalf("gate without a manifest wrote an audit log: %v", err)
	}
}

func TestFrontDoorWireAndLiftRecordUpstreamAuditEntries(t *testing.T) {
	repo := recordedFrontDoorRepo(t)
	if _, errOut, err := runAppCaptured(t, "front-door", repo, "--name", "prog"); err != nil {
		t.Fatalf("app front-door: %v stderr=%q", err, errOut)
	}
	dir := filepath.Join(repo, "go-app")
	keys := []string{"--version", "--count a b", ""}
	for i, key := range keys {
		if _, errOut, err := runAppCaptured(t, "wire", dir, "--command="+key, "--call", "fn"+string(rune('a'+i))); err != nil {
			t.Fatalf("app wire %q: %v stderr=%q", key, err, errOut)
		}
	}
	if _, errOut, err := runAppCaptured(t, "lift", dir); err != nil {
		t.Fatalf("app lift: %v stderr=%q", err, errOut)
	}
	log, err := audit.ReadLog(repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(log.Entries) != 4 {
		t.Fatalf("entries = %d, want 4: %#v", len(log.Entries), log.Entries)
	}
	for i, key := range keys {
		entry := log.Entries[i]
		if entry.Command != "app wire" || entry.Change != "wire" || entry.CrateDir != "go-app" ||
			entry.SkippedGate || entry.Cases != nil || entry.Replay != "" {
			t.Fatalf("wire %d = %#v", i, entry)
		}
		if !reflect.DeepEqual(entry.Routes, []string{key}) {
			t.Fatalf("wire %d routes = %#v, want %q", i, entry.Routes, key)
		}
	}
	lift := log.Entries[3]
	if lift.Command != "app lift" || lift.Change != "lift" || lift.CrateDir != "" || lift.Cases != nil {
		t.Fatalf("lift = %#v", lift)
	}
}

func TestFrontDoorAuditRepoUsesGoAppParent(t *testing.T) {
	parent := t.TempDir()
	door := filepath.Join(parent, "go-app")
	if got := auditRepoForFrontDoor(door); got != parent {
		t.Fatalf("repo = %q, want %q", got, parent)
	}
	other := filepath.Join(parent, "door2")
	if got := auditRepoForFrontDoor(other); got != other {
		t.Fatalf("custom door repo = %q, want %q", got, other)
	}
	if strings.TrimSpace(parent) == "" {
		t.Fatal("temp dir is empty")
	}
}
