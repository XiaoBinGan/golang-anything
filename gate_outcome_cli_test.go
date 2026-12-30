package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/anneal"
	"github.com/XiaoBinGan/golang-anything/internal/audit"
	"github.com/XiaoBinGan/golang-anything/internal/knownfailures"
	"github.com/XiaoBinGan/golang-anything/internal/state"
)

func captureGateStdout(t *testing.T, args []string) (string, error) {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	done := make(chan string, 1)
	go func() {
		raw, _ := io.ReadAll(r)
		done <- string(raw)
	}()
	runErr := runDiff(args, true)
	_ = w.Close()
	os.Stdout = old
	out := <-done
	_ = r.Close()
	return out, runErr
}

func gateFailureFixture(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	crate := filepath.Join(repo, "testdata", "sample", "port-rs")
	copyFixtureTree(t, filepath.Join("testdata", "sample", "port-rs"), crate)
	copyFixtureTree(t, filepath.Join("testdata", "sample", "src", "text.ts"), filepath.Join(repo, "testdata", "sample", "src", "text.ts"))
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module github.com/XiaoBinGan/golang-anything\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeGateSettings(t, crate, `{"anneal":"require"}`)
	t.Setenv(anneal.ProgramEnv, filepath.Join(repo, "no-such-anneal"))
	t.Setenv(anneal.UpstreamEnv, "")
	return crate
}

func TestGateJSONIsTheCompleteVerdictAndMatchesSavedReceipt(t *testing.T) {
	crate := gateFailureFixture(t)
	out, runErr := captureGateStdout(t, []string{"--json", crate})
	if runErr == nil || !strings.Contains(runErr.Error(), "gate: anneal:") {
		t.Fatalf("required Anneal gate = %v, want anneal failure", runErr)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &fields); err != nil {
		t.Fatalf("gate --json did not print one JSON object: %v\n%s", err, out)
	}
	for _, key := range []string{
		"schema", "at", "port", "passed", "failed", "behavior", "progress",
		"checks", "comparison", "notes",
	} {
		if _, ok := fields[key]; !ok {
			t.Errorf("gate --json has no %q: %s", key, out)
		}
	}
	for _, diffOnly := range []string{"mismatches", "cases", "matched"} {
		if _, ok := fields[diffOnly]; ok {
			t.Errorf("gate --json still prints the diff payload key %q", diffOnly)
		}
	}
	var result lastGateResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("decode complete gate result: %v", err)
	}
	if result.Passed || !reflect.DeepEqual(result.Failed, []string{"anneal"}) {
		t.Fatalf("gate result = passed %v failed %v, want failed anneal", result.Passed, result.Failed)
	}
	if result.Progress == nil || result.Progress.Total == 0 ||
		result.Progress.Passing+result.Progress.KnownFailing+result.Progress.Failing != result.Progress.Total {
		t.Fatalf("gate progress = %+v, want a consistent replay count", result.Progress)
	}
	found := false
	for _, check := range result.Checks {
		if check.Name == "anneal" && !check.Passed && check.Outcome == "failed" {
			found = true
		}
	}
	if !found {
		t.Fatalf("gate result checks = %+v, want the failed anneal check", result.Checks)
	}
	var saved lastGateResult
	if err := state.Load(crate, state.LastGate, &saved); err != nil {
		t.Fatalf("load last gate: %v", err)
	}
	if !reflect.DeepEqual(result, saved) {
		t.Fatalf("gate --json and last-gate.json disagree:\nstdout=%+v\nsaved=%+v", result, saved)
	}

	history := knownfailures.ReadHistory(crate)
	if len(history) == 0 {
		t.Fatal("failed gate wrote no progress history")
	}
	last := history[len(history)-1]
	if last.Passed || last.Total != result.Progress.Total || last.Passing != result.Progress.Passing ||
		last.Failing != result.Progress.Failing {
		t.Fatalf("failed gate history = %+v, want the same counts as progress %+v", last, result.Progress)
	}
	xmlReport, complete, err := gateJUnitFromJSON([]byte(out))
	if err != nil || !complete {
		t.Fatalf("JUnit from full gate JSON = complete %v, err %v", complete, err)
	}
	for _, want := range []string{`tests="`, `failures="1"`, `errors="0"`, `name="anneal"`, `Gate check failed`} {
		if !strings.Contains(string(xmlReport), want) {
			t.Errorf("JUnit XML missing %q:\n%s", want, xmlReport)
		}
	}
	if strings.Contains(string(xmlReport), "requires Anneal") {
		t.Errorf("JUnit XML copied the check detail instead of only naming the failure:\n%s", xmlReport)
	}
}

