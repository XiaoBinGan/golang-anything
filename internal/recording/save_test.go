package recording

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestSaveFingerprintWritesSnapshotPolicyTimeZoneLocaleAndCases(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "src", "a.ts"),
		"import { u } from '../util'\nexport function f(x: number) { return u(x) }\n")
	writeTestFile(t, filepath.Join(root, "util.ts"), "export function u(x: number) { return x }\n")
	crate := filepath.Join(root, "rust", "demo")
	writeTestFile(t, filepath.Join(crate, CasesFile), verifyCases)
	tolerance := 0.2
	manifest := VerifyManifest{
		InspectionManifest: InspectionManifest{Language: LangTS, Exports: []string{"f"}},
		Root:               root,
		Unit:               "src",
		FloatTolerance:     &tolerance,
		IgnoreKeyOrder:     true,
		Messages:           true,
	}
	coverage := map[string]any{"lines": 10, "reached": 8}
	if err := SaveFingerprint(crate, manifest, coverage); err != nil {
		t.Fatalf("SaveFingerprint: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(crate, RecordedFromFile))
	if err != nil {
		t.Fatalf("read recorded-from.json: %v", err)
	}
	if !strings.HasSuffix(string(raw), "\n") {
		t.Fatal("recorded-from.json has no trailing newline")
	}
	saved, ok := readRecordedFrom(crate)
	if !ok {
		t.Fatal("recorded-from.json is not a readable JSON object")
	}
	snapshot, err := SnapshotOf(root, []string{"src/a.ts"}, LangTS)
	if err != nil {
		t.Fatalf("SnapshotOf: %v", err)
	}
	if saved["unit"] != "src" || !reflect.DeepEqual(asInt(saved["files"]), snapshot.Files) ||
		saved["fingerprint"] != snapshot.Hash {
		t.Fatalf("saved snapshot identity = %#v, want files=%d fingerprint=%s", saved, snapshot.Files, snapshot.Hash)
	}
	digests, _ := saved[FileDigestsField].(map[string]any)
	if !reflect.DeepEqual(digests, stringDigests(snapshot.Digests)) {
		t.Fatalf("saved digests = %#v, want %#v", digests, snapshot.Digests)
	}
	if closure, _ := asUint64(saved[closureField]); closure != closureVersion {
		t.Fatalf("saved closure = %v, want %d", saved[closureField], closureVersion)
	}
	if !reflect.DeepEqual(saved["time_zone"], TimeZone(crate)) {
		t.Fatalf("saved time_zone = %#v, want %#v", saved["time_zone"], TimeZone(crate))
	}
	locale, _ := saved["locale"].(map[string]any)
	for _, key := range []string{"LC_ALL", "LC_CTYPE", "LC_MESSAGES", "LANG"} {
		if _, present := locale[key]; !present {
			t.Errorf("saved locale has no %s: %#v", key, locale)
		}
	}
	lines := len(rustLines(verifyCases))
	if n, _ := asUint64(saved["cases"]); int(n) != lines || saved["cases_hash"] != casesHashOf(verifyCases, lines) {
		t.Fatalf("saved cases = %v/%v, want %d/%s", saved["cases"], saved["cases_hash"], lines, casesHashOf(verifyCases, lines))
	}
	savedCoverage, _ := saved["coverage"].(map[string]any)
	if lines, _ := asUint64(savedCoverage["lines"]); lines != 10 {
		t.Fatalf("saved coverage lines = %#v, want 10", savedCoverage["lines"])
	}
	if reached, _ := asUint64(savedCoverage["reached"]); reached != 8 {
		t.Fatalf("saved coverage reached = %#v, want 8", savedCoverage["reached"])
	}
	loosened, _ := saved["loosened"].(map[string]any)
	if !sameFloatValue(asFloat(loosened["float_tolerance"]), &tolerance) ||
		loosened["ignore_key_order"] != true || loosened["messages"] != true || loosened["no_messages"] != false {
		t.Fatalf("saved loosened = %#v, want tolerance 0.2, key order, messages, not no-messages", loosened)
	}
	if v := Verify(crate, manifest, VerifyOptions{}); !v.OK() || v.Legacy {
		t.Fatalf("fresh saved recording = %#v", v)
	}

	counts := map[string]any{"generated": 5, "dropped": 0}
	if err := SaveRecordedFrom(crate, manifest, snapshot, coverage, counts); err != nil {
		t.Fatalf("SaveRecordedFrom: %v", err)
	}
	saved, _ = readRecordedFrom(crate)
	if n, _ := asUint64(saved["generated"]); n != 5 {
		t.Fatalf("saved generated = %v, want 5", saved["generated"])
	}
	if dropped, present := saved["dropped"]; !present {
		t.Fatal("SaveRecordedFrom dropped the zero dropped count")
	} else if n, _ := asUint64(dropped); n != 0 {
		t.Fatalf("saved dropped = %v, want 0", dropped)
	}
	v := Verify(crate, manifest, VerifyOptions{})
	if !v.OK() || v.Generated == nil || *v.Generated != 5 || v.Dropped == nil || *v.Dropped != 0 {
		t.Fatalf("verdict after SaveRecordedFrom = %#v", v)
	}
}

func TestSaveFingerprintWithoutAUnitWritesNothing(t *testing.T) {
	crate := t.TempDir()
	root := t.TempDir()
	manifest := VerifyManifest{
		InspectionManifest: InspectionManifest{Language: LangTS},
		Root:               root,
		Unit:               "missing",
	}
	if err := SaveFingerprint(crate, manifest, nil); err != nil {
		t.Fatalf("SaveFingerprint: %v", err)
	}
	if _, err := os.Stat(filepath.Join(crate, RecordedFromFile)); !os.IsNotExist(err) {
		t.Fatalf("recorded-from.json exists for a missing unit: %v", err)
	}
}

func TestSaveFingerprintIgnoresEnableBlocks(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "src", "a.ts"), "export const a = 1\n")
	writeTestFile(t, filepath.Join(root, "src", "from-block.ts"), "export const fake = 1\n")
	crate := filepath.Join(root, "rust", "demo")
	writeTestFile(t, filepath.Join(crate, CasesFile), verifyCases)
	manifest := VerifyManifest{
		InspectionManifest: InspectionManifest{Language: LangTS},
		Root:               root,
		Unit:               "src/a.ts",
	}
	if err := SaveFingerprint(crate, manifest, nil); err != nil {
		t.Fatalf("SaveFingerprint before enable: %v", err)
	}
	before, _ := readRecordedFrom(crate)

	writeTestFile(t, filepath.Join(root, "src", "a.ts"),
		"export const a = 1\n"+testEnableBlock("golang-anything", "demo", "import { fake } from './from-block'"))
	if err := SaveFingerprint(crate, manifest, nil); err != nil {
		t.Fatalf("SaveFingerprint after enable: %v", err)
	}
	after, _ := readRecordedFrom(crate)
	if before["fingerprint"] != after["fingerprint"] || !reflect.DeepEqual(before["files"], after["files"]) {
		t.Fatalf("enable block changed the saved fingerprint: before=%#v after=%#v", before, after)
	}
	if !reflect.DeepEqual(before[FileDigestsField], after[FileDigestsField]) {
		t.Fatalf("enable block changed the saved digests: before=%#v after=%#v", before[FileDigestsField], after[FileDigestsField])
	}
}

