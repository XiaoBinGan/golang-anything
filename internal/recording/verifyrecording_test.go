package recording

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const verifyCases = "{\"fn\":\"f\",\"args\":[1],\"ok\":2}\n" +
	"{\"fn\":\"f\",\"args\":[2],\"ok\":3}\n"

func newVerifyFixture(t *testing.T, cases string) (string, string, VerifyManifest, map[string]any) {
	t.Helper()
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "src", "a.ts"), "export function f(x: number) { return x + 1 }\n")
	writeTestFile(t, filepath.Join(root, "util.ts"), "export function u(x: number) { return x }\n")
	crate := filepath.Join(root, "rust", "demo")
	writeTestFile(t, filepath.Join(crate, CasesFile), cases)
	manifest := VerifyManifest{
		InspectionManifest: InspectionManifest{
			Language: LangTS,
			Exports:  []string{"f"},
		},
		Root:  root,
		Unit:  "src",
		Files: []string{"src/a.ts", "util.ts"},
	}
	snapshot, err := SnapshotFiles(root, manifest.Files)
	if err != nil {
		t.Fatalf("SnapshotFiles: %v", err)
	}
	saved := map[string]any{
		"fingerprint":    snapshot.Hash,
		"files":          snapshot.Files,
		FileDigestsField: stringDigests(snapshot.Digests),
		closureField:     closureVersion,
		"time_zone":      TimeZone(crate),
		"cases":          len(rustLines(cases)),
		"cases_hash":     casesHashOf(cases, len(rustLines(cases))),
		"generated":      5,
		"dropped":        0,
	}
	writeSaved(t, crate, saved)
	return root, crate, manifest, saved
}

func stringDigests(digests FileDigests) map[string]any {
	out := make(map[string]any, len(digests))
	for file, digest := range digests {
		out[file] = digest
	}
	return out
}

func writeSaved(t *testing.T, crate string, saved map[string]any) {
	t.Helper()
	data, err := json.Marshal(saved)
	if err != nil {
		t.Fatalf("marshal recorded-from: %v", err)
	}
	writeTestFile(t, filepath.Join(crate, RecordedFromFile), string(data))
}

func TestVerifyAcceptsAFreshRecordingAndReportsCounts(t *testing.T) {
	_, crate, manifest, _ := newVerifyFixture(t, verifyCases)
	v := Verify(crate, manifest, VerifyOptions{PerExport: true})
	if !v.OK() {
		t.Fatalf("fresh recording failed: %v", v.Problems)
	}
	if v.Cases != 2 || v.Generated == nil || *v.Generated != 5 || v.Dropped == nil || *v.Dropped != 0 {
		t.Fatalf("verdict = %#v", v)
	}
	if v.Legacy || len(v.Notes) != 0 {
		t.Fatalf("fresh recording carried legacy or notes: %#v", v)
	}
	manifest.Exports = append(manifest.Exports, "missing")
	if v := Verify(crate, manifest, VerifyOptions{PerExport: true}); v.OK() ||
		!strings.Contains(v.Refusal(), "no recorded case for missing") {
		t.Fatalf("per-export gap was accepted: %#v", v)
	}
	if v := Verify(crate, manifest, VerifyOptions{}); !v.OK() {
		t.Fatalf("per-export check ran when not asked for: %#v", v)
	}
}

func TestVerifyMakesLegacyRecordingExplicit(t *testing.T) {
	_, crate, manifest, saved := newVerifyFixture(t, verifyCases)
	manifest.Exports = nil
	delete(saved, "cases_hash")
	writeSaved(t, crate, saved)
	v := Verify(crate, manifest, VerifyOptions{})
	if v.OK() || !strings.Contains(v.Refusal(), "has no fingerprint or case hash") {
		t.Fatalf("missing case hash was accepted: %#v", v)
	}
	writeTestFile(t, filepath.Join(crate, ManifestFile), "{\"legacy_recording\": true}\n")
	v = Verify(crate, manifest, VerifyOptions{})
	if !v.OK() || !v.Legacy {
		t.Fatalf("marked legacy recording failed: %#v", v)
	}
	if len(v.Notes) != 1 || !strings.Contains(v.Notes[0], "legacy recording") {
		t.Fatalf("legacy note = %#v", v.Notes)
	}

	if err := os.Remove(filepath.Join(crate, RecordedFromFile)); err != nil {
		t.Fatalf("remove recorded-from: %v", err)
	}
	if v := Verify(crate, manifest, VerifyOptions{}); !v.OK() || !v.Legacy {
		t.Fatalf("legacy recording without recorded-from failed: %#v", v)
	}
}