func TestGateJSONOnSuccessIsCompleteAndCarriesPassingChecks(t *testing.T) {
	crate := gateFailureFixture(t)
	if err := os.Remove(filepath.Join(crate, gateSettingsFile)); err != nil {
		t.Fatal(err)
	}
	out, runErr := captureGateStdout(t, []string{"--json", crate})
	if runErr != nil {
		t.Fatalf("passing gate --json: %v\n%s", runErr, out)
	}
	var result lastGateResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("gate --json on success is not one JSON object: %v\n%s", err, out)
	}
	if !result.Passed || len(result.Failed) != 0 || result.Progress == nil || result.Progress.Failing != 0 {
		t.Fatalf("passing gate result = %+v", result)
	}
	names := map[string]bool{}
	for _, check := range result.Checks {
		names[check.Name] = true
		if !check.Passed && check.Outcome != "failed" {
			t.Errorf("failed check %q has outcome %q", check.Name, check.Outcome)
		}
	}
	for _, want := range []string{"behavior", "api", "coverage", "error cases", "panics", "spawns", "literals", "tests", "go test"} {
		if !names[want] {
			t.Errorf("passing gate JSON omitted check %q: %v", want, names)
		}
	}
}

func TestGateJSONEventsAreOnlyJSONLinesAndEndInResult(t *testing.T) {
	crate := gateFailureFixture(t)
	out, runErr := captureGateStdout(t, []string{"--json-events", crate})
	if runErr == nil {
		t.Fatal("required Anneal failure passed under --json-events")
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 2 {
		t.Fatalf("gate --json-events printed %d lines, want checks and a result:\n%s", len(lines), out)
	}
	seen := map[string]bool{}
	for i, line := range lines {
		var event map[string]json.RawMessage
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("json-events line %d is not JSON: %v\n%s", i+1, err, line)
		}
		var kind string
		if err := json.Unmarshal(event["event"], &kind); err != nil {
			t.Fatalf("json-events line %d has no event: %s", i+1, line)
		}
		if i < len(lines)-1 {
			if kind != "check" {
				t.Fatalf("non-final json-events line %d has event %q, want check", i+1, kind)
			}
			var name string
			_ = json.Unmarshal(event["name"], &name)
			seen[name] = true
			continue
		}
		if kind != "result" {
			t.Fatalf("final json-events line has event %q, want result", kind)
		}
		var result lastGateResult
		if err := json.Unmarshal([]byte(line), &result); err != nil {
			t.Fatalf("decode final event: %v", err)
		}
		if result.Passed || !reflect.DeepEqual(result.Failed, []string{"anneal"}) {
			t.Fatalf("final event = %+v, want failed anneal", result)
		}
	}
	for _, name := range []string{"behavior", "anneal"} {
		if !seen[name] {
			t.Errorf("json-events check stream omitted %q: %v", name, seen)
		}
	}
}

