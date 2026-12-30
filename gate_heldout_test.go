package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/diff"
	"github.com/XiaoBinGan/golang-anything/internal/fuzz"
	"github.com/XiaoBinGan/golang-anything/internal/knownfailures"
)

func TestHeldOutKnownFailuresSkipWithoutSeedAndFailWithSeed(t *testing.T) {
	if got := checkHeldOutKnownFailures(0, 0); got != nil {
		t.Fatalf("no listed failures produced a check: %+v", got)
	}
	skipped := checkHeldOutKnownFailures(1, 0)
	if skipped == nil || !skipped.Passed || !skipped.Skipped {
		t.Fatalf("one listed failure without a seed = %+v, want a passing skipped check", skipped)
	}
	for _, want := range []string{
		"skipped: 1 listed case in known-failures.txt still fails",
		"held-out inputs would only find them again",
		"it runs once the list is empty",
	} {
		if !strings.Contains(skipped.Detail, want) {
			t.Fatalf("detail = %q, want %q", skipped.Detail, want)
		}
	}
	if skipped.Fix != "" {
		t.Fatalf("a skipped check offered a fix: %q", skipped.Fix)
	}

	seeded := checkHeldOutKnownFailures(2, 123)
	if seeded == nil || seeded.Passed || seeded.Skipped {
		t.Fatalf("two listed failures with a seed = %+v, want a failed check", seeded)
	}
	if got, want := seeded.Detail,
		"not run: 2 listed cases in known-failures.txt still fail; --heldout-seed 123 cannot be replayed until the list is empty"; got != want {
		t.Fatalf("detail = %q, want %q", got, want)
	}
	if !strings.Contains(seeded.Fix, "resolve the listed failures in known-failures.txt") {
		t.Fatalf("fix = %q, want the replay advice", seeded.Fix)
	}
}

func TestHeldOutSummarySeparatesMatchesFromAcceptedAndUnanswered(t *testing.T) {
	res := fuzz.Result{
		Seed:             77,
		Calls:            10,
		Matched:          6,
		Skipped:          2,
		Nondeterministic: 1,
		Dropped:          1,
	}
	got := summarizeHeldOut(12, res)
	if got.Compared != 8 || got.Matched != 6 || got.Failed != 2 {
		t.Fatalf("summary = %+v, want 8 compared, 6 matched and 2 failed", got)
	}
	if got.Skipped != 2 || got.Nondeterministic != 1 || got.Dropped != 1 {
		t.Fatalf("summary lost the unanswered classes: %+v", got)
	}
	if want := "6/8 fresh calls match (seed 77)"; got.detail() != want {
		t.Fatalf("detail = %q, want %q", got.detail(), want)
	}
	counts := got.auditCounts()
	if counts.Requested != 12 || counts.Seed != 77 || counts.Fresh != 8 {
		t.Fatalf("audit counts = %+v, want the requested, seed and compared counts", counts)
	}
	if counts.Accepted != 0 {
		t.Fatalf("matching fresh calls were recorded as accepted known differences: %+v", counts)
	}
	if counts.Failed != 2 {
		t.Fatalf("failed = %d, want the two mismatches", counts.Failed)
	}
	if counts.Nondeterministic != 1 || counts.Unanswered != 3 {
		t.Fatalf("unanswered audit counts = %+v, want 1 nondeterministic and 3 unanswered", counts)
	}
}

func TestHeldOutSummaryClampsMalformedCounts(t *testing.T) {
	got := summarizeHeldOut(-1, fuzz.Result{Seed: -5, Calls: -2, Matched: 5, Skipped: -4, Nondeterministic: -2, Dropped: -1})
	if got.Compared != 0 || got.Matched != 0 || got.Failed != 0 {
		t.Fatalf("summary = %+v, want zero comparable calls", got)
	}
	counts := got.auditCounts()
	if counts.Seed != 0 || counts.Nondeterministic != 0 || counts.Unanswered != 0 {
		t.Fatalf("audit counts = %+v, want negative values clamped", counts)
	}
}

