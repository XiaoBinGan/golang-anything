package recording

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const rehashPrior = "{\"fn\":\"f\",\"args\":[1],\"ok\":1}\n{\"fn\":\"f\",\"args\":[2],\"ok\":1}\n"
const rehashAfter = "{\"fn\":\"f\",\"args\":[1],\"ok\":1}\n"

func writeRehashFile(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func rehashRecordedFrom(t *testing.T, dir string, fields map[string]any) {
	t.Helper()
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	writeRehashFile(t, dir, RecordedFromFile, string(raw))
}

func readRehashSaved(t *testing.T, dir string) map[string]any {
	t.Helper()
	saved, ok := readRecordedFrom(dir)
	if !ok {
		t.Fatal("recorded-from.json is missing or unreadable")
	}
	return saved
}

func rehashCount(t *testing.T, value any) int {
	t.Helper()
	n, ok := minimizedInt(value)
	if !ok {
		t.Fatalf("count %#v is not a nonnegative integer", value)
	}
	return n
}

func TestRehashCasesKeepsARewrittenRecordingTrusted(t *testing.T) {
	dir := t.TempDir()
	writeRehashFile(t, dir, CasesFile, rehashAfter)
	rehashRecordedFrom(t, dir, map[string]any{
		"cases":      2,
		"cases_hash": casesHashOf(rehashPrior, 2),
		"sources":    true,
		"unit":       "f.ts",
	})
	if got := CasesTampered(dir); got == "" {
		t.Fatal("edited recording was not detected before rehash")
	}
	note := map[string]any{"from": 2, "dropped": 1}
	if err := RehashCases(dir, rehashPrior, note); err != nil {
		t.Fatalf("RehashCases: %v", err)
	}
	if got := CasesTampered(dir); got != "" {
		t.Fatalf("rewritten recording is still reported as tampered: %s", got)
	}
	saved := readRehashSaved(t, dir)
	if got := rehashCount(t, saved["cases"]); got != 1 {
		t.Errorf("saved cases = %d, want 1", got)
	}
	if saved["sources"] != true || saved["unit"] != "f.ts" {
		t.Errorf("unrelated recorded-from fields changed: %#v", saved)
	}
	if saved["cases_hash"] != casesHashOf(rehashAfter, 1) {
		t.Errorf("cases_hash = %#v, want the hash of the rewritten recording", saved["cases_hash"])
	}
	minimized, ok := saved["minimized"].(map[string]any)
	if !ok {
		t.Fatalf("minimized note was not saved: %#v", saved["minimized"])
	}
	if minimized["from_hash"] != casesHashOf(rehashPrior, 2) ||
		minimized["to_hash"] != casesHashOf(rehashAfter, 1) {
		t.Errorf("minimized hashes = %s -> %s", minimized["from_hash"], minimized["to_hash"])
	}
	if note["from_hash"] != minimized["from_hash"] || note["to_hash"] != minimized["to_hash"] {
		t.Errorf("caller's note was not given the verified hashes: %#v", note)
	}
	credit, ok := parseMinimized(saved, casesHashOf(rehashAfter, 1))
	want := Minimization{From: 2, Dropped: 1, RecordedCases: 1}
	if !ok || credit != want {
		t.Errorf("parseMinimized = %#v, %v; want %#v, true", credit, ok, want)
	}
}

func TestRehashCasesCountsAppendedPriorLines(t *testing.T) {
	prior := rehashPrior + "{\"fn\":\"f\",\"args\":[3],\"ok\":1}\n"
	dir := t.TempDir()
	writeRehashFile(t, dir, CasesFile, rehashAfter)
	rehashRecordedFrom(t, dir, map[string]any{
		"cases":      2,
		"cases_hash": casesHashOf(rehashPrior, 2),
	})
	if err := RehashCases(dir, prior, map[string]any{"from": 3, "dropped": 2}); err != nil {
		t.Fatalf("RehashCases: %v", err)
	}
	saved := readRehashSaved(t, dir)
	if got := rehashCount(t, saved["cases"]); got != 1 {
		t.Errorf("saved cases = %d, want 1", got)
	}
	minimized := saved["minimized"].(map[string]any)
	if minimized["from_hash"] != casesHashOf(prior, 3) {
		t.Errorf("from_hash = %v, want the hash of the whole prior recording", minimized["from_hash"])
	}
}

func TestRehashCasesKeepsTheOldHashWhenMinimizationDoesNotVerify(t *testing.T) {
	oldHash := casesHashOf(rehashPrior, 2)
	tests := []struct {
		name  string
		prior string
		note  map[string]any
	}{
		{"prior differs from the saved recording", "{\"fn\":\"f\",\"args\":[9],\"ok\":1}\n{\"fn\":\"f\",\"args\":[2],\"ok\":1}\n", map[string]any{"from": 2, "dropped": 1}},
		{"prior is shorter than the saved recording", rehashAfter, map[string]any{"from": 1, "dropped": 1}},
		{"from is the kept count, not the prior count", rehashPrior, map[string]any{"from": 1, "dropped": 1}},
		{"nothing was dropped", rehashPrior, map[string]any{"from": 2, "dropped": 0}},
		{"dropped exceeds the prior count", rehashPrior, map[string]any{"from": 2, "dropped": 3}},
		{"dropped does not match the number of kept cases", rehashPrior, map[string]any{"from": 2, "dropped": 1}},
		{"counts are strings", rehashPrior, map[string]any{"from": "2", "dropped": "1"}},
		{"count is negative", rehashPrior, map[string]any{"from": -2, "dropped": 1}},
		{"count overflows an int", rehashPrior, map[string]any{"from": json.Number("18446744073709551615"), "dropped": 1}},
		{"note is missing", rehashPrior, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeRehashFile(t, dir, CasesFile, rehashAfter)
			rehashRecordedFrom(t, dir, map[string]any{"cases": 2, "cases_hash": oldHash})
			if tt.name == "dropped does not match the number of kept cases" {
				writeRehashFile(t, dir, CasesFile, rehashPrior) // two cases kept, not one
			}
			if err := RehashCases(dir, tt.prior, tt.note); err != nil {
				t.Fatalf("RehashCases: %v", err)
			}
			saved := readRehashSaved(t, dir)
			if saved["cases_hash"] != oldHash {
				t.Errorf("cases_hash changed to %#v without a verified minimization", saved["cases_hash"])
			}
			if got := rehashCount(t, saved["cases"]); got != 2 {
				t.Errorf("saved cases = %d, want the untouched 2", got)
			}
			minimized, ok := saved["minimized"].(map[string]any)
			if !ok {
				t.Fatalf("minimized note was not saved: %#v", saved["minimized"])
			}
			if _, has := minimized["from_hash"]; has {
				t.Errorf("unverified note carries from_hash: %#v", minimized)
			}
			if _, has := minimized["to_hash"]; has {
				t.Errorf("unverified note carries to_hash: %#v", minimized)
			}
		})
	}
}

