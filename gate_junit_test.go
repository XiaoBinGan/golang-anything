package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/audit"
	"github.com/XiaoBinGan/golang-anything/internal/knownfailures"
	"github.com/XiaoBinGan/golang-anything/internal/recording"
	"github.com/XiaoBinGan/golang-anything/internal/state"
)

func gateJUnitTestReport(extra []string, wantFailed ...string) lastGateResult {
	failed := map[string]bool{}
	for _, name := range wantFailed {
		failed[name] = true
	}
	names := append([]string{
		"behavior", "known diffs", "known failures", "api", "recording",
		"coverage", "error cases", "panics", "tests", "go test",
	}, extra...)
	checks := make([]lastGateCheck, 0, len(names))
	failedNames := make([]string, 0)
	for _, name := range names {
		passed := !failed[name]
		outcome := "passed"
		if !passed {
			outcome = "failed"
			failedNames = append(failedNames, name)
		}
		checks = append(checks, lastGateCheck{
			Name: name, Passed: passed, Outcome: outcome,
			Detail: "PRIVATE recorded input", Fix: "PRIVATE command",
		})
	}
	progress := &knownfailures.Progress{Passing: 3, Total: 3}
	behavior := &audit.Count{Matched: 3, Total: 3}
	if failed["behavior"] {
		progress.Passing, progress.Failing = 2, 1
		behavior.Matched = 2
	}
	return lastGateResult{
		Stamp:      state.Stamp{Schema: state.Schema("gate"), At: "2026-12-15T00:00:00Z", Port: "port-1"},
		Passed:     len(failedNames) == 0,
		Failed:     failedNames,
		Behavior:   behavior,
		Progress:   progress,
		Checks:     checks,
		Comparison: recording.Loosening{},
		Notes:      []string{},
	}
}