func TestHeldOutDetailReportsTimingClassesAndLeftOutInputs(t *testing.T) {
	passed := heldOutSummary{
		Prepared: true, Seed: 9, Fresh: 10, Explored: 3, Perturbed: 4,
		Compared: 17, Matched: 17, Elapsed: 1200 * time.Millisecond,
	}
	detail := passed.detail()
	for _, want := range []string{
		"10 fresh, 3 explored and 4 perturbed inputs match the original (seed 9, 1.2s)",
	} {
		if !strings.Contains(detail, want) {
			t.Fatalf("passing detail = %q, want %q", detail, want)
		}
	}

	failed := heldOutSummary{
		Prepared: true, Seed: 9, Fresh: 10, FreshFailed: 2, Perturbed: 4, PerturbedFailed: 1,
		Compared: 14, Matched: 11, Failed: 3, IllTyped: 1, Elapsed: 2500 * time.Millisecond,
		Mismatches: []diff.Mismatch{
			{Fn: "f", Args: []any{"longer"}, Expected: "2", Got: "3"},
			{Fn: "g", Args: []any{"x"}, Expected: "1", Got: "0"},
		},
	}
	detail = failed.detail()
	for _, want := range []string{
		"3 of 14 inputs the recording does not hold differ from the original",
		"shortest: g(\"x\"): expected 1, got 0",
		"2 of 10 fresh and 1 of 4 perturbed inputs differ (seed 9, 2.5s)",
		"; 1 generated input outside the declared parameter types left out",
		"also: f(\"longer\"): expected 2, got 3",
	} {
		if !strings.Contains(detail, want) {
			t.Fatalf("failing detail = %q, want %q", detail, want)
		}
	}

	noComparison := heldOutNoComparisonCheck(heldOutSummary{
		Prepared: true, Skipped: 2, Nondeterministic: 1, Dropped: 3,
		IllTyped: 2, Elapsed: 300 * time.Millisecond,
	})
	for _, want := range []string{
		"nothing new to try (0.3s)",
		"2 skipped, 1 nondeterministic, 3 dropped",
		"; 2 generated inputs outside the declared parameter types left out",
	} {
		if !strings.Contains(noComparison.Detail, want) {
			t.Fatalf("no-comparison detail = %q, want %q", noComparison.Detail, want)
		}
	}
	if !noComparison.Passed || !noComparison.Skipped {
		t.Fatalf("no-comparison check = %+v, want a passing skipped check", noComparison)
	}
}

func TestGateRefusesSeedWithCheckOffBeforeReadingTheCrate(t *testing.T) {
	for _, seedFlag := range []string{"--held-out-seed", "--heldout-seed"} {
		dir := filepath.Join(t.TempDir(), "never-created")
		err := runDiff([]string{"--held-out-cases", "0", seedFlag, "5", dir}, true)
		if err == nil {
			t.Fatalf("gate with %s and --held-out-cases 0 passed", seedFlag)
		}
		for _, want := range []string{"--held-out-seed", "--held-out-cases 0"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error = %q, want %q", err, want)
			}
		}
		if _, statErr := os.Stat(dir); !os.IsNotExist(statErr) {
			t.Fatalf("a refused gate wrote to %s: %v", dir, statErr)
		}
	}
}

