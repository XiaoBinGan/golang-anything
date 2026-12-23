package recording

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fileURL(path string, host string) string {
	return (&url.URL{Scheme: "file", Host: host, Path: filepath.ToSlash(path)}).String()
}

func TestRanFilesKeepsOnlyExistingFilesUnderTheRoot(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "run.ts"), "export const ran = 1\n")
	writeTestFile(t, filepath.Join(root, "src", "a.ts"), "export const a = 1\n")
	outside := filepath.Join(t.TempDir(), "outside.ts")
	writeTestFile(t, outside, "export const outside = 1\n")
	crate := filepath.Join(root, "rust", "demo")
	writeTestFile(t, filepath.Join(crate, RecordedFromFile), `{"ran":["run.ts","src","gone.ts","`+
		filepath.ToSlash(outside)+`"]}`)

	ran, ok := RanFiles(crate, VerifyManifest{Root: root, Unit: "src"})
	if !ok {
		t.Fatal("RanFiles reported no ran list")
	}
	want := realPath(filepath.Join(root, "run.ts"))
	if len(ran) != 1 || ran[0] != want {
		t.Fatalf("RanFiles = %v, want only %s", ran, want)
	}

	writeTestFile(t, filepath.Join(crate, RecordedFromFile), `{"ran":[]}`)
	if ran, ok := RanFiles(crate, VerifyManifest{Root: root}); !ok || len(ran) != 0 {
		t.Fatalf("empty ran list = %v, %v; want true, empty", ran, ok)
	}
	writeTestFile(t, filepath.Join(crate, RecordedFromFile), `{}`)
	if _, ok := RanFiles(crate, VerifyManifest{Root: root}); ok {
		t.Fatal("a recording without ran was reported as having one")
	}
	writeTestFile(t, filepath.Join(crate, RecordedFromFile), `{"ran":"run.ts"}`)
	if _, ok := RanFiles(crate, VerifyManifest{Root: root}); ok {
		t.Fatal("a non-array ran was reported as a ran list")
	}
}

func TestNodeRanReadsOnlyLiveOriginalSources(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "src", "a.ts")
	writeTestFile(t, a, "export const a = 1\n")
	writeTestFile(t, filepath.Join(root, "src", "b.ts"), "export const b = 1\n")
	writeTestFile(t, filepath.Join(root, "src", "my file.ts"), "export const spaced = 1\n")
	writeTestFile(t, filepath.Join(root, "node_modules", "dep.ts"), "export const dep = 1\n")
	writeTestFile(t, filepath.Join(root, "sub", "Cargo.toml"), "[package]\nname = \"x\"\n")
	writeTestFile(t, filepath.Join(root, "sub", "crate.ts"), "export const crate = 1\n")
	writeTestFile(t, filepath.Join(root, "src", "other.py"), "x = 1\n")
	writeTestFile(t, filepath.Join(root, "src", "zero.ts"), "export const zero = 1\n")

	reports := t.TempDir()
	writeTestFile(t, filepath.Join(reports, "one.json"), `{"result":[
		{"url":`+quotedJSON(fileURL(a, ""))+`,"functions":[{"ranges":[{"count":0},{"count":2}]}]},
		{"url":`+quotedJSON(fileURL(filepath.Join(root, "src", "my file.ts"), "localhost"))+`,"functions":[{"ranges":[{"count":1}]}]}
	]}`)
	writeTestFile(t, filepath.Join(reports, "two.json"), `{"result":[
		{"url":`+quotedJSON(fileURL(filepath.Join(root, "src", "b.ts"), ""))+`,"functions":[{"ranges":[{"count":0}]}]},
		{"url":`+quotedJSON(fileURL(filepath.Join(root, "src", "zero.ts"), ""))+`,"functions":[{"ranges":[{"count":1.5}]}]},
		{"url":`+quotedJSON(fileURL(filepath.Join(root, "node_modules", "dep.ts"), ""))+`,"functions":[{"ranges":[{"count":1}]}]},
		{"url":`+quotedJSON(fileURL(filepath.Join(root, "sub", "crate.ts"), ""))+`,"functions":[{"ranges":[{"count":1}]}]},
		{"url":`+quotedJSON(fileURL(filepath.Join(root, "src", "other.py"), ""))+`,"functions":[{"ranges":[{"count":1}]}]}
	]}`)
	writeTestFile(t, filepath.Join(reports, "notes.txt"), "not a report")
	if err := os.Mkdir(filepath.Join(reports, "folder.json"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	ran, err := NodeRan(reports, VerifyManifest{Root: root, InspectionManifest: InspectionManifest{Language: LangTS}})
	if err != nil {
		t.Fatalf("NodeRan: %v", err)
	}
	want := []string{
		realPath(filepath.Join(root, "src", "a.ts")),
		realPath(filepath.Join(root, "src", "my file.ts")),
	}
	if strings.Join(ran, "|") != strings.Join(want, "|") {
		t.Fatalf("NodeRan = %v, want %v", ran, want)
	}

	empty, err := NodeRan(filepath.Join(reports, "missing"), VerifyManifest{Root: root})
	if err != nil || len(empty) != 0 {
		t.Fatalf("missing coverage directory = %v, %v; want empty, nil", empty, err)
	}
}

func TestNodeRanRefusesAMalformedReport(t *testing.T) {
	root := t.TempDir()
	reports := t.TempDir()
	writeTestFile(t, filepath.Join(reports, "bad.json"), "{not json")
	_, err := NodeRan(reports, VerifyManifest{Root: root})
	if err == nil || !strings.Contains(err.Error(), "bad.json") {
		t.Fatalf("NodeRan error = %v, want the malformed report named", err)
	}
}

func TestOriginalDigestsCoversRanFilesAndSeesTheirChanges(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "src", "a.ts"), "export const a = 1\n")
	writeTestFile(t, filepath.Join(root, "run.ts"), "export const ran = 1\n")
	writeTestFile(t, filepath.Join(root, "untouched.ts"), "export const untouched = 1\n")
	crate := filepath.Join(root, "rust", "demo")
	writeTestFile(t, filepath.Join(crate, RecordedFromFile), `{"ran":["run.ts","gone.ts"]}`)
	manifest := VerifyManifest{Root: root, Unit: "src"}

	digests, ok := OriginalDigests(crate, manifest)
	if !ok {
		t.Fatal("OriginalDigests could not read the unit")
	}
	if len(digests) != 2 {
		t.Fatalf("digests cover %v, want src/a.ts and run.ts", digests)
	}
	if digests["src/a.ts"] == "" || digests["run.ts"] == "" {
		t.Fatalf("digests = %v, want both files keyed from the root", digests)
	}
	if _, present := digests["untouched.ts"]; present {
		t.Fatalf("digests included an untouched file outside the unit: %v", digests)
	}

	writeTestFile(t, filepath.Join(root, "run.ts"), "export const ran = 2\n")
	changed, ok := OriginalDigests(crate, manifest)
	if !ok || changed["run.ts"] == digests["run.ts"] {
		t.Fatalf("OriginalDigests did not see the changed ran file: before %q, after %q (ok=%v)",
			digests["run.ts"], changed["run.ts"], ok)
	}

	manifest.Root = t.TempDir()
	if _, ok := OriginalDigests(crate, manifest); ok {
		t.Fatal("OriginalDigests succeeded for a missing unit")
	}
}

