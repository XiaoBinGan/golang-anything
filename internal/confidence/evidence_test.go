package confidence

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/diff"
	"github.com/XiaoBinGan/golang-anything/internal/evidence"
	"github.com/XiaoBinGan/golang-anything/internal/mutate"
	"github.com/XiaoBinGan/golang-anything/internal/state"
)

func evidenceCrate(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "golang-anything.json"), `{"unit":"src/a.ts","exports":[{"name":"f","params":[{"name":"x","type":"number"}]}]}`)
	writeFile(t, filepath.Join(dir, "cases.jsonl"), "{\"fn\":\"f\",\"args\":[1],\"ok\":2}\n")
	writeFile(t, filepath.Join(dir, "recorded-from.json"), "{}\n")
	writeFile(t, filepath.Join(dir, "port.go"), "package port\nfunc F(x int) int { return x * 2 }\n")
	return dir
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func saveGateReceipt(t *testing.T, dir string, heldOut *HeldOutEvidence, failed []string, passes []string) {
	t.Helper()
	port := evidence.PortVersion(dir)
	input, err := evidence.InputID(dir)
	if err != nil {
		t.Fatal(err)
	}
	if passes == nil {
		passes = []string{"behavior", "api", "held-out"}
	}
	checks := make([]map[string]any, 0, len(passes))
	for _, name := range passes {
		checks = append(checks, map[string]any{"name": name, "passed": true})
	}
	// failed names override their check's passed value.
	failedSet := map[string]bool{}
	for _, name := range failed {
		failedSet[name] = true
		if !containsCheck(checks, name) {
			checks = append(checks, map[string]any{"name": name, "passed": false})
		}
	}
	for _, check := range checks {
		if failedSet[check["name"].(string)] {
			check["passed"] = false
		}
	}
	passed := len(failed) == 0
	if failed == nil {
		failed = []string{}
	}
	body := map[string]any{
		"schema": state.Schema("gate"), "at": state.Now(), "port": port,
		"gate_input_id": input, "passed": passed, "failed": failed,
		"behavior": map[string]any{"matched": 1, "total": 1},
		"progress": map[string]any{"passing": 1, "known_failing": 0, "failing": 0, "total": 1},
		"checks":   checks,
	}
	if heldOut != nil {
		body["held_out"] = heldOut
	}
	raw, err := json.MarshalIndent(body, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(state.LastGate)), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, state.LastGate), string(raw))
}

func containsCheck(checks []map[string]any, name string) bool {
	for _, check := range checks {
		if check["name"] == name {
			return true
		}
	}
	return false
}

func TestCheckReadsCurrentReplayGateAndMutationChains(t *testing.T) {
	dir := evidenceCrate(t)
	if !evidence.SaveReplay(dir, diff.Outcome{Cases: 1, Matched: 1}) {
		t.Fatal("SaveReplay failed")
	}
	saveGateReceipt(t, dir, &HeldOutEvidence{Requested: 5, Seed: 7, Fresh: 3}, nil, nil)
	if !evidence.SaveMutation(dir, []mutate.Result{{Variant: "variant-1", Cases: 1, Matched: 0, Mismatches: 1, Killed: true}}) {
		t.Fatal("SaveMutation failed")
	}
	r, err := Check(dir)
	if err != nil {
		t.Fatal(err)
	}
	if r.Recording != "legacy" || r.Assessment != "checked" {
		t.Fatalf("recording=%q assessment=%q notes=%v", r.Recording, r.Assessment, r.Notes)
	}
	if r.Replay.Status != Current || r.Replay.Data == nil || r.Replay.Data.Matched != 1 {
		t.Fatalf("replay=%+v", r.Replay)
	}
	if r.Gate.Status != Current || r.Gate.Data == nil || !r.Gate.Data.Passed || r.Gate.Data.HeldOut == nil || r.Gate.Data.HeldOut.Compared() != 3 {
		t.Fatalf("gate=%+v", r.Gate)
	}
	if r.Mutation.Status != Current || r.Mutation.Data == nil || r.Mutation.Data.Detected != 1 || r.Mutation.Data.Surviving != 0 {
		t.Fatalf("mutation=%+v", r.Mutation)
	}
}