func TestGateHeldOutSkipsListedKnownFailuresUntilSeedReplay(t *testing.T) {
	repo := t.TempDir()
	crate := filepath.Join(repo, "testdata", "sample", "port-rs")
	copyFixtureTree(t, filepath.Join("testdata", "sample", "port-rs"), crate)
	copyFixtureTree(t, filepath.Join("testdata", "sample", "src", "text.ts"), filepath.Join(repo, "testdata", "sample", "src", "text.ts"))
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module github.com/XiaoBinGan/golang-anything\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	portPath := filepath.Join(crate, "port.go")
	original, err := os.ReadFile(portPath)
	if err != nil {
		t.Fatal(err)
	}
	const countHead = "func count(text string) (float64, error) {\n"
	port := string(original)
	if !strings.Contains(port, countHead) {
		t.Fatal("sample count function changed; update the known-failure fixture")
	}
	failing := strings.Replace(port, countHead,
		countHead+"\tif text == \"a\" {\n\t\treturn 7, nil\n\t}\n", 1)
	if err := os.WriteFile(portPath, []byte(failing), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := diff.Run(diff.Options{CrateDir: crate, Tolerance: 1e-9, Shown: 1 << 20, IgnoreKnown: true})
	if err != nil {
		t.Fatal(err)
	}
	list := make([]knownfailures.Mismatch, 0, len(out.Mismatch))
	for _, m := range out.Mismatch {
		list = append(list, knownfailures.Mismatch{Fn: m.Fn, Args: m.Args})
	}
	if n, err := knownfailures.Write(crate, list); err != nil || n == 0 {
		t.Fatalf("writing known failures = %d, %v; want at least one", n, err)
	}
	if err := runDiff([]string{"--accept-known-failures", "1", crate}, true); err != nil {
		t.Fatalf("gate with an accepted known failure: %v", err)
	}

	if err := runDiff([]string{"--heldout", "1", crate}, true); err != nil {
		t.Fatalf("gate with a held-out request while a known failure remains: %v", err)
	}
	skipped := gateAuditEntryForTest(t, crate)
	if skipped.Gate == nil || !skipped.Gate.Passed || !containsAuditName(skipped.Gate.NotRun, "held-out") {
		t.Fatalf("gate audit = %+v, want a passed gate with held-out not run", skipped.Gate)
	}
	if skipped.HeldOut != nil {
		t.Fatalf("a skipped held-out check recorded evidence: %+v", skipped.HeldOut)
	}

	err = runDiff([]string{"--heldout", "1", "--heldout-seed", "123", crate}, true)
	if err == nil || !strings.Contains(err.Error(),
		"gate: held-out: not run: 1 listed case in known-failures.txt still fails; --heldout-seed 123 cannot be replayed until the list is empty") {
		t.Fatalf("seeded held-out replay with a known failure = %v", err)
	}
	failed := gateAuditEntryForTest(t, crate)
	if failed.Gate == nil || failed.Gate.Passed || !containsAuditName(failed.Gate.Failed, "held-out") {
		t.Fatalf("failed gate audit = %+v, want held-out in failed checks", failed.Gate)
	}
}

// heldOutGateFixture copies the recorded sample without changing it. Tests that exercise the
// default held-out draw use a fresh seed and a copy so the fixture and its valid recording stay
// untouched.
func heldOutGateFixture(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	crate := filepath.Join(repo, "testdata", "sample", "port-rs")
	copyFixtureTree(t, filepath.Join("testdata", "sample", "port-rs"), crate)
	copyFixtureTree(t, filepath.Join("testdata", "sample", "src", "text.ts"), filepath.Join(repo, "testdata", "sample", "src", "text.ts"))
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module github.com/XiaoBinGan/golang-anything\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return crate
}

func TestGateUsesUpstreamHeldOutDefaultAndAcceptsSeedAlone(t *testing.T) {
	crate := heldOutGateFixture(t)
	out, runErr := captureGateStdout(t, []string{"--json", "--heldout-seed", "7", crate})
	if runErr != nil {
		t.Fatalf("gate with the default held-out count and an explicit seed: %v\n%s", runErr, out)
	}
	var result lastGateResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("decode gate JSON: %v\n%s", err, out)
	}
	if !result.Passed || result.HeldOut == nil {
		t.Fatalf("default gate result = %+v, want a passed gate with held-out evidence", result)
	}
	if result.HeldOut.Requested != heldOutCasesDefault || heldOutCasesDefault != 50 {
		t.Fatalf("default held-out request = %d (constant %d), want upstream's 50", result.HeldOut.Requested, heldOutCasesDefault)
	}
	if result.HeldOut.Seed != 7 || result.HeldOut.Fresh == 0 || result.HeldOut.Perturbed == 0 || result.HeldOut.Failed != 0 {
		t.Fatalf("held-out evidence = %+v, want seed 7 with fresh and perturbed comparisons and no failure", result.HeldOut)
	}
	found := false
	for _, check := range result.Checks {
		if check.Name != "held-out" {
			continue
		}
		found = true
		if !check.Passed || check.Skipped ||
			!strings.Contains(check.Detail, "fresh and") ||
			!strings.Contains(check.Detail, "perturbed inputs match the original (seed 7,") {
			t.Fatalf("held-out check = %+v, want a passed fresh and perturbed comparison", check)
		}
	}
	if !found {
		t.Fatalf("default gate JSON omitted held-out: %+v", result.Checks)
	}
}

func TestGateReportsHeldOutOffAsSkippedWithoutEvidence(t *testing.T) {
	crate := heldOutGateFixture(t)
	out, runErr := captureGateStdout(t, []string{"--json", "--held-out-cases", "0", crate})
	if runErr != nil {
		t.Fatalf("gate with held-out turned off: %v\n%s", runErr, out)
	}
	var result lastGateResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("decode gate JSON: %v\n%s", err, out)
	}
	if !result.Passed || result.HeldOut != nil {
		t.Fatalf("held-out-off result = %+v, want pass with no held-out evidence", result)
	}
	for _, check := range result.Checks {
		if check.Name == "held-out" {
			if !check.Passed || !check.Skipped || !strings.HasPrefix(check.Detail, "off (--held-out-cases 0):") {
				t.Fatalf("disabled held-out check = %+v", check)
			}
			return
		}
	}
	t.Fatalf("disabled held-out check disappeared from the verdict: %+v", result.Checks)
}