func gateJUnitTestJSON(t *testing.T, report lastGateResult) []byte {
	t.Helper()
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func gateJUnitTestMutate(t *testing.T, raw []byte, mutate func(map[string]any)) []byte {
	t.Helper()
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	mutate(value)
	out, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func gateJUnitTestCheck(value map[string]any, index int) map[string]any {
	return value["checks"].([]any)[index].(map[string]any)
}

func gateJUnitTestAddHeldOut(report *lastGateResult, passed bool, counts audit.HeldOutCounts) {
	outcome := "passed"
	if !passed {
		outcome = "failed"
		report.Failed = append(report.Failed, "held-out")
		report.Passed = false
	}
	report.Checks = append(report.Checks, lastGateCheck{
		Name: "held-out", Passed: passed, Outcome: outcome, Detail: "PRIVATE held-out detail",
	})
	report.HeldOut = &counts
}

func TestGateJUnitAcceptsBOMAndWritesOnlyXMLToStdout(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	raw := gateJUnitTestJSON(t, gateJUnitTestReport(nil, "behavior"))
	if err := os.WriteFile("gate.json", raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("bom.json", append([]byte{0xef, 0xbb, 0xbf}, raw...), 0o644); err != nil {
		t.Fatal(err)
	}
	plain, err := captureGateStdout(t, []string{"--junit-from", "gate.json"})
	if err != nil {
		t.Fatalf("plain conversion failed: %v", err)
	}
	marked, err := captureGateStdout(t, []string{"--junit-from", "bom.json"})
	if err != nil {
		t.Fatalf("BOM conversion failed: %v", err)
	}
	if marked != plain {
		t.Fatalf("BOM changed the JUnit output:\nplain=%q\nmarked=%q", plain, marked)
	}
	if !strings.HasPrefix(marked, `<?xml`) || !strings.HasSuffix(marked, "</testsuite>\n") {
		t.Fatalf("JUnit output has the wrong frame: %q", marked)
	}
	if strings.Contains(marked, "PRIVATE") {
		t.Fatalf("JUnit output replayed private details: %s", marked)
	}
	if _, err := os.Stat(filepath.Join(dir, ".golang-anything")); !os.IsNotExist(err) {
		t.Fatalf("gate --junit-from touched crate state: %v", err)
	}
}

func TestGateJUnitReportsFailureByNameWithoutLeakingDetails(t *testing.T) {
	raw := gateJUnitTestJSON(t, gateJUnitTestReport(nil, "behavior"))
	xmlReport, complete, err := gateJUnitFromJSON(raw)
	if err != nil || !complete {
		t.Fatalf("conversion = complete %v, err %v", complete, err)
	}
	xml := string(xmlReport)
	for _, want := range []string{
		`tests="10" failures="1" errors="0"`,
		`name="behavior"><failure message="Gate check failed"/></testcase>`,
	} {
		if !strings.Contains(xml, want) {
			t.Errorf("gate JUnit missing %q:\n%s", want, xml)
		}
	}
	if strings.Count(xml, "<testcase ") != 10 || strings.Count(xml, "<failure ") != 1 {
		t.Fatalf("gate JUnit counts disagree with the checks:\n%s", xml)
	}
	if strings.Contains(xml, "PRIVATE") || strings.Contains(xml, "fix:") {
		t.Fatalf("gate JUnit leaked the saved diagnostics:\n%s", xml)
	}
	if !strings.HasSuffix(xml, "</testsuite>\n") {
		t.Fatalf("gate JUnit has no final newline:\n%q", xml)
	}
}

func TestGateJUnitFailedVerdictStillExitsSuccessfully(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.WriteFile("gate.json", gateJUnitTestJSON(t, gateJUnitTestReport(nil, "behavior")), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := captureGateStdout(t, []string{"--junit-from", "gate.json"})
	if err != nil {
		t.Fatalf("converting a complete failed gate verdict exited with %v", err)
	}
	if !strings.Contains(out, `failures="1"`) || strings.Contains(out, "PRIVATE") {
		t.Fatalf("failed verdict JUnit = %q", out)
	}
}

func TestGateJUnitEscapesCheckNames(t *testing.T) {
	const name = `a & b < "x"> '`
	raw := gateJUnitTestJSON(t, gateJUnitTestReport([]string{name}))
	xmlReport, complete, err := gateJUnitFromJSON(raw)
	if err != nil || !complete {
		t.Fatalf("conversion = complete %v, err %v", complete, err)
	}
	xml := string(xmlReport)
	if !strings.Contains(xml, `tests="11" failures="0" errors="0"`) {
		t.Fatalf("escaped-name report counts = %s", xml)
	}
	if !strings.Contains(xml, `name="a &amp; b &lt; &quot;x&quot;&gt; &apos;"`) {
		t.Fatalf("escaped check name missing:\n%s", xml)
	}
	if strings.Contains(xml, "<failure") {
		t.Fatalf("passing escaped-name check became a failure:\n%s", xml)
	}
}

func TestGateJUnitRejectsPartialAndContradictoryReports(t *testing.T) {
	green := gateJUnitTestReport(nil)
	valid := gateJUnitTestJSON(t, green)
	type invalidReport struct {
		name string
		raw  []byte
	}
	invalid := []invalidReport{
		{"empty", []byte{}},
		{"truncated", append([]byte(nil), valid[:len(valid)-1]...)},
		{"two JSON values", bytes.Join([][]byte{valid, valid}, []byte("\n"))},
		{"oversized trailing whitespace", append(append([]byte(nil), valid...), bytes.Repeat([]byte(" "), gateJUnitLimit)...)},
		{"duplicate passed key", bytes.Replace(valid, []byte(`"passed":true`), []byte(`"passed":false,"passed":true`), 1)},
	}
	invalid = append(invalid, []invalidReport{
		{"failed disagrees", gateJUnitTestMutate(t, valid, func(v map[string]any) { v["failed"] = []any{"api"} })},
		invalidReport{"failed is null", gateJUnitTestMutate(t, valid, func(v map[string]any) { v["failed"] = nil })},
		invalidReport{"checks empty", gateJUnitTestMutate(t, valid, func(v map[string]any) { v["checks"] = []any{} })},
		invalidReport{"comparison null", gateJUnitTestMutate(t, valid, func(v map[string]any) { v["comparison"] = nil })},
		invalidReport{"comparison array", gateJUnitTestMutate(t, valid, func(v map[string]any) { v["comparison"] = []any{} })},
		invalidReport{"notes null", gateJUnitTestMutate(t, valid, func(v map[string]any) { v["notes"] = nil })},
		invalidReport{"notes not strings", gateJUnitTestMutate(t, valid, func(v map[string]any) { v["notes"] = []any{"ok", 3} })},
		invalidReport{"missing notes", gateJUnitTestMutate(t, valid, func(v map[string]any) { delete(v, "notes") })},
		{"passed disagrees", gateJUnitTestMutate(t, valid, func(v map[string]any) { v["passed"] = false })},
		{"wrong schema", gateJUnitTestMutate(t, valid, func(v map[string]any) { v["schema"] = "rust-anything/diff@1" })},
		{"blank check name", gateJUnitTestMutate(t, valid, func(v map[string]any) { gateJUnitTestCheck(v, 1)["name"] = "" })},
		{"NUL in check name", gateJUnitTestMutate(t, valid, func(v map[string]any) { gateJUnitTestCheck(v, 1)["name"] = "a\x00b" })},
		{"duplicate check", gateJUnitTestMutate(t, valid, func(v map[string]any) {
			gateJUnitTestCheck(v, 1)["name"] = gateJUnitTestCheck(v, 0)["name"]
		})},
		{"check passed is not bool", gateJUnitTestMutate(t, valid, func(v map[string]any) {
			gateJUnitTestCheck(v, 1)["passed"] = "PRIVATE"
		})},
		{"check passed disagrees", gateJUnitTestMutate(t, valid, func(v map[string]any) {
			gateJUnitTestCheck(v, 1)["passed"] = false
		})},
		{"check detail null", gateJUnitTestMutate(t, valid, func(v map[string]any) {
			gateJUnitTestCheck(v, 1)["detail"] = nil
		})},
		{"check passed missing", gateJUnitTestMutate(t, valid, func(v map[string]any) {
			delete(gateJUnitTestCheck(v, 1), "passed")
		})},
		{"check skipped not bool", gateJUnitTestMutate(t, valid, func(v map[string]any) {
			gateJUnitTestCheck(v, 1)["skipped"] = "PRIVATE"
		})},
		{"skipped check failed", gateJUnitTestMutate(t, valid, func(v map[string]any) {
			check := gateJUnitTestCheck(v, 1)
			check["skipped"], check["passed"] = true, false
		})},
		{"progress missing count", gateJUnitTestMutate(t, valid, func(v map[string]any) {
			delete(v["progress"].(map[string]any), "failing")
		})},
		{"progress total zero", gateJUnitTestMutate(t, valid, func(v map[string]any) {
			progress := v["progress"].(map[string]any)
			progress["passing"], progress["known_failing"], progress["failing"], progress["total"] = 0, 0, 0, 0
		})},
		{"listed failures without check", gateJUnitTestMutate(t, valid, func(v map[string]any) {
			checks := v["checks"].([]any)
			v["checks"] = append(checks[:2], checks[3:]...)
			v["progress"].(map[string]any)["listed"] = 1
		})},
		{"fixed failure with passing check", gateJUnitTestMutate(t, valid, func(v map[string]any) {
			progress := v["progress"].(map[string]any)
			progress["listed"] = 1
			progress["fixed"] = []any{map[string]any{"line": 1, "entry": "f deadbeef"}}
		})},
		{"behavior missing count", gateJUnitTestMutate(t, valid, func(v map[string]any) {
			delete(v["behavior"].(map[string]any), "total")
		})},
	}...)
	for _, tc := range invalid {
		report, _, err := gateJUnitFromJSON(tc.raw)
		if err == nil {
			t.Errorf("%s: accepted malformed report", tc.name)
		}
		if len(report) != 0 {
			t.Errorf("%s: emitted partial XML: %q", tc.name, report)
		}
		if err != nil && strings.Contains(err.Error(), "PRIVATE") {
			t.Errorf("%s: error leaked private input: %v", tc.name, err)
		}
	}
}

func TestGateJUnitReplaySummariesMustAgreeWithTheChecks(t *testing.T) {
	full := gateJUnitTestReport(nil)
	gateJUnitTestAddHeldOut(&full, true, audit.HeldOutCounts{Requested: 50, Seed: 42, Fresh: 1})
	valid := gateJUnitTestJSON(t, full)
	if _, complete, err := gateJUnitFromJSON(valid); err != nil || !complete {
		t.Fatalf("control replay report = complete %v, err %v", complete, err)
	}
	countsOnly := gateJUnitTestMutate(t, valid, func(v map[string]any) { delete(v, "progress") })
	if _, complete, err := gateJUnitFromJSON(countsOnly); err != nil || !complete {
		t.Fatalf("behavior counts without progress = complete %v, err %v", complete, err)
	}
	for _, matched := range []int{0, 4} {
		bad := gateJUnitTestMutate(t, countsOnly, func(v map[string]any) {
			v["behavior"].(map[string]any)["matched"] = matched
		})
		if report, _, err := gateJUnitFromJSON(bad); err == nil || len(report) != 0 {
			t.Fatalf("behavior matched=%d was accepted", matched)
		}
	}

	red := gateJUnitTestReport(nil, "behavior")
	if _, complete, err := gateJUnitFromJSON(gateJUnitTestJSON(t, red)); err != nil || !complete {
		t.Fatalf("failed behavior report = complete %v, err %v", complete, err)
	}
	wrong := gateJUnitTestReport(nil)
	wrong.Progress.Passing, wrong.Progress.Failing = 2, 1
	wrong.Behavior.Matched = 2
	if report, _, err := gateJUnitFromJSON(gateJUnitTestJSON(t, wrong)); err == nil || len(report) != 0 {
		t.Fatal("passing behavior check was accepted with failing progress")
	}

	known := gateJUnitTestReport(nil)
	known.Progress.Passing, known.Progress.KnownFailing = 2, 1
	known.Progress.Listed = 1
	known.Behavior.Matched = 2
	if _, complete, err := gateJUnitFromJSON(gateJUnitTestJSON(t, known)); err != nil || !complete {
		t.Fatalf("known-failing report = complete %v, err %v", complete, err)
	}
	withHeldOut := gateJUnitTestReport(nil)
	withHeldOut.Progress.Passing, withHeldOut.Progress.KnownFailing = 2, 1
	withHeldOut.Progress.Listed = 1
	withHeldOut.Behavior.Matched = 2
	gateJUnitTestAddHeldOut(&withHeldOut, true, audit.HeldOutCounts{Requested: 50, Seed: 42, Fresh: 1})
	if report, _, err := gateJUnitFromJSON(gateJUnitTestJSON(t, withHeldOut)); err == nil || len(report) != 0 {
		t.Fatal("known-failing report with held-out evidence was accepted")
	}

	missingExport := gateJUnitTestReport(nil)
	gateJUnitTestAddHeldOut(&missingExport, false, audit.HeldOutCounts{Requested: 50, Seed: 42, Fresh: 1})
	if _, complete, err := gateJUnitFromJSON(gateJUnitTestJSON(t, missingExport)); err != nil || !complete {
		t.Fatalf("held-out check failure without mismatches = complete %v, err %v", complete, err)
	}

	badHeldOut := gateJUnitTestReport(nil)
	gateJUnitTestAddHeldOut(&badHeldOut, true, audit.HeldOutCounts{Requested: 50, Seed: 42, Fresh: 1, Failed: 1})
	if report, _, err := gateJUnitFromJSON(gateJUnitTestJSON(t, badHeldOut)); err == nil || len(report) != 0 {
		t.Fatal("held-out mismatches with a passing check were accepted")
	}
	zeroHeldOut := gateJUnitTestReport(nil)
	gateJUnitTestAddHeldOut(&zeroHeldOut, false, audit.HeldOutCounts{Requested: 50, Seed: 42})
	if report, _, err := gateJUnitFromJSON(gateJUnitTestJSON(t, zeroHeldOut)); err == nil || len(report) != 0 {
		t.Fatal("failed held-out check with no comparable inputs was accepted")
	}
	overflow := gateJUnitTestReport(nil)
	gateJUnitTestAddHeldOut(&overflow, true, audit.HeldOutCounts{
		Requested: 50, Seed: 42, Fresh: int(^uint(0) >> 1), Explored: 1,
	})
	if report, _, err := gateJUnitFromJSON(gateJUnitTestJSON(t, overflow)); err == nil || len(report) != 0 {
		t.Fatal("held-out total overflow was accepted")
	}
}

func TestGateJUnitRejectsInvalidHeldOutCounts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*audit.HeldOutCounts)
	}{
		{"negative requested", func(h *audit.HeldOutCounts) { h.Requested = -1 }},
		{"negative fresh", func(h *audit.HeldOutCounts) { h.Fresh = -1 }},
		{"negative explored", func(h *audit.HeldOutCounts) { h.Explored = -1 }},
		{"negative perturbed", func(h *audit.HeldOutCounts) { h.Perturbed = -1 }},
		{"negative accepted", func(h *audit.HeldOutCounts) { h.Accepted = -1 }},
		{"negative failed", func(h *audit.HeldOutCounts) { h.Failed = -1 }},
		{"negative ill typed", func(h *audit.HeldOutCounts) { h.IllTyped = -1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := gateJUnitTestReport(nil)
			counts := audit.HeldOutCounts{Requested: 50, Seed: 42, Fresh: 1}
			tc.mutate(&counts)
			gateJUnitTestAddHeldOut(&report, true, counts)
			raw := gateJUnitTestJSON(t, report)
			xmlReport, _, err := gateJUnitFromJSON(raw)
			if err == nil || len(xmlReport) != 0 {
				t.Fatalf("invalid held-out count was accepted: %s", raw)
			}
		})
	}
	// Overflowing accepted+failed is not rejected by the per-field non-negative checks.
	report := gateJUnitTestReport(nil)
	gateJUnitTestAddHeldOut(&report, true, audit.HeldOutCounts{
		Requested: 50, Seed: 42, Fresh: 1, Accepted: int(^uint(0) >> 1), Failed: 1,
	})
	if xmlReport, _, err := gateJUnitFromJSON(gateJUnitTestJSON(t, report)); err == nil || len(xmlReport) != 0 {
		t.Fatal("overflowing held-out outcomes were accepted")
	}
}

func TestGateJUnitMapsSkippedChecks(t *testing.T) {
	report := gateJUnitTestReport([]string{"held-out"})
	for i := range report.Checks {
		if report.Checks[i].Name == "held-out" {
			report.Checks[i].Skipped = true
			report.Checks[i].Outcome = "not_run"
		}
	}
	xmlReport, complete, err := gateJUnitFromJSON(gateJUnitTestJSON(t, report))
	if err != nil || !complete {
		t.Fatalf("skipped report = complete %v, err %v", complete, err)
	}
	xml := string(xmlReport)
	if !strings.Contains(xml, `skipped="1"`) || !strings.Contains(xml, `name="held-out"><skipped/></testcase>`) {
		t.Fatalf("skipped check was reported as having run:\n%s", xml)
	}
	if strings.Contains(xml, "PRIVATE") {
		t.Fatalf("skipped check leaked its detail:\n%s", xml)
	}
}

func TestGateJUnitFromCannotBeCombinedWithAGateRun(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.WriteFile("gate.json", gateJUnitTestJSON(t, gateJUnitTestReport(nil)), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"--junit-from", "gate.json", "--history"},
		{"--junit-from", "gate.json", "--json"},
		{"--junit-from", "gate.json", "--json-events"},
		{"--junit-from", "gate.json", "--held-out-cases=0"},
		{"--junit-from", "gate.json", "--junit-out", "out.xml"},
		{"--junit-from", "gate.json", "."},
	} {
		out, err := captureGateStdout(t, args)
		if err == nil {
			t.Errorf("%v succeeded", args)
		}
		if strings.Contains(out, "<testsuite") {
			t.Errorf("%v wrote JUnit XML before refusing: %q", args, out)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".golang-anything")); !os.IsNotExist(err) {
		t.Fatalf("refused conversion touched crate state: %v", err)
	}
}