func TestSnapshotWithRanCountsAFileOnceByItsRealPath(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "src", "a.ts"), "export const a = 1\n")
	writeTestFile(t, filepath.Join(root, "run.ts"), "export const ran = 1\n")
	base, err := SnapshotFiles(root, []string{"src/a.ts", "run.ts"})
	if err != nil {
		t.Fatalf("SnapshotFiles: %v", err)
	}
	combined, err := snapshotWithRan(root, []string{"src/a.ts"}, []string{"run.ts", "src/a.ts"})
	if err != nil {
		t.Fatalf("snapshotWithRan: %v", err)
	}
	if combined.Hash != base.Hash || combined.Files != base.Files || len(combined.Digests) != len(base.Digests) {
		t.Fatalf("deduplicated snapshot = %#v, want %#v", combined, base)
	}
}

func TestVerifySeesChangedAndRemovedRanFiles(t *testing.T) {
	root, crate, manifest, saved := newVerifyFixture(t, verifyCases)
	ranPath := filepath.Join(root, "run.ts")
	writeTestFile(t, ranPath, "export const ran = 1\n")
	snapshot, err := snapshotWithRan(root, manifest.Files, []string{"run.ts"})
	if err != nil {
		t.Fatalf("snapshotWithRan: %v", err)
	}
	saved["fingerprint"] = snapshot.Hash
	saved["files"] = snapshot.Files
	saved[FileDigestsField] = stringDigests(snapshot.Digests)
	saved[RanField] = []string{"run.ts"}
	writeSaved(t, crate, saved)
	if v := Verify(crate, manifest, VerifyOptions{}); !v.OK() {
		t.Fatalf("fresh recording with ran failed: %v", v.Problems)
	}

	writeTestFile(t, ranPath, "export const ran = 2\n")
	v := Verify(crate, manifest, VerifyOptions{})
	if v.OK() || !strings.Contains(v.Refusal(), "changed: run.ts (imported)") {
		t.Fatalf("changed ran file verdict = %#v", v)
	}

	if err := os.Remove(ranPath); err != nil {
		t.Fatalf("remove ran file: %v", err)
	}
	v = Verify(crate, manifest, VerifyOptions{})
	if v.OK() || !strings.Contains(v.Refusal(), "removed: run.ts (imported)") {
		t.Fatalf("removed ran file verdict = %#v", v)
	}
}

func quotedJSON(value string) string {
	data, _ := json.Marshal(value)
	return string(data)
}