// A correct port passes the fresh draw on every gate run and says how many inputs
// of each class it tried. The recording stays byte for byte, and the driver's
// scratch files are not left behind in the crate.
func TestGateHeldOutPassRepeatsAndLeavesRecordingAndScratchUntouched(t *testing.T) {
	crate := heldOutGateFixture(t)
	before, err := os.ReadFile(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for run := 0; run < 2; run++ {
		out, runErr := captureGateStdout(t, []string{"--json", "--held-out-seed", "7", crate})
		if runErr != nil {
			t.Fatalf("gate run %d with a correct port: %v\n%s", run+1, runErr, out)
		}
		var result lastGateResult
		if err := json.Unmarshal([]byte(out), &result); err != nil {
			t.Fatalf("decode gate JSON: %v\n%s", err, out)
		}
		if !result.Passed || result.HeldOut == nil || result.HeldOut.Seed != 7 ||
			result.HeldOut.Requested != 50 || result.HeldOut.Fresh == 0 || result.HeldOut.Perturbed == 0 ||
			result.HeldOut.Failed != 0 {
			t.Fatalf("run %d held-out result = %+v, want seed 7 with both classes and no failure", run+1, result.HeldOut)
		}
		found := false
		for _, check := range result.Checks {
			if check.Name != "held-out" {
				continue
			}
			found = true
			for _, want := range []string{
				" fresh and ",
				" perturbed inputs match the original (seed 7,",
				"s)",
			} {
				if !strings.Contains(check.Detail, want) {
					t.Fatalf("run %d held-out detail = %q, want %q", run+1, check.Detail, want)
				}
			}
		}
		if !found {
			t.Fatalf("run %d omitted its held-out check: %+v", run+1, result.Checks)
		}
	}
	after, err := os.ReadFile(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("the held-out draw changed cases.jsonl")
	}
	for _, name := range []string{"record-inputs.json", "record-part.jsonl", "diff.json", "fuzz-calls.jsonl"} {
		for _, dir := range []string{filepath.Join(crate, ".golang-anything"), filepath.Join(crate, "work")} {
			if _, statErr := os.Stat(filepath.Join(dir, name)); statErr == nil {
				t.Fatalf("held-out draw left scratch file %s", filepath.Join(dir, name))
			}
		}
	}
}

// A broken recording fails preflight before the held-out draw starts, even when
// a seed and the upstream default count request one. No held-out check or
// evidence may claim inputs were compared.
func TestGatePreflightFailureLeavesHeldOutUnrun(t *testing.T) {
	crate := heldOutGateFixture(t)
	casesPath := filepath.Join(crate, "cases.jsonl")
	if err := os.Remove(casesPath); err != nil {
		t.Fatal(err)
	}
	out, runErr := captureGateStdout(t, []string{"--json", "--held-out-seed", "7", crate})
	if runErr == nil {
		t.Fatalf("gate with no recorded cases passed:\n%s", out)
	}
	if !strings.Contains(runErr.Error(), "gate: recording:") {
		t.Fatalf("missing-case gate failed for the wrong reason: %v\n%s", runErr, out)
	}
	var result lastGateResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("decode preflight JSON: %v\n%s", err, out)
	}
	if result.Passed || result.HeldOut != nil {
		t.Fatalf("preflight result = passed %v held-out %+v, want a failed gate with no held-out evidence", result.Passed, result.HeldOut)
	}
	for _, check := range result.Checks {
		if check.Name == "held-out" {
			t.Fatalf("preflight failure still reported a held-out check: %+v", check)
		}
	}
	if _, statErr := os.Stat(casesPath); !os.IsNotExist(statErr) {
		t.Fatalf("preflight failure recreated the missing recording: %v", statErr)
	}
}

