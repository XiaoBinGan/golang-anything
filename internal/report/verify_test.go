package report

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/recording"
)

func reportVerifyFixture(t *testing.T) (string, manifest) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "a.ts"),
		[]byte("export function f(x: number) { return x + 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	crate := filepath.Join(root, "crate")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	cases := "{\"fn\":\"f\",\"args\":[1],\"ok\":2}\n{\"fn\":\"f\",\"args\":[2],\"ok\":3}\n"
	if err := os.WriteFile(filepath.Join(crate, recording.CasesFile), []byte(cases), 0o644); err != nil {
		t.Fatal(err)
	}
	m := manifest{
		Unit: "src/a.ts", Crate: "example.com/demo", Language: "typescript", Root: root,
		Files: []string{"src/a.ts"},
	}
	m.Exports = append(m.Exports, struct {
		Name       string `json:"name"`
		ThrowLines []int  `json:"throw_lines"`
		Blocked    string `json:"blocked"`
	}{Name: "f"})
	verify := recording.VerifyManifest{
		InspectionManifest: recording.InspectionManifest{Language: recording.LangTS, Exports: []string{"f"}},
		Root:               root, Unit: "src/a.ts", Files: []string{"src/a.ts"},
	}
	if err := recording.SaveFingerprint(crate, verify, nil); err != nil {
		t.Fatalf("SaveFingerprint: %v", err)
	}
	return crate, m
}

func TestReportVerificationRefusesAChangedOriginal(t *testing.T) {
	crate, m := reportVerifyFixture(t)
	if notes, err := verifyRecording(crate, m); err != nil || len(notes) != 0 {
		t.Fatalf("fresh recording = notes %v, err %v", notes, err)
	}
	original := filepath.Join(m.Root, "src", "a.ts")
	if err := os.WriteFile(original, []byte("export function f(x: number) { return x + 2 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := verifyRecording(crate, m)
	if err == nil || !strings.Contains(err.Error(), "no report for a recording that cannot be trusted") ||
		!strings.Contains(err.Error(), "changed") {
		t.Fatalf("stale original error = %v", err)
	}
}

func TestReportVerificationCarriesNotesWithoutFailing(t *testing.T) {
	crate, m := reportVerifyFixture(t)
	path := filepath.Join(crate, recording.RecordedFromFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	saved["time_zone"] = nil
	raw, err = json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	notes, err := verifyRecording(crate, m)
	if err != nil {
		t.Fatalf("note-only verification error = %v", err)
	}
	if len(notes) == 0 || !strings.Contains(strings.Join(notes, "\n"), "time zone") {
		t.Fatalf("verification notes = %v", notes)
	}
}

func TestReportVerificationPreservesLegacyRecordings(t *testing.T) {
	crate, m := reportVerifyFixture(t)
	if err := os.Remove(filepath.Join(crate, recording.RecordedFromFile)); err != nil {
		t.Fatal(err)
	}
	notes, err := verifyRecording(crate, m)
	if err != nil || len(notes) != 0 {
		t.Fatalf("recording without modern metadata = notes %v, err %v", notes, err)
	}
}

func TestRunRefusesAStaleRecordingBeforeBuildingACard(t *testing.T) {
	crate, m := reportVerifyFixture(t)
	doc := map[string]any{
		"unit": m.Unit, "crate": m.Crate, "root": m.Root, "language": "typescript",
		"files":   []string{"src/a.ts"},
		"exports": []any{map[string]any{"name": "f", "params": []string{"number"}, "line": 1}},
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.Root, "src", "a.ts"),
		[]byte("export function f(x: number) { return x + 2 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = Run(Options{CrateDir: crate, SkipBench: true})
	if err == nil || !strings.Contains(err.Error(), "no report for a recording that cannot be trusted") {
		t.Fatalf("Run error = %v", err)
	}
}