func TestVerifyRefusesAMissingRecordedFromOrCasesFile(t *testing.T) {
	_, crate, manifest, _ := newVerifyFixture(t, verifyCases)
	if err := os.Remove(filepath.Join(crate, RecordedFromFile)); err != nil {
		t.Fatalf("remove recorded-from: %v", err)
	}
	v := Verify(crate, manifest, VerifyOptions{})
	if v.OK() || !strings.Contains(v.Refusal(), "recorded-from.json is missing or unreadable") {
		t.Fatalf("missing recorded-from was accepted: %#v", v)
	}

	_, crate, manifest, _ = newVerifyFixture(t, verifyCases)
	if err := os.Remove(filepath.Join(crate, CasesFile)); err != nil {
		t.Fatalf("remove cases: %v", err)
	}
	v = Verify(crate, manifest, VerifyOptions{})
	if v.OK() || !strings.Contains(v.Refusal(), "cases.jsonl is missing although recorded-from.json") {
		t.Fatalf("missing cases were accepted: %#v", v)
	}
}

func TestVerifyRefusesEditedCasesButAllowsAppending(t *testing.T) {
	_, crate, manifest, _ := newVerifyFixture(t, verifyCases)
	writeTestFile(t, filepath.Join(crate, CasesFile),
		strings.Replace(verifyCases, "\"ok\":2", "\"ok\":99", 1))
	v := Verify(crate, manifest, VerifyOptions{})
	if v.OK() || !strings.Contains(v.Refusal(), "changed since `record` wrote it") {
		t.Fatalf("edited cases were accepted: %#v", v)
	}
	writeTestFile(t, filepath.Join(crate, CasesFile),
		verifyCases+"{\"fn\":\"f\",\"args\":[3],\"ok\":4}\n")
	v = Verify(crate, manifest, VerifyOptions{})
	if !v.OK() || v.Cases != 3 {
		t.Fatalf("appended case was refused or uncounted: %#v", v)
	}
}

func TestVerifyNamesChangedAddedAndRemovedOriginalFiles(t *testing.T) {
	root, crate, manifest, _ := newVerifyFixture(t, verifyCases)
	writeTestFile(t, filepath.Join(root, "src", "a.ts"), "export function f(x: number) { return x - 1 }\n")
	writeTestFile(t, filepath.Join(root, "src", "b.ts"), "export const b = 1;\n")
	if err := os.Remove(filepath.Join(root, "util.ts")); err != nil {
		t.Fatalf("remove util.ts: %v", err)
	}
	manifest.Files = []string{"src/a.ts", "src/b.ts"}
	v := Verify(crate, manifest, VerifyOptions{})
	want := "src changed since it was recorded (changed: src/a.ts; added: src/b.ts; " +
		"removed: util.ts (imported))"
	if v.OK() || !strings.Contains(v.Refusal(), want) {
		t.Fatalf("stale verdict = %q, want it to contain %q", v.Refusal(), want)
	}
}

func TestVerifySeesAChangedFileEvenWhenTheFingerprintMatches(t *testing.T) {
	root, crate, manifest, saved := newVerifyFixture(t, verifyCases)
	writeTestFile(t, filepath.Join(root, "src", "a.ts"), "export function f(x: number) { return x * 2 }\n")
	now, err := SnapshotFiles(root, manifest.Files)
	if err != nil {
		t.Fatalf("SnapshotFiles: %v", err)
	}
	saved["fingerprint"] = now.Hash
	writeSaved(t, crate, saved)
	v := Verify(crate, manifest, VerifyOptions{})
	if v.OK() || !strings.Contains(v.Refusal(), "changed since it was recorded (changed: src/a.ts)") {
		t.Fatalf("digest-only change was accepted: %#v", v)
	}
}

func TestVerifyRefusesLooseningAfterRecord(t *testing.T) {
	_, crate, manifest, saved := newVerifyFixture(t, verifyCases)
	saved["loosened"] = map[string]any{"float_tolerance": 0.5, "ignore_key_order": false}
	writeSaved(t, crate, saved)
	v := Verify(crate, manifest, VerifyOptions{})
	if v.OK() || !strings.Contains(v.Refusal(), "float tolerance 0.5 -> none") {
		t.Fatalf("loosened tolerance was accepted: %#v", v)
	}
	tolerance := 0.5
	manifest.FloatTolerance = &tolerance
	if v := Verify(crate, manifest, VerifyOptions{}); !v.OK() {
		t.Fatalf("recording matching its settings failed: %#v", v)
	}

	saved["loosened"] = map[string]any{
		"float_tolerance": 0.5, "ignore_key_order": false, "messages": true,
	}
	writeSaved(t, crate, saved)
	v = Verify(crate, manifest, VerifyOptions{})
	if v.OK() || !strings.Contains(v.Refusal(), "error messages were compared") {
		t.Fatalf("turning messages off was accepted: %#v", v)
	}
	manifest.Messages = true
	if v := Verify(crate, manifest, VerifyOptions{}); !v.OK() {
		t.Fatalf("messages on failed: %#v", v)
	}

	manifest = VerifyManifest{
		InspectionManifest: InspectionManifest{Language: LangGo, Exports: []string{"f"}},
		Root:               manifest.Root,
		Unit:               "src",
		Files:              []string{"src/a.ts", "util.ts"},
		NoMessages:         true,
	}
	saved["loosened"] = map[string]any{"no_messages": false}
	writeSaved(t, crate, saved)
	v = Verify(crate, manifest, VerifyOptions{})
	if v.OK() || !strings.Contains(v.Refusal(), "error text was compared and no longer is") {
		t.Fatalf("no-messages after record was accepted: %#v", v)
	}
}