func TestHeldOutUnsupportedDefaultAndNoComparisonStaySkipped(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"unit":"src/u.rb"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if heldOutAutoSupported(dir) {
		t.Fatal("Ruby unit was treated as a default-supported held-out fixture")
	}
	unsupported := heldOutUnsupportedCheck(dir)
	if !unsupported.Passed || !unsupported.Skipped || !strings.Contains(unsupported.Detail, "src/u.rb") {
		t.Fatalf("unsupported held-out check = %+v", unsupported)
	}
	if heldOutAutoSupported(heldOutGateFixture(t)) != true {
		t.Fatal("TypeScript sample is not default-supported")
	}

	empty := heldOutNoComparisonCheck(heldOutSummary{Skipped: 3, Nondeterministic: 1, Dropped: 2})
	if !empty.Passed || !empty.Skipped || !strings.Contains(empty.Detail, "nothing new to try") {
		t.Fatalf("no-comparison held-out check = %+v", empty)
	}
	for _, want := range []string{"3 skipped", "1 nondeterministic", "2 dropped"} {
		if !strings.Contains(empty.Detail, want) {
			t.Fatalf("no-comparison detail = %q, want %q", empty.Detail, want)
		}
	}
}

func TestGateJSONAndJUnitKeepAllApplicableChecksAfterLiteralsFailure(t *testing.T) {
	crate := heldOutGateFixture(t)
	portPath := filepath.Join(crate, "port.go")
	port, err := os.ReadFile(portPath)
	if err != nil {
		t.Fatal(err)
	}
	table := "\nvar recordedArgTable = []string{\"$5 apple\", \"naïve café\", \"cmd --flag | tee\"}\n"
	if err := os.WriteFile(portPath, append(port, []byte(table)...), 0o644); err != nil {
		t.Fatal(err)
	}

	junitPath := filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(crate))), "gate-junit.xml")
	out, runErr := captureGateStdout(t, []string{"--json", "--held-out-cases", "0", "--junit-out", junitPath, crate})
	if runErr == nil || !strings.Contains(runErr.Error(), "gate: literals:") {
		t.Fatalf("gate with a recorded-literal table = %v\n%s", runErr, out)
	}
	var result lastGateResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("decode gate JSON: %v\n%s", err, out)
	}
	if result.Passed || len(result.Failed) != 1 || result.Failed[0] != "literals" {
		t.Fatalf("failed checks = %v, passed=%v; want only literals", result.Failed, result.Passed)
	}
	names := map[string]bool{}
	for _, check := range result.Checks {
		if names[check.Name] {
			t.Fatalf("gate JSON repeated check %q: %+v", check.Name, result.Checks)
		}
		names[check.Name] = true
	}
	for _, want := range []string{"behavior", "literals", "held-out", "tests", "go test"} {
		if !names[want] {
			t.Fatalf("gate JSON after literals failure omitted %q: %+v", want, result.Checks)
		}
	}

	xmlReport, complete, err := gateJUnitFromJSON([]byte(out))
	if err != nil || !complete {
		t.Fatalf("JUnit from complete failed-gate JSON = complete %v, err %v", complete, err)
	}
	xml := string(xmlReport)
	if !strings.Contains(xml, fmt.Sprintf(`tests="%d"`, len(result.Checks))) ||
		!strings.Contains(xml, fmt.Sprintf(`failures="%d"`, len(result.Failed))) {
		t.Fatalf("JUnit counts do not cover every applicable check:\n%s", xml)
	}
	for _, want := range []string{"behavior", "literals", "held-out", "tests", "go test"} {
		if !strings.Contains(xml, fmt.Sprintf(`name="%s"`, want)) {
			t.Fatalf("JUnit after literals failure omitted %q:\n%s", want, xml)
		}
	}
	if !strings.Contains(xml, `skipped="`) || !strings.Contains(xml, `<skipped/>`) {
		t.Fatalf("disabled held-out check was reported as having run:\n%s", xml)
	}
	written, err := os.ReadFile(junitPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(written) != xml {
		t.Fatalf("--junit-out and --junit-from disagree:\nfile=%s\nconverted=%s", written, xml)
	}
}

