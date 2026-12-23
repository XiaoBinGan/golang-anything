package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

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
