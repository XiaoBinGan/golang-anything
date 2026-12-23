package recording

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeLegacySaved(t *testing.T, crate string, manifest VerifyManifest) Snapshot {
	t.Helper()
	snapshot, ok := legacyFingerprint(manifest)
	if !ok {
		t.Fatal("legacyFingerprint could not read the unit")
	}
	raw, err := os.ReadFile(filepath.Join(crate, CasesFile))
	if err != nil {
		t.Fatalf("read cases: %v", err)
	}
	cases := string(raw)
	writeSaved(t, crate, map[string]any{
		"fingerprint":    snapshot.Hash,
		"files":          snapshot.Files,
		FileDigestsField: stringDigests(snapshot.Digests),
		"time_zone":      TimeZone(crate),
		"cases":          len(rustLines(cases)),
		"cases_hash":     casesHashOf(cases, len(rustLines(cases))),
		"generated":      5,
		"dropped":        0,
	})
	return snapshot
}

func TestLegacyFingerprintKeepsDottedPathsAndAcceptsAnUnchangedRecording(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "src", "a.ts"),
		"import { u } from '../sub/../util'\nexport function f(x: number) { return u(x) }\n")
	writeTestFile(t, filepath.Join(root, "util.ts"), "export function u(x: number) { return x }\n")
	crate := filepath.Join(root, "rust", "demo")
	writeTestFile(t, filepath.Join(crate, CasesFile), verifyCases)
	manifest := VerifyManifest{
		InspectionManifest: InspectionManifest{Language: LangTS, Exports: []string{"f"}},
		Root:               root,
		Unit:               "src",
	}
	legacy := writeLegacySaved(t, crate, manifest)
	if legacy.Files != 2 || legacy.Digests["util.ts"] == "" {
		t.Fatalf("legacy closure did not keep its dotted path and digest: %#v", legacy)
	}
	if got := legacyClosure(root, []string{"src/a.ts"}); len(got) != 2 || got[0] != "src/../sub/../util.ts" || got[1] != "src/a.ts" {
		t.Fatalf("legacyClosure = %#v, want the uncleaned dotted path in PathBuf order", got)
	}

	v := Verify(crate, manifest, VerifyOptions{})
	if !v.OK() {
		t.Fatalf("unchanged legacy recording failed: %v", v.Problems)
	}

	writeTestFile(t, filepath.Join(root, "util.ts"), "export function u(x: number) { return x * 2 }\n")
	v = Verify(crate, manifest, VerifyOptions{})
	if v.OK() || !strings.Contains(v.Refusal(), "changed since it was recorded (changed: util.ts (imported))") {
		t.Fatalf("changed legacy recording = %#v, want the normal stale reason", v)
	}
}

func TestLegacyVerdictNamesImportsTheOldFingerprintMissed(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "tsconfig.json"),
		`{"compilerOptions":{"baseUrl":".","paths":{"@/*":["lib/*"]}}}`)
	writeTestFile(t, filepath.Join(root, "src", "a.ts"),
		"import { u } from '@/util'\nexport function f(x: number) { return u(x) }\n")
	writeTestFile(t, filepath.Join(root, "lib", "util.ts"), "export function u(x: number) { return x }\n")
	crate := filepath.Join(root, "rust", "demo")
	cases := `{"fn":"f","args":[1],"ok":2}` + "\n"
	writeTestFile(t, filepath.Join(crate, CasesFile), cases)
	manifest := VerifyManifest{
		InspectionManifest: InspectionManifest{Language: LangTS, Exports: []string{"f"}},
		Root:               root,
		Unit:               "src/a.ts",
	}
	legacy := writeLegacySaved(t, crate, manifest)
	if legacy.Files != 1 {
		t.Fatalf("legacy closure unexpectedly covered another file: %#v", legacy)
	}
	v := Verify(crate, manifest, VerifyOptions{})
	if v.OK() {
		t.Fatalf("a fingerprint that misses lib/util.ts was accepted: %#v", v)
	}
	refusal := v.Refusal()
	for _, want := range []string{
		"src/a.ts imports 1 file through tsconfig `paths` or workspace packages",
		"the recording's fingerprint does not cover (lib/util.ts)",
		"it was recorded by an older rust-anything",
		"`rust-anything record " + crate + "`",
	} {
		if !strings.Contains(refusal, want) {
			t.Errorf("uncovered verdict lacks %q:\n%s", want, refusal)
		}
	}
	if strings.Contains(refusal, "changed since it was recorded") {
		t.Errorf("uncovered verdict used the generic stale reason: %s", refusal)
	}

	saved, ok := readRecordedFrom(crate)
	if !ok {
		t.Fatal("could not read recorded-from.json")
	}
	if problem, handled := legacyVerdict(saved, manifest, crate); !handled || problem == "" {
		t.Fatalf("legacyVerdict = %q, %v; want the uncovered problem", problem, handled)
	}
	saved[closureField] = closureVersion
	if problem, handled := legacyVerdict(saved, manifest, crate); handled || problem != "" {
		t.Fatalf("legacyVerdict used the legacy rule for closure %d: %q, %v", closureVersion, problem, handled)
	}
}

func TestLegacyClosureSkipsTypeOnlyAndBareImports(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "src", "a.ts"),
		"import type { T } from './types'\nimport { b } from './b'\nimport { external } from 'dep'\n")
	writeTestFile(t, filepath.Join(root, "src", "types.ts"), "export type T = number\n")
	writeTestFile(t, filepath.Join(root, "src", "b.ts"), "export const b = 1\n")
	writeTestFile(t, filepath.Join(root, "src", "dep.ts"), "export const external = 1\n")
	got := legacyClosure(root, []string{"src/a.ts"})
	want := []string{"src/a.ts", "src/./b.ts"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("legacyClosure = %#v, want %#v", got, want)
	}
}