func TestVerifyDroppedInputsNeedAnExplicitAllowance(t *testing.T) {
	_, crate, manifest, saved := newVerifyFixture(t, verifyCases)
	saved["dropped"] = 3
	saved["generated"] = 7
	writeSaved(t, crate, saved)
	v := Verify(crate, manifest, VerifyOptions{})
	if v.OK() || !strings.Contains(v.Refusal(), "could not record 3 of the 7 cases") {
		t.Fatalf("dropped cases were accepted: %#v", v)
	}
	accepted := uint64(3)
	v = Verify(crate, manifest, VerifyOptions{AcceptDropped: &accepted})
	if !v.OK() {
		t.Fatalf("accepted dropped cases still failed: %v", v.Problems)
	}
	tooFew := uint64(2)
	if v := Verify(crate, manifest, VerifyOptions{AcceptDropped: &tooFew}); v.OK() {
		t.Fatalf("allowance below the dropped count was accepted: %#v", v)
	}
}

func TestVerifyNotesAnOriginalThatIsNotFound(t *testing.T) {
	_, crate, manifest, _ := newVerifyFixture(t, verifyCases)
	manifest.Files = nil
	manifest.Root = t.TempDir()
	v := Verify(crate, manifest, VerifyOptions{})
	if !v.OK() {
		t.Fatalf("missing original failed the recording: %v", v.Problems)
	}
	if len(v.Notes) != 1 || !strings.Contains(v.Notes[0], "was not found") {
		t.Fatalf("notes = %#v, want the skipped stale check", v.Notes)
	}
}

func TestFingerprintAndSnapshotManifestCoverStaticImports(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "src", "a.ts"),
		"import { helper } from \"../util\"\nexport function f(x: number) { return helper(x) }\n")
	writeTestFile(t, filepath.Join(root, "util.ts"), "export const helper = (x: number) => x + 1\n")
	manifest := VerifyManifest{
		InspectionManifest: InspectionManifest{Language: LangTS},
		Root:               root,
		Unit:               "src/a.ts",
		Files:              []string{"src/a.ts"},
	}
	snapshot, ok := SnapshotManifest(manifest)
	if !ok {
		t.Fatal("SnapshotManifest failed for a readable unit")
	}
	want, err := SnapshotOf(root, []string{"src/a.ts"}, LangTS)
	if err != nil {
		t.Fatalf("SnapshotOf: %v", err)
	}
	if snapshot.Hash != want.Hash || snapshot.Files != want.Files || snapshot.Files != 2 {
		t.Fatalf("SnapshotManifest = %#v, want the imported snapshot %#v", snapshot, want)
	}
	if len(snapshot.Digests) != 2 || snapshot.Digests["util.ts"] == "" {
		t.Fatalf("SnapshotManifest digests = %#v, want the unit and its import", snapshot.Digests)
	}
	hash, files, ok := Fingerprint(manifest)
	if !ok || hash != snapshot.Hash || files != snapshot.Files {
		t.Fatalf("Fingerprint = %q, %d, %t; want %q, %d, true", hash, files, ok, snapshot.Hash, snapshot.Files)
	}
	writeTestFile(t, filepath.Join(root, "util.ts"), "export const helper = (x: number) => x - 1\n")
	changed, ok := SnapshotManifest(manifest)
	if !ok || changed.Hash == snapshot.Hash || changed.Digests["util.ts"] == snapshot.Digests["util.ts"] {
		t.Fatalf("a changed import kept the snapshot: before=%#v after=%#v", snapshot, changed)
	}
}

func TestFingerprintAndSnapshotManifestRefuseAMissingUnit(t *testing.T) {
	manifest := VerifyManifest{
		InspectionManifest: InspectionManifest{Language: LangTS},
		Root:               t.TempDir(),
		Unit:               "src/missing.ts",
	}
	if snapshot, ok := SnapshotManifest(manifest); ok || snapshot.Hash != "" || snapshot.Files != 0 {
		t.Fatalf("SnapshotManifest on a missing unit = %#v, %t", snapshot, ok)
	}
	if hash, files, ok := Fingerprint(manifest); ok || hash != "" || files != 0 {
		t.Fatalf("Fingerprint on a missing unit = %q, %d, %t", hash, files, ok)
	}
}

func TestIsStaleProblemSeparatesStaleRecordingsFromOtherDamage(t *testing.T) {
	for _, problem := range []string{
		"src changed since it was recorded (changed: src/a.ts): re-run `rust-anything record`",
		"the recording's fingerprint does not cover (libs/helper.ts)",
	} {
		if !IsStaleProblem(problem) {
			t.Errorf("IsStaleProblem(%q) = false, want true", problem)
		}
	}
	for _, problem := range []string{
		"cases.jsonl changed since `record` wrote it: its 2 recorded lines were edited or removed",
		"recorded-from.json is missing or unreadable",
		"no recorded case for f: a port nothing checks proves nothing",
	} {
		if IsStaleProblem(problem) {
			t.Errorf("IsStaleProblem(%q) = true, want false", problem)
		}
	}
}
