package recording

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStaleReportsAChangedOriginalAndAcceptsAFreshRecording(t *testing.T) {
	root, crate, manifest, _ := newVerifyFixture(t, verifyCases)
	if problem := Stale(crate, manifest); problem != "" {
		t.Fatalf("fresh recording reported stale: %q", problem)
	}
	writeTestFile(t, filepath.Join(root, "src", "a.ts"), "export function f(x: number) { return x - 1 }\n")
	problem := Stale(crate, manifest)
	want := "src changed since it was recorded (changed: src/a.ts)"
	if !strings.Contains(problem, want) {
		t.Fatalf("stale verdict = %q, want it to contain %q", problem, want)
	}
	if v := Verify(crate, manifest, VerifyOptions{}); v.OK() || !strings.Contains(v.Refusal(), want) {
		t.Fatalf("Verify and Stale disagree: %#v", v)
	}
}

func TestStaleSeesAChangedFileEvenWhenTheFingerprintMatches(t *testing.T) {
	root, crate, manifest, saved := newVerifyFixture(t, verifyCases)
	writeTestFile(t, filepath.Join(root, "src", "a.ts"), "export function f(x: number) { return x * 2 }\n")
	now, err := SnapshotFiles(root, manifest.Files)
	if err != nil {
		t.Fatalf("SnapshotFiles: %v", err)
	}
	saved["fingerprint"] = now.Hash
	writeSaved(t, crate, saved)
	problem := Stale(crate, manifest)
	if !strings.Contains(problem, "changed since it was recorded (changed: src/a.ts)") {
		t.Fatalf("digest-only change was accepted: %q", problem)
	}
}

func TestStaleIsEmptyWhenItCannotBeDetermined(t *testing.T) {
	_, crate, manifest, saved := newVerifyFixture(t, verifyCases)
	if err := os.Remove(filepath.Join(crate, RecordedFromFile)); err != nil {
		t.Fatalf("remove recorded-from: %v", err)
	}
	if problem := Stale(crate, manifest); problem != "" {
		t.Fatalf("missing recorded-from reported stale: %q", problem)
	}
	saved = map[string]any{"generated": 1}
	writeSaved(t, crate, saved)
	if problem := Stale(crate, manifest); problem != "" {
		t.Fatalf("saved without fingerprint reported stale: %q", problem)
	}

	_, crate, manifest, _ = newVerifyFixture(t, verifyCases)
	manifest.Unit = "missing"
	if problem := Stale(crate, manifest); problem != "" {
		t.Fatalf("missing unit reported stale: %q", problem)
	}
}

func TestCasesTamperedNamesEditedTruncatedAndMissingRecordedLines(t *testing.T) {
	_, crate, _, saved := newVerifyFixture(t, verifyCases)
	if problem := CasesTampered(crate); problem != "" {
		t.Fatalf("fresh cases reported tampered: %q", problem)
	}

	writeTestFile(t, filepath.Join(crate, CasesFile),
		verifyCases+"{\"fn\":\"f\",\"args\":[3],\"ok\":4}\n")
	if problem := CasesTampered(crate); problem != "" {
		t.Fatalf("appended case reported tampered: %q", problem)
	}

	writeTestFile(t, filepath.Join(crate, CasesFile),
		strings.Replace(verifyCases, "\"ok\":2", "\"ok\":99", 1))
	problem := CasesTampered(crate)
	if !strings.Contains(problem, "cases.jsonl changed since `record` wrote it: its 2 recorded lines") {
		t.Fatalf("edited case verdict = %q", problem)
	}

	writeTestFile(t, filepath.Join(crate, CasesFile), "{\"fn\":\"f\",\"args\":[1],\"ok\":2}\n")
	if problem := CasesTampered(crate); !strings.Contains(problem, "its 2 recorded lines") {
		t.Fatalf("truncated recording verdict = %q", problem)
	}

	if err := os.Remove(filepath.Join(crate, CasesFile)); err != nil {
		t.Fatalf("remove cases: %v", err)
	}
	if problem := CasesTampered(crate); !strings.Contains(problem, "its 2 recorded lines") {
		t.Fatalf("missing cases verdict = %q", problem)
	}

	_, crate, _, saved = newVerifyFixture(t, verifyCases)
	delete(saved, "cases_hash")
	writeSaved(t, crate, saved)
	if problem := CasesTampered(crate); problem != "" {
		t.Fatalf("pre-hash recording reported tampered: %q", problem)
	}
}