func TestGateRejectsConflictingAliasesAndInvalidCounts(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--heldout", "1", "--held-out-cases", "2", "crate"}, "name the same option"},
		{[]string{"--heldout-seed", "1", "--held-out-seed", "2", "crate"}, "name the same option"},
		{[]string{"--held-out-cases", "0", "--heldout-seed", "1", "crate"}, "zero held-out count turns them off"},
		{[]string{"--json", "--json-events", "crate"}, "cannot be combined"},
		{[]string{"--accept-dropped", "-1", "crate"}, "count of 0 or more"},
		{[]string{"--held-out-cases", "-1", "crate"}, "count of 0 or more"},
		{[]string{"--held-out-seed", "-1", "crate"}, "seed of 0 or more"},
	} {
		err := runDiff(tc.args, true)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("gate %v error = %v, want %q", tc.args, err, tc.want)
		}
	}
	for _, args := range [][]string{
		{"--accept-dropped", "1", "crate"},
		{"--held-out-cases", "1", "crate"},
		{"--held-out-seed", "1", "crate"},
		{"--json-events", "crate"},
	} {
		err := runDiff(args, false)
		if err == nil || !strings.Contains(err.Error(), "diff does not support") {
			t.Errorf("diff %v error = %v, want an explicit gate-only refusal", args, err)
		}
	}
}

func TestGateJUnitRejectsIncoherentCompleteReports(t *testing.T) {
	good := lastGateResult{
		Stamp:    state.NewStamp("port-v1", "gate"),
		Passed:   false,
		Failed:   []string{"anneal"},
		Behavior: &audit.Count{Matched: 3, Total: 3},
		Progress: &knownfailures.Progress{Passing: 3, Total: 3},
		Checks: []lastGateCheck{
			{Name: "behavior", Passed: true, Outcome: "passed", Detail: "3/3 match"},
			{Name: "anneal", Passed: false, Outcome: "failed", Detail: "no proof", Fix: "add proof"},
			{Name: "api", Passed: true, Outcome: "passed", Detail: "every export is in the port"},
		},
		Notes: []string{},
	}
	rawOf := func(r lastGateResult) []byte {
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	if _, complete, err := gateJUnitFromJSON(rawOf(good)); err != nil || !complete {
		t.Fatalf("control report refused: complete=%v err=%v", complete, err)
	}
	for _, tc := range []struct {
		name string
		edit func(*lastGateResult)
		want string
	}{
		{"failed disagrees", func(r *lastGateResult) { r.Failed = []string{} }, "disagrees with the checks"},
		{"passed disagrees", func(r *lastGateResult) { r.Passed = true }, "disagrees with the checks"},
		{"duplicate check", func(r *lastGateResult) { r.Checks[1].Name = "behavior" }, "duplicate gate check"},
		{"blank check name", func(r *lastGateResult) { r.Checks[1].Name = " anneal" }, "invalid gate check name"},
		{"blank stamp", func(r *lastGateResult) { r.At = "" }, "incomplete gate stamp"},
		{"progress total", func(r *lastGateResult) { r.Progress.Total = 4 }, "progress disagrees"},
		{"behavior count", func(r *lastGateResult) { r.Behavior.Matched = 2 }, "behavior counts"},
		{"failed behavior without failed check", func(r *lastGateResult) { r.Progress.Passing, r.Progress.Failing = 2, 1 }, "progress disagrees"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := good
			bad.Failed = append([]string(nil), good.Failed...)
			bad.Checks = append([]lastGateCheck(nil), good.Checks...)
			if good.Progress != nil {
				p := *good.Progress
				bad.Progress = &p
			}
			if good.Behavior != nil {
				b := *good.Behavior
				bad.Behavior = &b
			}
			tc.edit(&bad)
			if _, _, err := gateJUnitFromJSON(rawOf(bad)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("gate JUnit error = %v, want %q", err, tc.want)
			}
		})
	}
	if _, _, err := gateJUnitFromJSON(make([]byte, gateJUnitLimit+1)); err == nil || !strings.Contains(err.Error(), "8 MiB") {
		t.Fatalf("oversized gate JSON error = %v, want the size limit", err)
	}
	if _, _, err := gateJUnitFromJSON([]byte("\xff{}")); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Fatalf("invalid UTF-8 gate JSON error = %v", err)
	}
}
