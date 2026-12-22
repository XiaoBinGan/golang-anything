package main

import (
	"strings"
	"testing"
)

func TestAcceptedDiffsNeedsNothingWhenThereAreNoEntries(t *testing.T) {
	if got := checkAcceptedDiffs("crate", 0, 0, 10, 0); got != nil {
		t.Fatalf("an empty known-diffs file produced a check: %+v", got)
	}
}

func TestAcceptedDiffsOverAShareNeedsTheOwnerToNameIt(t *testing.T) {
	got := checkAcceptedDiffs("testdata/sample/port-rs", 2, 2, 10, 0)
	if got == nil {
		t.Fatal("two entries produced no check")
	}
	if got.Passed {
		t.Fatalf("2 of 10 accepted cases passed without an explicit count: %+v", got)
	}
	if !strings.Contains(got.Detail, "2 of 10 recorded cases (20%)") ||
		!strings.Contains(got.Detail, "more than a tenth") {
		t.Fatalf("detail = %q, want the share finding", got.Detail)
	}
	if !strings.Contains(got.OwnerOptions, "golang-anything gate testdata/sample/port-rs --accept-known-diffs 2") {
		t.Fatalf("owner options = %q, want the exact gate command", got.OwnerOptions)
	}
	if line := got.failureLine(); !strings.Contains(line, "--accept-known-diffs 2") {
		t.Fatalf("failure line = %q, want the owner command", line)
	}

	named := checkAcceptedDiffs("testdata/sample/port-rs", 2, 2, 10, 2)
	if named == nil || !named.Passed {
		t.Fatalf("the named count should clear the share check: %+v", named)
	}
	if got, want := named.Detail, "2 of 10 cases accepted as known differences, 2 entries in known-diffs.json; 2 named by --accept-known-diffs"; got != want {
		t.Fatalf("detail = %q, want %q", got, want)
	}
}

func TestAcceptedDiffsWithinAShareStillReportsTheAcceptedCases(t *testing.T) {
	got := checkAcceptedDiffs("crate", 1, 1, 100, 0)
	if got == nil || !got.Passed {
		t.Fatalf("one accepted case in a hundred should pass: %+v", got)
	}
	if got, want := got.Detail, "1 of 100 cases accepted as a known difference, 1 entry in known-diffs.json"; got != want {
		t.Fatalf("detail = %q, want %q", got, want)
	}
	if got.OwnerOptions != "" {
		t.Fatalf("a passing check offered a command: %q", got.OwnerOptions)
	}
}

func TestAcceptedDiffsNamesTheLargerCountWhenTheFlagIsTooSmall(t *testing.T) {
	got := checkAcceptedDiffs("crate", 1, 20, 100, 1)
	if got == nil || got.Passed {
		t.Fatalf("20 of 100 cases accepted with one named should fail: %+v", got)
	}
	if !strings.Contains(got.Detail, "20 of 100 recorded cases (20%)") {
		t.Fatalf("detail = %q, want the accepted share", got.Detail)
	}
	if !strings.Contains(got.OwnerOptions, "--accept-known-diffs 20") ||
		strings.Contains(got.OwnerOptions, "--accept-known-diffs 1") {
		t.Fatalf("owner options = %q, want the count that clears the check", got.OwnerOptions)
	}
	named := checkAcceptedDiffs("crate", 1, 20, 100, 20)
	if named == nil || !named.Passed {
		t.Fatalf("naming all 20 accepted cases should pass: %+v", named)
	}
}

func TestAcceptedDiffsShellQuotesTheCratePath(t *testing.T) {
	got := checkAcceptedDiffs("my crate", 2, 2, 10, 0)
	if got == nil || got.Passed {
		t.Fatalf("want a failed check, got %+v", got)
	}
	want := "golang-anything gate 'my crate' --accept-known-diffs 2"
	if !strings.Contains(got.OwnerOptions, want) {
		t.Fatalf("owner options = %q, want quoted command %q", got.OwnerOptions, want)
	}
}

func TestGateRejectsANegativeAcceptedDiffCount(t *testing.T) {
	if err := runDiff([]string{"--accept-known-diffs", "-1", "crate"}, true); err == nil ||
		!strings.Contains(err.Error(), "needs a count of 0 or more") {
		t.Fatalf("negative accepted-diff count error = %v", err)
	}
	// The flag is gate-only; diff rejects it explicitly instead of silently accepting it.
	if err := runDiff([]string{"--accept-known-diffs", "1", "crate"}, false); err == nil ||
		!strings.Contains(err.Error(), "diff does not support --accept-known-diffs") {
		t.Fatalf("diff accepted-diff flag error = %v", err)
	}
}