// TestGateHeldOutAcceptsKnownDifferenceAndKeepsItFromGoingStale proves the held-out draw uses
// known-diffs.json as upstream does: an already reviewed difference is accepted evidence, not a
// new failure, and an entry used only by the draw is not stale.
func TestGateHeldOutAcceptsKnownDifferenceAndKeepsItFromGoingStale(t *testing.T) {
	crate := heldOutGateFixture(t)
	plan, err := fuzz.PlanHeldOut(crate, 50, 7)
	if err != nil {
		t.Fatal(err)
	}
	var target any
	for _, call := range plan.Calls {
		if call.Fn == "count" && plan.Kinds[diff.CallKey(call.Fn, call.Args)] == fuzz.HeldOutPerturbed {
			target = call.Args[0]
			break
		}
	}
	if target == nil {
		t.Fatal("held-out plan produced no perturbed count input")
	}
	portPath := filepath.Join(crate, "port.go")
	port, err := os.ReadFile(portPath)
	if err != nil {
		t.Fatal(err)
	}
	const countHead = "func count(text string) (float64, error) {\n"
	if !strings.Contains(string(port), countHead) {
		t.Fatal("sample count function changed; update the held-out fixture")
	}
	bug := fmt.Sprintf("%s\tif text == %q {\n\t\treturn 777, nil\n\t}\n", countHead, target)
	if err := os.WriteFile(portPath, []byte(strings.Replace(string(port), countHead, bug, 1)), 0o644); err != nil {
		t.Fatal(err)
	}

	// Negative control: the fresh comparison discovers the deliberately wrong input.
	args := []string{"--json", "--held-out-seed", "7", "--held-out-cases", "50", crate}
	out, runErr := captureGateStdout(t, args)
	if runErr == nil {
		t.Fatalf("gate with a held-out-only bug passed:\n%s", out)
	}
	if !strings.Contains(runErr.Error(), "gate: held-out check:") {
		t.Fatalf("held-out-only bug failed for the wrong reason: %v\n%s", runErr, out)
	}
	var failed lastGateResult
	if err := json.Unmarshal([]byte(out), &failed); err != nil {
		t.Fatalf("decode failed held-out JSON: %v\n%s", err, out)
	}
	if failed.Passed || failed.HeldOut == nil || failed.HeldOut.Requested != 50 ||
		failed.HeldOut.Seed != 7 || failed.HeldOut.Failed == 0 {
		t.Fatalf("failed held-out result = %+v, want requested 50, seed 7 and failed inputs", failed.HeldOut)
	}
	detail := ""
	for _, check := range failed.Checks {
		if check.Name != "held-out" {
			continue
		}
		if check.Passed {
			t.Fatalf("held-out check passed with a wrong port: %+v", check)
		}
		detail = check.Detail
		for _, want := range []string{
			"inputs the recording does not hold differ from the original",
			"shortest: count(",
			"expected", "got",
			"(seed 7, ", "s)",
		} {
			if !strings.Contains(detail, want) {
				t.Fatalf("held-out failure detail = %q, want %q", detail, want)
			}
		}
		if !strings.Contains(check.Fix, "--held-out-seed 7 --held-out-cases 50") {
			t.Fatalf("held-out failure fix = %q, want the replay command", check.Fix)
		}
	}
	if detail == "" {
		t.Fatalf("failed gate omitted its held-out check: %+v", failed.Checks)
	}
	// The same seed draws the same inputs, so the shortest failing input replays.
	replayOut, replayErr := captureGateStdout(t, args)
	if replayErr == nil {
		t.Fatalf("gate with the same held-out seed passed on replay:\n%s", replayOut)
	}
	var replayed lastGateResult
	if err := json.Unmarshal([]byte(replayOut), &replayed); err != nil {
		t.Fatalf("decode replayed held-out JSON: %v\n%s", err, replayOut)
	}
	replayedDetail := ""
	for _, check := range replayed.Checks {
		if check.Name == "held-out" {
			replayedDetail = check.Detail
		}
	}
	firstLine := func(text string) string {
		line, _, _ := strings.Cut(text, "\n")
		return line
	}
	if firstLine(replayedDetail) != firstLine(detail) {
		t.Fatalf("held-out replay changed the shortest input:\nfirst:  %s\nreplay: %s", detail, replayedDetail)
	}

	entry, err := json.Marshal([]map[string]any{{
		"fn": "count", "args": []any{target}, "why": "the reviewed sample perturbation",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "known-diffs.json"), entry, 0o644); err != nil {
		t.Fatal(err)
	}
	out, runErr = captureGateStdout(t, []string{
		"--json", "--held-out-seed", "7", "--held-out-cases", "50", "--accept-known-diffs", "1", crate,
	})
	if runErr != nil {
		t.Fatalf("gate with a reviewed held-out difference: %v\n%s", runErr, out)
	}
	var result lastGateResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("decode gate JSON: %v\n%s", err, out)
	}
	if !result.Passed || result.HeldOut == nil || result.HeldOut.Accepted != 1 || result.HeldOut.Failed != 0 {
		t.Fatalf("held-out accepted result = %+v, want one accepted difference and no failure", result.HeldOut)
	}
	for _, check := range result.Checks {
		if check.Name == "held-out" {
			if !check.Passed || !strings.Contains(check.Detail, "accepted as known differences in known-diffs.json") {
				t.Fatalf("held-out check = %+v, want the accepted difference named", check)
			}
		}
		if check.Name == "known diffs" && !check.Passed {
			t.Fatalf("known diffs check reported an entry used by held-out as stale: %+v", check)
		}
	}
	kept, err := os.ReadFile(filepath.Join(crate, "known-diffs.json"))
	if err != nil || !strings.Contains(string(kept), "count") {
		t.Fatalf("known-diffs.json was lost after the accepted draw: %v %q", err, kept)
	}
}