func TestRehashCasesLeavesLegacyRecordingsWithoutHashes(t *testing.T) {
	dir := t.TempDir()
	writeRehashFile(t, dir, CasesFile, rehashAfter)
	rehashRecordedFrom(t, dir, map[string]any{"cases": 2, "sources": true})
	if err := RehashCases(dir, rehashPrior, map[string]any{"from": 2, "dropped": 1}); err != nil {
		t.Fatalf("RehashCases: %v", err)
	}
	saved := readRehashSaved(t, dir)
	if _, has := saved["cases_hash"]; has {
		t.Errorf("legacy recording gained a cases_hash: %#v", saved)
	}
	if got := rehashCount(t, saved["cases"]); got != 2 {
		t.Errorf("legacy saved cases = %d, want the untouched 2", got)
	}
	minimized, ok := saved["minimized"].(map[string]any)
	if !ok || rehashCount(t, minimized["from"]) != 2 || rehashCount(t, minimized["dropped"]) != 1 {
		t.Errorf("minimized note = %#v", saved["minimized"])
	}
	if saved["sources"] != true {
		t.Errorf("sources was lost: %#v", saved)
	}
}

func TestRehashCasesWithoutRecordedFromIsANoOp(t *testing.T) {
	dir := t.TempDir()
	writeRehashFile(t, dir, CasesFile, rehashAfter)
	if err := RehashCases(dir, rehashPrior, map[string]any{"from": 2, "dropped": 1}); err != nil {
		t.Fatalf("RehashCases: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, RecordedFromFile)); !os.IsNotExist(err) {
		t.Fatalf("a missing recorded-from.json was created or stat failed: %v", err)
	}
}

func TestRehashCasesReportsUnreadableRecordedFrom(t *testing.T) {
	dir := t.TempDir()
	writeRehashFile(t, dir, CasesFile, rehashAfter)
	writeRehashFile(t, dir, RecordedFromFile, "{not json")
	err := RehashCases(dir, rehashPrior, map[string]any{"from": 2, "dropped": 1})
	if err == nil {
		t.Fatal("broken recorded-from.json was accepted")
	}
	if !strings.Contains(err.Error(), "reading "+filepath.Join(dir, RecordedFromFile)) {
		t.Errorf("error does not name the file: %v", err)
	}
	raw, readErr := os.ReadFile(filepath.Join(dir, RecordedFromFile))
	if readErr != nil || string(raw) != "{not json" {
		t.Errorf("broken recorded-from.json was rewritten: %q, %v", raw, readErr)
	}
}

func TestRehashCasesReportsInvalidCasesEncoding(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, CasesFile), []byte{0xff, '\n'}, 0o644); err != nil {
		t.Fatal(err)
	}
	rehashRecordedFrom(t, dir, map[string]any{"cases": 1, "cases_hash": "abc"})
	if err := RehashCases(dir, "x\n", map[string]any{"from": 1, "dropped": 1}); err == nil {
		t.Fatal("non-UTF-8 cases.jsonl was accepted")
	}
}
