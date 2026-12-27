package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/record"
)

func writeRecordingCases(t *testing.T, dir string, lines ...string) {
	t.Helper()
	body := strings.Join(lines, "\n")
	if len(lines) > 0 {
		body += "\n"
	}
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCountRecordedCasesSeparatesSourceCases(t *testing.T) {
	dir := t.TempDir()
	writeRecordingCases(t, dir,
		`{"fn":"f","args":[1],"ok":1}`,
		``,
		`{"fn":"f","args":[2],"ok":2,"from":{"source":"boundary"}}`,
		`{"fn":"f","args":[3],"ok":3,"from":{"source":"domain"}}`,
		`{"fn":"f","args":[4],"ok":4,"from":{"source":"search"}}`,
		`{"fn":"f","args":[5],"ok":5,"from":{"source":"generated"}}`,
		`{"fn":"f","args":[6],"ok":6,"from":{"source":"unknown"}}`,
		`not json`,
		`   `,
	)
	recorded, source, ok := countRecordedCases(dir)
	if !ok || recorded != 7 || source != 3 {
		t.Fatalf("counts = %d recorded, %d source, ok %v; want 7, 3, true", recorded, source, ok)
	}
	if _, _, ok := countRecordedCases(filepath.Join(dir, "missing")); ok {
		t.Fatal("missing cases.jsonl reported as counted")
	}
}

func TestRecordingShrinkNeedsReviewExceptForSourceOnlyLoss(t *testing.T) {
	dir := t.TempDir()
	// five generated cases and four boundary cases at the last passing gate
	oldTotal, oldSource := 9, 4
	baseline := &knownDiffBaseline{RecordedCases: &oldTotal, SourceCases: &oldSource}

	// five generated and four boundary remain: no shrink
	writeRecordingCases(t, dir,
		`{"fn":"f","args":[1],"ok":1}`, `{"fn":"f","args":[2],"ok":1}`,
		`{"fn":"f","args":[3],"ok":1}`, `{"fn":"f","args":[4],"ok":1}`,
		`{"fn":"f","args":[5],"ok":1}`,
		`{"fn":"f","args":[11],"ok":1,"from":{"source":"boundary"}}`,
		`{"fn":"f","args":[12],"ok":1,"from":{"source":"boundary"}}`,
		`{"fn":"f","args":[13],"ok":1,"from":{"source":"boundary"}}`,
		`{"fn":"f","args":[14],"ok":1,"from":{"source":"boundary"}}`,
	)
	if got := checkRecordingShrink(dir, baseline, false); got != nil {
		t.Fatalf("unchanged recording reviewed as %+v", got)
	}

	// two boundary cases lost, no generated case lost: accepted with a note
	writeRecordingCases(t, dir,
		`{"fn":"f","args":[1],"ok":1}`, `{"fn":"f","args":[2],"ok":1}`,
		`{"fn":"f","args":[3],"ok":1}`, `{"fn":"f","args":[4],"ok":1}`,
		`{"fn":"f","args":[5],"ok":1}`,
		`{"fn":"f","args":[11],"ok":1,"from":{"source":"boundary"}}`,
		`{"fn":"f","args":[12],"ok":1,"from":{"source":"boundary"}}`,
	)
	got := checkRecordingShrink(dir, baseline, false)
	if got == nil || !got.Passed || got.Now != 7 || !strings.Contains(got.Note, "no fewer others") {
		t.Fatalf("source-only shrink = %+v, want a passing note", got)
	}

	// one generated case lost as well: refused, with the owner command
	writeRecordingCases(t, dir,
		`{"fn":"f","args":[1],"ok":1}`, `{"fn":"f","args":[2],"ok":1}`,
		`{"fn":"f","args":[3],"ok":1}`, `{"fn":"f","args":[4],"ok":1}`,
		`{"fn":"f","args":[11],"ok":1,"from":{"source":"boundary"}}`,
		`{"fn":"f","args":[12],"ok":1,"from":{"source":"boundary"}}`,
		`{"fn":"f","args":[13],"ok":1,"from":{"source":"boundary"}}`,
		`{"fn":"f","args":[14],"ok":1,"from":{"source":"boundary"}}`,
	)
	got = checkRecordingShrink(dir, baseline, false)
	if got == nil || got.Passed ||
		!strings.Contains(got.failureLine(), "the recording shrank: 9 cases at the last passing gate, 8 now") ||
		!strings.Contains(got.failureLine(), "--accept-smaller-recording") {
		t.Fatalf("shrink that lost other input = %+v, line %q", got, got.failureLine())
	}

	accepted := checkRecordingShrink(dir, baseline, true)
	if accepted == nil || !accepted.Passed ||
		!strings.Contains(accepted.Note, "accepted with --accept-smaller-recording") {
		t.Fatalf("explicit acceptance = %+v, want a passing note", accepted)
	}

	// A baseline from before these counts existed cannot compare and must not fail.
	legacy := &knownDiffBaseline{}
	if got := checkRecordingShrink(dir, legacy, false); got != nil {
		t.Fatalf("baseline without recorded counts reviewed as %+v", got)
	}
	// A missing source count disables the source-only exception, as upstream requires both.
	noSource := &knownDiffBaseline{RecordedCases: &oldTotal}
	writeRecordingCases(t, dir,
		`{"fn":"f","args":[1],"ok":1}`, `{"fn":"f","args":[2],"ok":1}`,
		`{"fn":"f","args":[3],"ok":1}`, `{"fn":"f","args":[4],"ok":1}`,
		`{"fn":"f","args":[5],"ok":1}`,
		`{"fn":"f","args":[11],"ok":1,"from":{"source":"boundary"}}`,
	)
	if got := checkRecordingShrink(dir, noSource, false); got == nil || got.Passed {
		t.Fatalf("shrink without a saved source count = %+v, want refusal", got)
	}
}

func TestSaveGateBaselineRecordsCaseCounts(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "known-diffs.json"), []byte("[]"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeRecordingCases(t, dir,
		`{"fn":"f","args":[1],"ok":1}`,
		`{"fn":"f","args":[2],"ok":2,"from":{"source":"domain"}}`,
		`{"fn":"f","args":[3],"ok":3}`,
	)
	if err := saveGateBaseline(dir, nil, nil, 0); err != nil {
		t.Fatal(err)
	}
	baseline := readKnownDiffBaseline(dir)
	if baseline == nil || baseline.RecordedCases == nil || baseline.SourceCases == nil ||
		*baseline.RecordedCases != 3 || *baseline.SourceCases != 1 {
		t.Fatalf("saved baseline = %+v, want 3 recorded and 1 source case", baseline)
	}
}

func TestGateRejectsAShrunkRecordingEndToEnd(t *testing.T) {
	repo := t.TempDir()
	crate := filepath.Join(repo, "testdata", "sample", "port-rs")
	copyFixtureTree(t, filepath.Join("testdata", "sample", "port-rs"), crate)
	copyFixtureTree(t, filepath.Join("testdata", "sample", "src", "text.ts"), filepath.Join(repo, "testdata", "sample", "src", "text.ts"))
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module github.com/XiaoBinGan/golang-anything\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runDiff([]string{crate}, true); err != nil {
		t.Fatalf("first gate: %v", err)
	}
	baseline := readKnownDiffBaseline(crate)
	if baseline == nil || baseline.RecordedCases == nil || *baseline.RecordedCases == 0 {
		t.Fatalf("first gate saved no recorded case count: %+v", baseline)
	}
	before := *baseline.RecordedCases

	raw, err := os.ReadFile(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	// Drop one count case: every export, including the throwing ratio, keeps its cases.
	kept := lines[1:]
	writeRecordingCases(t, crate, kept...)
	// A re-record replaces cases.jsonl and its fingerprint; the shrink check compares the new
	// count with the last passing gate, not with the sha the old cases file had.
	metaPath := filepath.Join(crate, "recorded-from.json")
	metaRaw, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if err := json.Unmarshal(metaRaw, &meta); err != nil {
		t.Fatal(err)
	}
	fingerprint, err := record.FingerprintOf(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	meta["cases_sha256"] = fingerprint
	metaRaw, err = json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(metaPath, metaRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	err = runDiff([]string{"--accept-smaller-recording", crate}, false)
	if err == nil || !strings.Contains(err.Error(), "diff does not support --accept-smaller-recording") {
		t.Fatalf("diff accepted the gate-only flag: %v", err)
	}
	err = runDiff([]string{crate}, true)
	if err == nil || !strings.Contains(err.Error(), "gate: recording: the recording shrank:") ||
		!strings.Contains(err.Error(), "--accept-smaller-recording") {
		t.Fatalf("gate after shrinking the recording = %v", err)
	}
	after := gateAuditEntryForTest(t, crate)
	if after.Gate == nil || after.Gate.Passed || !containsAuditName(after.Gate.Failed, "recording") {
		t.Fatalf("failed gate audit = %+v, want recording in failed checks", after.Gate)
	}
	if got := readKnownDiffBaseline(crate); got == nil || got.RecordedCases == nil || *got.RecordedCases != before {
		t.Fatalf("failed gate changed the recorded count: %+v", got)
	}

	if err := runDiff([]string{"--accept-smaller-recording", crate}, true); err != nil {
		t.Fatalf("gate with explicit acceptance: %v", err)
	}
	if got := readKnownDiffBaseline(crate); got == nil || got.RecordedCases == nil || *got.RecordedCases != len(kept) {
		t.Fatalf("accepted baseline = %+v, want %d recorded cases", got, len(kept))
	}
	accepted := gateAuditEntryForTest(t, crate)
	if accepted.Gate == nil || !accepted.Gate.Passed {
		t.Fatalf("accepted gate audit = %+v, want passed", accepted.Gate)
	}
	found := false
	for _, note := range accepted.Notes {
		if strings.Contains(note, "accepted with --accept-smaller-recording") {
			found = true
		}
	}
	if !found {
		t.Fatalf("accepted gate notes = %v, want the acceptance note", accepted.Notes)
	}
}

func TestSaveGateBaselineRecordsAndClearsAcceptedDropped(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "known-diffs.json"), []byte("[]"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeRecordingCases(t, dir, `{"fn":"f","args":[1],"ok":2}`)

	accepted := uint64(3)
	if err := saveGateBaselineWithDropped(dir, nil, nil, 0, &accepted); err != nil {
		t.Fatal(err)
	}
	baseline := readKnownDiffBaseline(dir)
	if baseline == nil || baseline.DroppedAccepted == nil || *baseline.DroppedAccepted != 3 {
		t.Fatalf("saved baseline = %+v, want dropped_accepted 3", baseline)
	}
	if baseline.KnownDiffsAccepted != nil {
		t.Fatalf("saved baseline = %+v, want no known-diffs count", baseline)
	}

	// A later passing gate without --accept-dropped replaces the review, as upstream does.
	if err := saveGateBaseline(dir, nil, nil, 0); err != nil {
		t.Fatal(err)
	}
	baseline = readKnownDiffBaseline(dir)
	if baseline == nil || baseline.DroppedAccepted != nil {
		t.Fatalf("saved baseline = %+v, want the earlier dropped acceptance cleared", baseline)
	}
}
