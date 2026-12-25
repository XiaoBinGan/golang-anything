package main

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/recording"
	"github.com/XiaoBinGan/golang-anything/internal/restore"
)

// recordingCasesHash mirrors the FNV-1a hash recording stores for the first n recorded lines.
func recordingCasesHash(text string, n int) string {
	h := fnv.New64a()
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for i, line := range lines {
		if i >= n {
			break
		}
		_, _ = h.Write([]byte(strings.TrimSuffix(line, "\r") + "\n"))
	}
	return fmt.Sprintf("%016x", h.Sum64())
}

func TestCasesMinimizeWriteRehashesRecordedFrom(t *testing.T) {
	dir := t.TempDir()
	prior := "{\"fn\":\"f\",\"args\":[1],\"ok\":1}\n" +
		"{\"fn\":\"f\",\"args\":[1],\"ok\":1}\n" +
		"{\"fn\":\"f\",\"args\":[\"x\"],\"ok\":\"y\"}\n"
	if err := os.WriteFile(filepath.Join(dir, recording.CasesFile), []byte(prior), 0o644); err != nil {
		t.Fatal(err)
	}
	meta, err := json.Marshal(map[string]any{
		"cases":      3,
		"cases_hash": recordingCasesHash(prior, 3),
		"sources":    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, recording.RecordedFromFile), meta, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := recording.CasesTampered(dir); got != "" {
		t.Fatalf("fresh recording was reported tampered: %s", got)
	}

	out, errOut := runWith(t, "cases", "--minimize", "--write", dir)
	if !strings.Contains(out, "1 of 3 cases add nothing new") || !strings.Contains(out, "Wrote cases.jsonl: 2 cases left") {
		t.Errorf("stdout = %q", out)
	}
	if strings.TrimSpace(errOut) != "" {
		t.Errorf("stderr = %q", errOut)
	}
	if got := recording.CasesTampered(dir); got != "" {
		t.Fatalf("minimized recording is reported tampered: %s", got)
	}

	raw, err := os.ReadFile(filepath.Join(dir, recording.RecordedFromFile))
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatalf("recording manifest is not JSON: %v", err)
	}
	after, err := os.ReadFile(filepath.Join(dir, recording.CasesFile))
	if err != nil {
		t.Fatal(err)
	}
	if saved["cases"] != float64(2) {
		t.Errorf("saved cases = %#v, want 2", saved["cases"])
	}
	if saved["cases_hash"] != recordingCasesHash(string(after), 2) {
		t.Errorf("cases_hash = %#v, want the hash of the rewritten recording", saved["cases_hash"])
	}
	if saved["sources"] != true {
		t.Errorf("sources was lost: %#v", saved["sources"])
	}
	minimized, ok := saved["minimized"].(map[string]any)
	if !ok {
		t.Fatalf("minimized note was not written: %#v", saved["minimized"])
	}
	if minimized["from"] != float64(3) || minimized["dropped"] != float64(1) {
		t.Errorf("minimized counts = %#v", minimized)
	}
	if minimized["from_hash"] != recordingCasesHash(prior, 3) {
		t.Errorf("from_hash = %#v, want the prior recording hash", minimized["from_hash"])
	}
	if minimized["to_hash"] != saved["cases_hash"] {
		t.Errorf("to_hash = %#v, want %#v", minimized["to_hash"], saved["cases_hash"])
	}
}

func TestCasesMinimizeCLIRecoversAnInterruptedFuzzRound(t *testing.T) {
	dir := t.TempDir()
	prior := "{\"fn\":\"f\",\"args\":[1],\"ok\":1}\n" +
		"{\"fn\":\"f\",\"args\":[1],\"ok\":1}\n" +
		"{\"fn\":\"f\",\"args\":[\"x\"],\"ok\":\"y\"}\n"
	if err := os.WriteFile(filepath.Join(dir, recording.CasesFile), []byte(prior), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"language":"python"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	meta, _ := json.Marshal(map[string]any{
		"cases":      3,
		"cases_hash": recordingCasesHash(prior, 3),
		"sources":    true,
	})
	if err := os.WriteFile(filepath.Join(dir, recording.RecordedFromFile), meta, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := restore.SavePoint(dir); err != nil {
		t.Fatalf("SavePoint: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, recording.CasesFile), []byte("not a case line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, errOut := runWith(t, "cases", "--minimize", "--write", dir)
	if !strings.Contains(out, "1 of 3 cases add nothing new") || !strings.Contains(out, "Wrote cases.jsonl: 2 cases left") {
		t.Errorf("stdout = %q", out)
	}
	if !strings.Contains(errOut, "restored cases.jsonl") {
		t.Errorf("stderr = %q, want the interrupted-copy notice", errOut)
	}
	after, err := os.ReadFile(filepath.Join(dir, recording.CasesFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(after), "not a case line") || len(strings.Split(strings.TrimSpace(string(after)), "\n")) != 2 {
		t.Fatalf("cases.jsonl after recovery and minimize = %q", after)
	}
	if got := recording.CasesTampered(dir); got != "" {
		t.Fatalf("minimized recording is reported tampered: %s", got)
	}
}