func TestCheckRejectsEvidenceFromAnotherPortOrInputSet(t *testing.T) {
	dir := evidenceCrate(t)
	evidence.SaveReplay(dir, diff.Outcome{Cases: 1, Matched: 1})
	saveGateReceipt(t, dir, &HeldOutEvidence{Requested: 5, Seed: 7, Fresh: 3}, nil, nil)
	evidence.SaveMutation(dir, []mutate.Result{{Variant: "variant-1", Cases: 1, Mismatches: 1, Killed: true}})
	writeFile(t, filepath.Join(dir, "port.go"), "package port\nfunc F(x int) int { return x * 3 }\n")
	r, err := Check(dir)
	if err != nil {
		t.Fatal(err)
	}
	for name, status := range map[string]Status{"replay": r.Replay.Status, "gate": r.Gate.Status, "mutation": r.Mutation.Status} {
		if status != Stale {
			t.Errorf("%s status = %s, want stale", name, status)
		}
	}
	if r.Assessment != "incomplete" {
		t.Fatalf("assessment = %q, want incomplete after stale replay", r.Assessment)
	}

	dir = evidenceCrate(t)
	evidence.SaveReplay(dir, diff.Outcome{Cases: 1, Matched: 1})
	saveGateReceipt(t, dir, &HeldOutEvidence{Requested: 5, Seed: 7, Fresh: 3}, nil, nil)
	evidence.SaveMutation(dir, []mutate.Result{{Variant: "variant-1", Cases: 1, Mismatches: 1, Killed: true}})
	// Append a second case while keeping the file valid. Every receipt belongs to the old input set.
	f, err := os.OpenFile(filepath.Join(dir, "cases.jsonl"), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("{\"fn\":\"f\",\"args\":[2],\"ok\":4}\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	r, err = Check(dir)
	if err != nil {
		t.Fatal(err)
	}
	for name, status := range map[string]Status{"replay": r.Replay.Status, "gate": r.Gate.Status, "mutation": r.Mutation.Status} {
		if status != Stale {
			t.Errorf("%s status after appended case = %s, want stale", name, status)
		}
	}
}

func TestCheckClassifiesHeldOutFailureAndMutationSurvivors(t *testing.T) {
	dir := evidenceCrate(t)
	evidence.SaveReplay(dir, diff.Outcome{Cases: 1, Matched: 1})
	saveGateReceipt(t, dir, &HeldOutEvidence{Requested: 5, Seed: 7, Fresh: 8, Explored: 2, Perturbed: 1, Failed: 1}, []string{"held-out"}, nil)
	evidence.SaveMutation(dir, []mutate.Result{
		{Variant: "variant-1", Cases: 1, Mismatches: 1, Killed: true},
		{Variant: "variant-2", Cases: 1, Matched: 1, Killed: false},
		{Variant: "variant-3", Cases: 1, Error: "build failed"},
	})
	r, err := Check(dir)
	if err != nil {
		t.Fatal(err)
	}
	if r.Gate.Status != Current || r.Gate.Data == nil || r.Gate.Data.Passed || r.Gate.Data.HeldOut == nil || r.Gate.Data.HeldOut.Failed != 1 {
		t.Fatalf("gate=%+v", r.Gate)
	}
	if r.Assessment != "blocked" {
		t.Fatalf("assessment=%q, want blocked", r.Assessment)
	}
	if r.Mutation.Data == nil || r.Mutation.Data.Detected != 1 || r.Mutation.Data.Surviving != 1 || r.Mutation.Data.Invalid != 1 || r.Mutation.Data.Inconclusive != 0 {
		t.Fatalf("mutation=%+v", r.Mutation.Data)
	}
}

func TestCheckReportsAbsentAndMalformedEvidence(t *testing.T) {
	dir := evidenceCrate(t)
	r, err := Check(dir)
	if err != nil {
		t.Fatal(err)
	}
	if r.Replay.Status != Absent || r.Gate.Status != Absent || r.Mutation.Status != Absent || r.Assessment != "incomplete" {
		t.Fatalf("report=%+v", r)
	}
	if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(state.LastGate)), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, state.LastGate), `{"schema":"wrong","passed":true}`)
	r, err = Check(dir)
	if err != nil {
		t.Fatal(err)
	}
	if r.Gate.Status != Invalid {
		t.Fatalf("gate=%+v, want invalid", r.Gate)
	}
}

func TestCheckRejectsInconsistentHeldOutEvidence(t *testing.T) {
	dir := evidenceCrate(t)
	evidence.SaveReplay(dir, diff.Outcome{Cases: 1, Matched: 1})
	// A failed held-out count without the held-out check failing is not a coherent gate result.
	saveGateReceipt(t, dir, &HeldOutEvidence{Requested: 5, Seed: 7, Fresh: 3, Failed: 1}, nil, nil)
	r, err := Check(dir)
	if err != nil {
		t.Fatal(err)
	}
	if r.Gate.Status != Invalid || !strings.Contains(r.Gate.Reason, "held-out") {
		t.Fatalf("gate=%+v, want invalid held-out evidence", r.Gate)
	}
}
