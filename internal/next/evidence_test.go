package next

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

func nextEvidenceCrate(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("golang-anything.json", `{"unit":"src/a.ts","exports":[{"name":"f","params":[{"name":"x","type":"number"}]}]}`)
	write("cases.jsonl", "{\"fn\":\"f\",\"args\":[1],\"ok\":2}\n")
	write("recorded-from.json", "{}\n")
	write("port.go", "package port\nfunc F(x int) int { return x * 2 }\n")
	return dir
}

func writeNextGate(t *testing.T, dir string, passed bool, failed []string, heldOut map[string]any) {
	t.Helper()
	port := evidence.PortVersion(dir)
	input, err := evidence.InputID(dir)
	if err != nil {
		t.Fatal(err)
	}
	checks := []map[string]any{
		{"name": "behavior", "passed": true},
		{"name": "api", "passed": true},
		{"name": "held-out", "passed": !contains(failed, "held-out")},
	}
	for _, name := range failed {
		if name != "held-out" {
			checks = append(checks, map[string]any{"name": name, "passed": false})
		}
	}
	if failed == nil {
		failed = []string{}
	}
	body := map[string]any{
		"schema": state.Schema("gate"), "at": state.Now(), "port": port, "gate_input_id": input,
		"passed": passed, "failed": failed,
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
	if err := os.WriteFile(filepath.Join(dir, state.LastGate), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSuggestFollowsReplayFailureAndHeldOutEvidence(t *testing.T) {
	dir := nextEvidenceCrate(t)
	evidence.SaveReplay(dir, diff.Outcome{Cases: 1, Matched: 0, Mismatch: []diff.Mismatch{{Fn: "f"}}})
	s, err := Suggest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Code != "fix_replay" || !strings.HasPrefix(s.Command, "diff") || !s.ReviewRequired {
		t.Fatalf("suggestion=%+v", s)
	}

	dir = nextEvidenceCrate(t)
	evidence.SaveReplay(dir, diff.Outcome{Cases: 1, Matched: 1})
	writeNextGate(t, dir, false, []string{"held-out"}, map[string]any{"requested": 9, "seed": 42, "fresh": 8, "failed": 1})
	s, err = Suggest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Code != "reproduce_held_out" || !strings.Contains(s.Command, "--held-out-seed 42") || !strings.Contains(s.Command, "--held-out-cases 9") {
		t.Fatalf("suggestion=%+v", s)
	}
}

func TestSuggestUsesMutationAndCoverageEvidenceAfterPassingGate(t *testing.T) {
	dir := nextEvidenceCrate(t)
	evidence.SaveReplay(dir, diff.Outcome{Cases: 1, Matched: 1})
	writeNextGate(t, dir, true, []string{}, map[string]any{"requested": 5, "seed": 7, "fresh": 3})
	s, err := Suggest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Code != "mutate" || !strings.HasPrefix(s.Command, "mutate") {
		t.Fatalf("suggestion=%+v", s)
	}
	evidence.SaveMutation(dir, []mutate.Result{{Variant: "variant-1", Cases: 1, Matched: 1, Killed: false}})
	s, err = Suggest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Code != "review_mutants" || !strings.Contains(s.Reasons[0], "surviving") {
		t.Fatalf("suggestion=%+v", s)
	}
	evidence.SaveMutation(dir, []mutate.Result{{Variant: "variant-1", Cases: 1, Mismatches: 1, Killed: true}})
	s, err = SuggestWithIntervals(dir, []string{"f:0:10:20"})
	if err != nil {
		t.Fatal(err)
	}
	if s.Code != "expand_coverage" || !strings.Contains(s.Command, "--interval f:0:10:20") || !s.ReviewRequired {
		t.Fatalf("suggestion=%+v", s)
	}
}

func TestSuggestRequiresHeldOutAndCurrentMutationEvidence(t *testing.T) {
	dir := nextEvidenceCrate(t)
	evidence.SaveReplay(dir, diff.Outcome{Cases: 1, Matched: 1})
	writeNextGate(t, dir, true, []string{}, nil)
	s, err := Suggest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Code != "held_out_missing" || !strings.HasPrefix(s.Command, "gate") || !s.ReviewRequired {
		t.Fatalf("suggestion=%+v", s)
	}

	dir = nextEvidenceCrate(t)
	evidence.SaveReplay(dir, diff.Outcome{Cases: 1, Matched: 1})
	writeNextGate(t, dir, true, []string{}, map[string]any{"requested": 5, "seed": 7, "fresh": 3})
	evidence.SaveMutation(dir, []mutate.Result{{Variant: "variant-1", Cases: 1, Mismatches: 1, Killed: true}})
	// A mutation receipt stamped with another port is stale even while the gate receipt is
	// current; next must ask for the mutation run again.
	mutationPath := filepath.Join(dir, state.LastMutation)
	rawReceipt, err := os.ReadFile(mutationPath)
	if err != nil {
		t.Fatal(err)
	}
	var receipt map[string]any
	if err := json.Unmarshal(rawReceipt, &receipt); err != nil {
		t.Fatal(err)
	}
	receipt["port"] = "an-older-port"
	rawReceipt, err = json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mutationPath, rawReceipt, 0o644); err != nil {
		t.Fatal(err)
	}
	s, err = Suggest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Code != "mutate" || !s.ReviewRequired || !strings.Contains(s.Reasons[0], "stale") {
		t.Fatalf("suggestion=%+v", s)
	}
}
