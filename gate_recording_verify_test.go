package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/recording"
)

func writeModernRecordingManifest(t *testing.T, crate, unit string, files, exports []string, blocked map[string]string) {
	t.Helper()
	type export struct {
		Name    string `json:"name"`
		Blocked string `json:"blocked"`
	}
	doc := map[string]any{
		"schema": "golang-anything/port@1",
		"unit":   unit,
		"crate":  "example.com/modern",
		"files":  files,
	}
	items := make([]export, 0, len(exports))
	for _, name := range exports {
		items = append(items, export{Name: name, Blocked: blocked[name]})
	}
	doc["exports"] = items
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeModernVerifyFixture lays out a repository with one TypeScript unit and a crate whose
// recorded-from.json is written by the modern recording helpers (fingerprint, file digests,
// case hash). It returns the manifest Verify resolves from the crate.
func writeModernVerifyFixture(t *testing.T, lines ...string) (root, crate string, manifest recording.VerifyManifest) {
	t.Helper()
	root = t.TempDir()
	writeTestSource(t, filepath.Join(root, "src", "unit.ts"), "export function f(x: number) { return x + 1 }\n")
	crate = filepath.Join(root, "ports", "demo")
	writeModernRecordingManifest(t, crate, "src/unit.ts", []string{"src/unit.ts"}, []string{"f"}, nil)
	var err error
	manifest, err = modernRecordingVerifyManifest(crate)
	if err != nil {
		t.Fatalf("modernRecordingVerifyManifest: %v", err)
	}
	writeModernRecordingCases(t, crate, lines...)
	snapshot, err := recording.SnapshotFiles(manifest.Root, manifest.Files)
	if err != nil {
		t.Fatalf("SnapshotFiles: %v", err)
	}
	if err := recording.SaveRecordedFrom(crate, manifest, snapshot, nil, map[string]any{
		"generated": uint64(3),
		"dropped":   uint64(0),
	}); err != nil {
		t.Fatalf("SaveRecordedFrom: %v", err)
	}
	return root, crate, manifest
}

func writeTestSource(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeModernRecordingCases(t *testing.T, crate string, lines ...string) {
	t.Helper()
	body := strings.Join(lines, "\n")
	if len(lines) > 0 {
		body += "\n"
	}
	if err := os.WriteFile(filepath.Join(crate, recording.CasesFile), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// refreshModernRecordedFrom rewrites the snapshot and case receipt in recorded-from.json after
// a test edits the original or the recording as a re-record would, keeping the rest of the
// saved metadata (including the legacy freshness keys) intact.
func refreshModernRecordedFrom(t *testing.T, crate string) {
	t.Helper()
	manifest, err := modernRecordingVerifyManifest(crate)
	if err != nil {
		t.Fatalf("modernRecordingVerifyManifest: %v", err)
	}
	snapshot, err := recording.SnapshotFiles(manifest.Root, manifest.Files)
	if err != nil {
		t.Fatalf("SnapshotFiles: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(crate, recording.RecordedFromFile))
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		"unit", "files", "fingerprint", "file_sha256", "closure", "loosened",
		"time_zone", "locale", "cases", "cases_hash",
	} {
		delete(saved, key)
	}
	if err := recording.SaveRecordedFrom(crate, manifest, snapshot, nil, saved); err != nil {
		t.Fatalf("SaveRecordedFrom: %v", err)
	}
}

func TestModernRecordingVerifyAdapterMapsGoManifest(t *testing.T) {
	root, crate, manifest := writeModernVerifyFixture(t,
		`{"fn":"f","args":[1],"ok":2}`,
		`{"fn":"f","args":[2],"ok":3}`,
	)
	if manifest.Root != root || manifest.Language != recording.LangTS {
		t.Fatalf("adapter root/language = %q/%q, want %q/ts", manifest.Root, manifest.Language, root)
	}
	if len(manifest.Files) != 1 || manifest.Files[0] != "src/unit.ts" {
		t.Fatalf("adapter files = %v", manifest.Files)
	}

	// A blocked export stays in the original and is not demanded by per-export verification.
	writeModernRecordingManifest(t, crate, "src/unit.ts", []string{"src/unit.ts"},
		[]string{"f", "blockedExport"}, map[string]string{"blockedExport": "stays in the original"})
	verified, present, err := verifyModernRecording(crate, true)
	if err != nil || !present {
		t.Fatalf("verifyModernRecording = %#v, present %v, err %v", verified, present, err)
	}
	if !verified.OK() || verified.Cases != 2 {
		t.Fatalf("fresh modern recording = %#v", verified)
	}
	if verified.Generated == nil || *verified.Generated != 3 || verified.Dropped == nil || *verified.Dropped != 0 {
		t.Fatalf("modern counts = %#v, want generated 3 and dropped 0", verified)
	}

	// A portable export with no recorded case is refused only when the caller asks for the
	// per-export rule the gate uses.
	writeModernRecordingManifest(t, crate, "src/unit.ts", []string{"src/unit.ts"},
		[]string{"f", "missing"}, nil)
	verified, _, err = verifyModernRecording(crate, true)
	if err != nil {
		t.Fatalf("verifyModernRecording missing export: %v", err)
	}
	if verified.OK() || !strings.Contains(verified.Refusal(), "no recorded case for missing") {
		t.Fatalf("per-export missing case was accepted: %#v", verified)
	}
	verified, _, err = verifyModernRecording(crate, false)
	if err != nil || !verified.OK() {
		t.Fatalf("per-export rule ran when not requested: %#v, err %v", verified, err)
	}
}

func TestModernRecordingVerifyAdapterSkipsOlderGoMetadata(t *testing.T) {
	crate := t.TempDir()
	if err := os.WriteFile(filepath.Join(crate, recording.RecordedFromFile),
		[]byte(`{"unit":"src/unit.ts","sha256":"aa","cases_sha256":"bb","manifest_sha256":"cc"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if modernRecordedFrom(crate) {
		t.Fatal("older Go metadata was classified as a modern recording")
	}
	if verified, present, err := verifyModernRecording(crate, true); present || verified != nil || err != nil {
		t.Fatalf("older metadata entered modern verification: %#v, present %v, err %v", verified, present, err)
	}
}

func TestModernRecordingVerifyAdapterRefusesStaleAndEditedCases(t *testing.T) {
	root, crate, _ := writeModernVerifyFixture(t,
		`{"fn":"f","args":[1],"ok":2}`,
		`{"fn":"f","args":[2],"ok":3}`,
	)
	writeTestSource(t, filepath.Join(root, "src", "unit.ts"), "export function f(x: number) { return x - 1 }\n")
	verified, present, err := verifyModernRecording(crate, true)
	if err != nil || !present {
		t.Fatalf("stale verification: %#v, present %v, err %v", verified, present, err)
	}
	if verified.OK() || !strings.Contains(verified.Refusal(), "changed since it was recorded") {
		t.Fatalf("stale original was accepted: %#v", verified)
	}

	// Appending a case is allowed because the recorded prefix is intact.
	freshRoot, freshCrate, _ := writeModernVerifyFixture(t,
		`{"fn":"f","args":[1],"ok":2}`,
		`{"fn":"f","args":[2],"ok":3}`,
	)
	_ = freshRoot
	writeModernRecordingCases(t, freshCrate,
		`{"fn":"f","args":[1],"ok":2}`,
		`{"fn":"f","args":[2],"ok":3}`,
		`{"fn":"f","args":[3],"ok":4}`,
	)
	verified, _, err = verifyModernRecording(freshCrate, true)
	if err != nil || !verified.OK() || verified.Cases != 3 {
		t.Fatalf("appended case was refused or uncounted: %#v, err %v", verified, err)
	}

	// Editing an existing line changes the recorded prefix hash even when the case still parses.
	writeModernRecordingCases(t, freshCrate,
		`{"fn":"f","args":[1],"ok":2,"from":{"source":"manual"}}`,
		`{"fn":"f","args":[2],"ok":3}`,
	)
	verified, _, err = verifyModernRecording(freshCrate, true)
	if err != nil {
		t.Fatalf("tampered verification: %v", err)
	}
	if verified.OK() || !strings.Contains(verified.Refusal(), "changed since `record` wrote it") {
		t.Fatalf("edited case was accepted: %#v", verified)
	}
}

func TestRecordingShrinkCreditsVerifiedMinimization(t *testing.T) {
	_, crate, _ := writeModernVerifyFixture(t,
		`{"fn":"f","args":[1],"ok":2}`,
		`{"fn":"f","args":[2],"ok":3}`,
	)
	path := filepath.Join(crate, recording.RecordedFromFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	hash, _ := saved["cases_hash"].(string)
	saved["minimized"] = map[string]any{
		"from":      10,
		"dropped":   8,
		"from_hash": "aaaaaaaaaaaaaaaa",
		"to_hash":   hash,
	}
	raw, err = json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	verified, present, err := verifyModernRecording(crate, true)
	if err != nil || !present || !verified.OK() {
		t.Fatalf("minimized verification = %#v, present %v, err %v", verified, present, err)
	}
	if got, ok := verified.MinimizedFrom(10); !ok || got.Dropped != 8 {
		t.Fatalf("MinimizedFrom = %#v, %v", got, ok)
	}
	old := 10
	baseline := &knownDiffBaseline{RecordedCases: &old}
	review := checkRecordingShrinkWithVerified(crate, baseline, false, verified)
	want := "the recording has 2 cases, 10 at the last passing gate: accepted as minimized (8 dropped)"
	if review == nil || !review.Passed || review.Note != want {
		t.Fatalf("verified minimized shrink = %+v, want note %q", review, want)
	}
	// The older path has no verified receipt to credit and keeps refusing the shrink.
	if legacy := checkRecordingShrink(crate, baseline, false); legacy == nil || legacy.Passed {
		t.Fatalf("legacy shrink review credited a modern receipt: %+v", legacy)
	}
}

func TestGateChecksModernRecordingBeforeComparingCases(t *testing.T) {
	_, crate, _ := writeModernVerifyFixture(t,
		`{"fn":"f","args":[1],"ok":2}`,
		`{"fn":"f","args":[2],"ok":3}`,
	)
	// The changed answer would also be a comparison mismatch. The recording check runs first,
	// so the gate reports the edited recording instead of asking the driver to answer it.
	writeModernRecordingCases(t, crate,
		`{"fn":"f","args":[1],"ok":99}`,
		`{"fn":"f","args":[2],"ok":3}`,
	)
	err := runDiff([]string{crate}, true)
	if err == nil || !strings.Contains(err.Error(), "gate: recording:") ||
		!strings.Contains(err.Error(), "changed since `record` wrote it") {
		t.Fatalf("gate on edited modern cases = %v, want recording refusal before comparison", err)
	}
}

func TestGateUsesModernRecordingVerification(t *testing.T) {
	repo := t.TempDir()
	crate := filepath.Join(repo, "testdata", "sample", "port-rs")
	copyFixtureTree(t, filepath.Join("testdata", "sample", "port-rs"), crate)
	original := filepath.Join(repo, "testdata", "sample", "src", "text.ts")
	copyFixtureTree(t, filepath.Join("testdata", "sample", "src", "text.ts"), original)
	if err := os.WriteFile(filepath.Join(repo, "go.mod"),
		[]byte("module github.com/XiaoBinGan/golang-anything\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest, err := modernRecordingVerifyManifest(crate)
	if err != nil {
		t.Fatalf("modernRecordingVerifyManifest: %v", err)
	}
	snapshot, err := recording.SnapshotFiles(manifest.Root, manifest.Files)
	if err != nil {
		t.Fatalf("SnapshotFiles: %v", err)
	}
	if err := recording.SaveRecordedFrom(crate, manifest, snapshot, nil, map[string]any{
		"generated": uint64(317),
		"dropped":   uint64(0),
	}); err != nil {
		t.Fatalf("SaveRecordedFrom: %v", err)
	}
	if err := runDiff([]string{crate}, true); err != nil {
		t.Fatalf("gate on a fresh modern recording: %v", err)
	}
	entry := gateAuditEntryForTest(t, crate)
	if entry.Gate == nil || !entry.Gate.Passed || len(entry.Gate.Failed) != 0 {
		t.Fatalf("fresh modern gate audit = %+v, want a passed gate", entry.Gate)
	}
	foundVerdict := false
	for _, note := range entry.Notes {
		if strings.HasPrefix(note, "317 recorded, unchanged since `record` wrote it") {
			foundVerdict = true
		}
	}
	if !foundVerdict {
		t.Fatalf("fresh modern gate notes = %v, want the verification verdict", entry.Notes)
	}

	// The modern metadata has no sha256 field, so the old freshness checks do not see this
	// change. recording.Verify must catch it in the gate.
	raw, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(original, append(raw, []byte("\nexport const changed = 1;\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	err = runDiff([]string{crate}, true)
	if err == nil || !strings.Contains(err.Error(), "gate: recording:") ||
		!strings.Contains(err.Error(), "changed since it was recorded") {
		t.Fatalf("gate after changing the original = %v, want modern recording refusal", err)
	}
}

func TestModernRecordingAcceptedDroppedInputsNeedTheOwnerCount(t *testing.T) {
	_, crate, _ := writeModernVerifyFixture(t,
		`{"fn":"f","args":[1],"ok":2}`,
		`{"fn":"f","args":[2],"ok":3}`,
	)
	path := filepath.Join(crate, recording.RecordedFromFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	saved["generated"] = 5
	saved["dropped"] = 2
	raw, err = json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	refused, present, err := verifyModernRecordingWith(crate, true, nil)
	if err != nil || !present || refused.OK() {
		t.Fatalf("dropped inputs without acceptance = %#v, present %v, err %v", refused, present, err)
	}
	if !strings.Contains(refused.Refusal(), "could not record 2 of the 5") {
		t.Fatalf("dropped refusal = %q", refused.Refusal())
	}
	tooFew := uint64(1)
	refused, _, err = verifyModernRecordingWith(crate, true, &tooFew)
	if err != nil || refused.OK() {
		t.Fatalf("one accepted input cleared two dropped = %#v, err %v", refused, err)
	}
	accepted := uint64(2)
	verified, _, err := verifyModernRecordingWith(crate, true, &accepted)
	if err != nil || !verified.OK() || verified.Dropped == nil || *verified.Dropped != 2 {
		t.Fatalf("two accepted dropped inputs = %#v, err %v", verified, err)
	}
}