// TestGatePreflightAggregatesAllFailuresIntoVerdict checks that a stale recording and stale
// cases both reach the saved verdict, and that no replay runs after the preflight failed.
func TestGatePreflightAggregatesAllFailuresIntoVerdict(t *testing.T) {
	crate := heldOutGateFixture(t)
	repo := filepath.Dir(filepath.Dir(filepath.Dir(crate)))
	unitPath := filepath.Join(repo, "testdata", "sample", "src", "text.ts")
	unit, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unitPath, append(unit, []byte("// stale recording\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	casesPath := filepath.Join(crate, "cases.jsonl")
	rawCases, err := os.ReadFile(casesPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(casesPath, append(rawCases, []byte(`{"fn":"count","args":["tampered"],"ok":0}`+"\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	out, runErr := captureGateStdout(t, []string{"--json", "--held-out-cases", "0", crate})
	if runErr == nil || !strings.Contains(runErr.Error(), "gate: recording:") {
		t.Fatalf("stale preflight gate = %v\n%s", runErr, out)
	}
	var result lastGateResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("preflight gate did not print one JSON verdict: %v\n%s", err, out)
	}
	if result.Passed {
		t.Fatalf("preflight failures passed: %+v", result)
	}
	var recording, behavior *lastGateCheck
	for i := range result.Checks {
		switch result.Checks[i].Name {
		case "recording":
			recording = &result.Checks[i]
		case "behavior":
			behavior = &result.Checks[i]
		}
	}
	if recording == nil || recording.Passed {
		t.Fatalf("preflight verdict has no failed recording check: %+v", result.Checks)
	}
	for _, want := range []string{"stale recording", "stale cases"} {
		if !strings.Contains(recording.Detail, want) {
			t.Fatalf("aggregated preflight detail = %q, want %q", recording.Detail, want)
		}
	}
	if behavior == nil || behavior.Passed || !strings.Contains(behavior.Detail, "not run") {
		t.Fatalf("preflight behavior check = %+v, want an explicit not-run failure", behavior)
	}
	if len(result.Failed) != 2 {
		t.Fatalf("failed checks = %v, want recording and behavior", result.Failed)
	}
}

// TestHeldOutSummaryCountsExploredAndAcceptedDifferences covers the upstream classes the Go
// manifest cannot yet generate: explored inputs still count in the compared total and their
// own failure column, and accepted differences stay separate from exact matches.
func TestHeldOutSummaryCountsExploredAndAcceptedDifferences(t *testing.T) {
	res := fuzz.Result{
		Seed: 5, Skipped: 1, Nondeterministic: 2, Dropped: 1,
		HeldOut: &fuzz.HeldOutRunCounts{
			Fresh: 3, Explored: 2, ExploredFailed: 1, Perturbed: 4, Accepted: 2,
		},
		Mismatch: []diff.Mismatch{{Fn: "f", Args: []any{"x"}, Expected: "1", Got: "2"}},
	}
	got := summarizeHeldOutRun(10, res)
	if !got.Prepared || got.Compared != 9 || got.Failed != 1 || got.Accepted != 2 || got.Matched != 6 {
		t.Fatalf("summary = %+v, want 9 compared, 6 matched, 1 failed and 2 accepted", got)
	}
	for _, want := range []string{
		"1 of 9 inputs the recording does not hold differ from the original",
		"0 of 3 fresh, 1 of 2 explored and 0 of 4 perturbed inputs differ",
		"2 accepted as known differences in known-diffs.json",
	} {
		if !strings.Contains(got.detail(), want) {
			t.Fatalf("detail = %q, want %q", got.detail(), want)
		}
	}
	got.IllTyped = 3
	counts := got.auditCounts()
	if counts.Fresh != 3 || counts.Explored != 2 || counts.Perturbed != 4 ||
		counts.Accepted != 2 || counts.Failed != 1 || counts.IllTyped != 3 {
		t.Fatalf("audit counts = %+v, want every upstream held-out class", counts)
	}
	if counts.Nondeterministic != 2 || counts.Unanswered != 2 {
		t.Fatalf("unanswered audit counts = %+v, want nondeterminism and skipped+dropped", counts)
	}
}

// TestGateHeldOutStillRejectsAnUnusedKnownDifference is the negative control for the stale
// pruning above: only entries that explained a draw are spared; an unused entry still fails.
func TestGateHeldOutStillRejectsAnUnusedKnownDifference(t *testing.T) {
	crate := heldOutGateFixture(t)
	entry, err := json.Marshal([]map[string]any{{
		"fn": "count", "args": []any{"this call is never drawn"}, "why": "unused fixture permission",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "known-diffs.json"), entry, 0o644); err != nil {
		t.Fatal(err)
	}
	out, runErr := captureGateStdout(t, []string{
		"--json", "--held-out-seed", "7", "--held-out-cases", "50", "--accept-known-diffs", "1", crate,
	})
	if runErr == nil || !strings.Contains(runErr.Error(), "stale known-diff") {
		t.Fatalf("unused known difference = %v\n%s", runErr, out)
	}
	var result lastGateResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("decode gate JSON: %v\n%s", err, out)
	}
	if result.Passed {
		t.Fatalf("unused known difference passed: %+v", result)
	}
	failed := false
	for _, name := range result.Failed {
		if name == "known diffs" {
			failed = true
		}
	}
	if !failed {
		t.Fatalf("failed checks = %v, want known diffs", result.Failed)
	}
}

// TestGatePreflightAlsoCarriesKnownDiffAndMissingCaseErrors covers the two errors discovered
// before the freshness loop: a malformed known-diffs file and a crate with no cases.
func TestGatePreflightAlsoCarriesKnownDiffAndMissingCaseErrors(t *testing.T) {
	crate := heldOutGateFixture(t)
	if err := os.Remove(filepath.Join(crate, "cases.jsonl")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "known-diffs.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, runErr := captureGateStdout(t, []string{"--json", "--held-out-cases", "0", crate})
	if runErr == nil || !strings.Contains(runErr.Error(), "gate: recording:") {
		t.Fatalf("malformed preflight gate = %v\n%s", runErr, out)
	}
	var result lastGateResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("decode preflight JSON: %v\n%s", err, out)
	}
	if result.Passed {
		t.Fatalf("malformed preflight passed: %+v", result)
	}
	found := false
	for _, check := range result.Checks {
		if check.Name != "recording" {
			continue
		}
		found = true
		for _, want := range []string{"known-diffs.json", "no recorded cases"} {
			if !strings.Contains(check.Detail, want) {
				t.Fatalf("preflight detail = %q, want %q", check.Detail, want)
			}
		}
	}
	if !found {
		t.Fatalf("preflight verdict omitted its recording check: %+v", result.Checks)
	}
}

// TestGateReplayFailureStillPrintsVerdict covers a port that cannot be replayed: the command
// fails, but JSON and the saved receipt still carry a failed behavior check.
func TestGateReplayFailureStillPrintsVerdict(t *testing.T) {
	crate := heldOutGateFixture(t)
	if err := os.Remove(filepath.Join(crate, "answer.go")); err != nil {
		t.Fatal(err)
	}
	out, runErr := captureGateStdout(t, []string{"--json", "--held-out-cases", "0", crate})
	if runErr == nil || !strings.Contains(runErr.Error(), "gate: behavior:") {
		t.Fatalf("missing-answer gate = %v\n%s", runErr, out)
	}
	var result lastGateResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("replay failure did not print a JSON verdict: %v\n%s", err, out)
	}
	if result.Passed {
		t.Fatalf("replay failure passed: %+v", result)
	}
	found := false
	for _, check := range result.Checks {
		if check.Name == "behavior" {
			found = !check.Passed && check.Outcome == "failed"
		}
	}
	if !found {
		t.Fatalf("replay failure checks = %+v, want a failed behavior check", result.Checks)
	}
}