func asInt(value any) int {
	n, _ := asUint64(value)
	return int(n)
}

func TestSaveRecordedFromConcurrentWritersPublishWholeFiles(t *testing.T) {
	crate := t.TempDir()
	manifest := VerifyManifest{
		InspectionManifest: InspectionManifest{Language: LangTS},
		Unit:               "src/a.ts",
	}
	snapshot := Snapshot{Hash: "fingerprint", Files: 1}
	const writers = 8
	const rounds = 25
	var writeWG sync.WaitGroup
	errs := make(chan error, writers)
	for writer := 0; writer < writers; writer++ {
		writeWG.Add(1)
		go func(writer int) {
			defer writeWG.Done()
			for round := 0; round < rounds; round++ {
				counts := map[string]any{"generated": writer*rounds + round}
				if err := SaveRecordedFrom(crate, manifest, snapshot, nil, counts); err != nil {
					errs <- err
					return
				}
			}
		}(writer)
	}
	done := make(chan struct{})
	var readWG sync.WaitGroup
	readErr := make(chan error, 1)
	readWG.Add(1)
	go func() {
		defer readWG.Done()
		for {
			select {
			case <-done:
				return
			default:
			}
			raw, err := os.ReadFile(filepath.Join(crate, RecordedFromFile))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				readErr <- err
				return
			}
			var saved map[string]any
			if err := json.Unmarshal(raw, &saved); err != nil {
				readErr <- fmt.Errorf("reader saw a partial recorded-from.json: %w", err)
				return
			}
		}
	}()
	writeWG.Wait()
	close(done)
	readWG.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("SaveRecordedFrom: %v", err)
	}
	select {
	case err := <-readErr:
		t.Fatal(err)
	default:
	}
	raw, err := os.ReadFile(filepath.Join(crate, RecordedFromFile))
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(raw) {
		t.Fatalf("final recorded-from.json is not whole JSON: %q", raw)
	}
	entries, err := os.ReadDir(crate)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tmp") {
			t.Fatalf("temporary file left behind: %s", entry.Name())
		}
	}
}
