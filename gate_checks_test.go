package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/diff"
	"github.com/XiaoBinGan/golang-anything/internal/knownfailures"
)

func copyFixtureTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			if info.Name() == ".golang-anything" || info.Name() == "work" {
				return filepath.SkipDir
			}
			return os.MkdirAll(target, info.Mode().Perm())
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, raw, info.Mode().Perm())
	})
	if err != nil {
		t.Fatal(err)
	}
}

func writeKnownFailuresTestFile(t *testing.T, dir string, ids ...string) {
	t.Helper()
	var body strings.Builder
	for _, id := range ids {
		body.WriteString(id)
		body.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(dir, knownfailures.File), []byte(body.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeKnownDiffTestFile(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "known-diffs.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func knownDiffTestIDs(t *testing.T, dir string) []string {
	t.Helper()
	ids, err := loadKnownDiffIDs(dir)
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

func TestAcceptedDiffsNeedsNothingWhenThereAreNoEntries(t *testing.T) {
	if got := checkAcceptedDiffs(t.TempDir(), nil, 0, 10, 0); got != nil {
		t.Fatalf("an empty known-diffs file produced a check: %+v", got)
	}
}

func TestAcceptedDiffsOverAShareNeedsTheOwnerToNameIt(t *testing.T) {
	dir := t.TempDir()
	writeKnownDiffTestFile(t, dir, `[{"fn":"f","args":[1],"why":"one"},{"fn":"f","args":[2],"why":"two"}]`)
	ids := knownDiffTestIDs(t, dir)
	got := checkAcceptedDiffs(dir, ids, 2, 10, 0)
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
	if !strings.Contains(got.OwnerOptions, "golang-anything gate "+dir+" --accept-known-diffs 2") {
		t.Fatalf("owner options = %q, want the exact gate command", got.OwnerOptions)
	}
	if line := got.failureLine(); !strings.Contains(line, "--accept-known-diffs 2") {
		t.Fatalf("failure line = %q, want the owner command", line)
	}

	named := checkAcceptedDiffs(dir, ids, 2, 10, 2)
	if named == nil || !named.Passed {
		t.Fatalf("the named count should clear both review rules: %+v", named)
	}
	if got, want := named.Detail, "2 of 10 cases accepted as known differences, 2 entries in known-diffs.json; 2 named by --accept-known-diffs"; got != want {
		t.Fatalf("detail = %q, want %q", got, want)
	}
}

func TestAcceptedDiffsWithoutABaselineNeedsReviewEvenWithinAShare(t *testing.T) {
	dir := t.TempDir()
	writeKnownDiffTestFile(t, dir, `[{"fn":"f","args":[],"why":"empty call"}]`)
	ids := knownDiffTestIDs(t, dir)
	got := checkAcceptedDiffs(dir, ids, 1, 100, 0)
	if got == nil || got.Passed {
		t.Fatalf("an unreviewed entry should fail even when one case in a hundred differs: %+v", got)
	}
	if got.Added != 1 || !strings.Contains(got.Detail, "1 entry was added to known-diffs.json") ||
		!strings.Contains(got.Detail, "there is no baseline, so every entry counts") {
		t.Fatalf("review = %+v, want the new-entry finding", got)
	}
	if !strings.Contains(got.OwnerOptions, "--accept-known-diffs 1") {
		t.Fatalf("owner options = %q, want the count that reviews the new entry", got.OwnerOptions)
	}

	named := checkAcceptedDiffs(dir, ids, 1, 100, 1)
	if named == nil || !named.Passed {
		t.Fatalf("naming the added entry should clear the review: %+v", named)
	}
	if got, want := named.Detail, "1 of 100 cases accepted as a known difference, 1 entry in known-diffs.json; 1 named by --accept-known-diffs"; got != want {
		t.Fatalf("detail = %q, want %q", got, want)
	}
}

func TestAcceptedDiffsWithinAShareStillReportsTheAcceptedCasesAfterReview(t *testing.T) {
	dir := t.TempDir()
	writeKnownDiffTestFile(t, dir, `[{"fn":"f","args":[],"why":"reviewed"}]`)
	ids := knownDiffTestIDs(t, dir)
	if err := saveKnownDiffBaseline(dir, ids, 0); err != nil {
		t.Fatal(err)
	}
	got := checkAcceptedDiffs(dir, ids, 1, 100, 0)
	if got == nil || !got.Passed {
		t.Fatalf("one reviewed accepted case in a hundred should pass: %+v", got)
	}
	if got, want := got.Detail, "1 of 100 cases accepted as a known difference, 1 entry in known-diffs.json"; got != want {
		t.Fatalf("detail = %q, want %q", got, want)
	}
	if got.OwnerOptions != "" {
		t.Fatalf("a passing check offered a command: %q", got.OwnerOptions)
	}
}

func TestAcceptedDiffsNamesTheLargerCountWhenTheFlagIsTooSmall(t *testing.T) {
	dir := t.TempDir()
	writeKnownDiffTestFile(t, dir, `[{"fn":"f","args":[1],"why":"reviewed"}]`)
	ids := knownDiffTestIDs(t, dir)
	if err := saveKnownDiffBaseline(dir, ids, 0); err != nil {
		t.Fatal(err)
	}
	got := checkAcceptedDiffs(dir, ids, 20, 100, 1)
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
	named := checkAcceptedDiffs(dir, ids, 20, 100, 20)
	if named == nil || !named.Passed {
		t.Fatalf("naming all 20 accepted cases should pass: %+v", named)
	}
}

func TestAcceptedDiffsShellQuotesTheCratePath(t *testing.T) {
	got := checkAcceptedDiffs("my crate", []string{"permission"}, 2, 10, 0)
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

func TestKnownDiffIdentityIgnoresReasonAndOrderingButNotCalls(t *testing.T) {
	dir := t.TempDir()
	writeKnownDiffTestFile(t, dir, `[
		{"fn":"f","args":[1,{"b":2,"a":3}],"why":"first reason"},
		{"fn":"f","args":[2],"why":"second"}
	]`)
	before := knownDiffTestIDs(t, dir)
	writeKnownDiffTestFile(t, dir, `[
		{"why":"edited reason","args":[2],"fn":"f"},
		{"args":[1,{"a":3,"b":2}],"why":"another reason","fn":"f"}
	]`)
	if after := knownDiffTestIDs(t, dir); !reflect.DeepEqual(after, before) {
		t.Fatalf("ordering or reason edit changed permissions:\nbefore %v\nafter  %v", before, after)
	}
	writeKnownDiffTestFile(t, dir, `[
		{"fn":"f","args":[1,{"b":2,"a":3}],"why":"first reason"},
		{"fn":"f","args":[9],"why":"second"}
	]`)
	after := knownDiffTestIDs(t, dir)
	if reflect.DeepEqual(after, before) {
		t.Fatalf("changing an argument kept the same permission IDs: %v", after)
	}
	seen := map[string]bool{}
	for _, id := range before {
		seen[id] = true
	}
	shared := 0
	for _, id := range after {
		if seen[id] {
			shared++
		}
	}
	if shared != 1 {
		t.Fatalf("only the changed call should get a new identity: before %v, after %v", before, after)
	}
}

func TestKnownDiffsAddedConsumesReviewedIdentitiesOnce(t *testing.T) {
	ids := []string{"a", "b", "b", "c"}
	if got := knownDiffsAdded(ids, nil); got != 4 {
		t.Fatalf("no baseline added = %d, want every entry (4)", got)
	}
	if got := knownDiffsAdded(ids, &knownDiffBaseline{}); got != 4 {
		t.Fatalf("count-only baseline added = %d, want every entry (4)", got)
	}
	reviewed := []string{"a", "b"}
	if got := knownDiffsAdded(ids, &knownDiffBaseline{KnownDiffIDs: &reviewed}); got != 2 {
		t.Fatalf("added = %d, want the second b and c (2)", got)
	}
	all := []string{"a", "b", "b", "c"}
	if got := knownDiffsAdded(ids, &knownDiffBaseline{KnownDiffIDs: &all}); got != 0 {
		t.Fatalf("identical multiset added = %d, want 0", got)
	}
}

func TestAcceptedDiffsReplacementNeedsReviewEvenAtTheSameCount(t *testing.T) {
	dir := t.TempDir()
	writeKnownDiffTestFile(t, dir, `[
		{"fn":"f","args":[1],"why":"reviewed"},
		{"fn":"f","args":[2],"why":"reviewed"}
	]`)
	ids := knownDiffTestIDs(t, dir)
	if err := saveKnownDiffBaseline(dir, ids, 2); err != nil {
		t.Fatal(err)
	}
	// Deleting one reviewed call and adding another keeps the list at two entries. The shared
	// identity is reviewed; the replacement still needs its own decision.
	writeKnownDiffTestFile(t, dir, `[
		{"fn":"f","args":[1],"why":"reviewed"},
		{"fn":"f","args":[3],"why":"replacement"}
	]`)
	replaced := knownDiffTestIDs(t, dir)
	got := checkAcceptedDiffs(dir, replaced, 2, 200, 0)
	if got == nil || got.Passed || got.Added != 1 {
		t.Fatalf("same-count replacement review = %+v, want one added identity", got)
	}
	if !strings.Contains(got.Detail, "1 entry was added") || !strings.Contains(got.OwnerOptions, "--accept-known-diffs 1") {
		t.Fatalf("replacement finding = %+v, want a one-entry review command", got)
	}
	if named := checkAcceptedDiffs(dir, replaced, 2, 200, 1); named == nil || !named.Passed {
		t.Fatalf("naming the one replacement should pass: %+v", named)
	}
}

func TestAcceptedDiffsReviewsALegacyCountOnlyBaselineOnce(t *testing.T) {
	dir := t.TempDir()
	writeKnownDiffTestFile(t, dir, `[{"fn":"f","args":[1],"why":"reviewed"}]`)
	count := 1
	raw, err := json.Marshal(knownDiffBaseline{KnownDiffs: &count})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".golang-anything"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(knownDiffBaselineFile)), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	got := checkAcceptedDiffs(dir, knownDiffTestIDs(t, dir), 1, 100, 0)
	if got == nil || got.Passed || got.Added != 1 {
		t.Fatalf("legacy baseline review = %+v, want every entry counted", got)
	}
	if !strings.Contains(got.Detail, "old baseline did not identify the entries") {
		t.Fatalf("detail = %q, want the legacy-baseline explanation", got.Detail)
	}
	if named := checkAcceptedDiffs(dir, knownDiffTestIDs(t, dir), 1, 100, 1); named == nil || !named.Passed {
		t.Fatalf("one explicitly reviewed entry should pass: %+v", named)
	}
}

func TestAcceptedDiffsBankedShareAllowsTheSameCountButNotGrowth(t *testing.T) {
	dir := t.TempDir()
	writeKnownDiffTestFile(t, dir, `[{"fn":"f","args":[1],"why":"reviewed"}]`)
	ids := knownDiffTestIDs(t, dir)
	if err := saveKnownDiffBaseline(dir, ids, 20); err != nil {
		t.Fatal(err)
	}
	// The previous owner accepted this share, so the same identities do not fail again.
	if got := checkAcceptedDiffs(dir, ids, 20, 100, 0); got == nil || !got.Passed {
		t.Fatalf("banked accepted share should pass unchanged: %+v", got)
	}
	// More accepted cases now need a new decision, not the old number.
	got := checkAcceptedDiffs(dir, ids, 21, 100, 0)
	if got == nil || got.Passed || !strings.Contains(got.OwnerOptions, "--accept-known-diffs 21") {
		t.Fatalf("larger accepted share = %+v, want a fresh count of 21", got)
	}
}

func TestAcceptedDiffsBothRulesNeedOneCommandWithTheLargerCount(t *testing.T) {
	dir := t.TempDir()
	writeKnownDiffTestFile(t, dir, `[{"fn":"f","args":[1],"why":"new"}]`)
	ids := knownDiffTestIDs(t, dir)
	got := checkAcceptedDiffs(dir, ids, 20, 100, 0)
	if got == nil || got.Passed || got.Added != 1 {
		t.Fatalf("both rules should fail: %+v", got)
	}
	if !strings.Contains(got.Detail, "1 entry was added") ||
		!strings.Contains(got.Detail, "20 of 100 recorded cases (20%)") {
		t.Fatalf("detail = %q, want both findings", got.Detail)
	}
	if !strings.Contains(got.OwnerOptions, "--accept-known-diffs 20") ||
		strings.Contains(got.OwnerOptions, "--accept-known-diffs 1") {
		t.Fatalf("owner options = %q, want the larger 20", got.OwnerOptions)
	}
	if one := checkAcceptedDiffs(dir, ids, 20, 100, 1); one == nil || one.Passed {
		t.Fatalf("one flag only clears the added-entry rule, not the share: %+v", one)
	}
	if twenty := checkAcceptedDiffs(dir, ids, 20, 100, 20); twenty == nil || !twenty.Passed {
		t.Fatalf("twenty clears both rules: %+v", twenty)
	}
}

func TestMalformedBaselineIsNoBaseline(t *testing.T) {
	dir := t.TempDir()
	writeKnownDiffTestFile(t, dir, `[{"fn":"f","args":[1],"why":"reviewed"}]`)
	if err := os.MkdirAll(filepath.Join(dir, ".golang-anything"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(knownDiffBaselineFile)), []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := checkAcceptedDiffs(dir, knownDiffTestIDs(t, dir), 1, 100, 0)
	if got == nil || got.Passed || got.Added != 1 || !strings.Contains(got.Detail, "no baseline") {
		t.Fatalf("malformed baseline review = %+v, want fail-closed new-entry finding", got)
	}
}

// TestGateReviewsKnownDiffsByIdentityEndToEnd copies the recorded sample crate and introduces
// exactly one accepted difference. The review must reject the new entry without a baseline,
// bank it only after an explicit gate pass, and reject a same-count replacement afterwards.
func TestGateReviewsKnownDiffsByIdentityEndToEnd(t *testing.T) {
	repo := t.TempDir()
	crate := filepath.Join(repo, "testdata", "sample", "port-rs")
	copyTree := func(src, dst string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		err := filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(src, path)
			if err != nil {
				return err
			}
			target := filepath.Join(dst, rel)
			if info.IsDir() {
				if info.Name() == ".golang-anything" || info.Name() == "work" {
					return filepath.SkipDir
				}
				return os.MkdirAll(target, info.Mode().Perm())
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			return os.WriteFile(target, raw, info.Mode().Perm())
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	copyTree(filepath.Join("testdata", "sample", "port-rs"), crate)
	copyTree(filepath.Join("testdata", "sample", "src", "text.ts"), filepath.Join(repo, "testdata", "sample", "src", "text.ts"))
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module github.com/XiaoBinGan/golang-anything\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	portPath := filepath.Join(crate, "port.go")
	port, err := os.ReadFile(portPath)
	if err != nil {
		t.Fatal(err)
	}
	portText := strings.Replace(string(port), "func count(text string) (float64, error) {\n",
		"func count(text string) (float64, error) {\n\tif text == \"a\" {\n\t\treturn 7, nil\n\t}\n", 1)
	if portText == string(port) {
		t.Fatal("sample count function changed; update the gate review fixture")
	}
	if err := os.WriteFile(portPath, []byte(portText), 0o644); err != nil {
		t.Fatal(err)
	}
	writeKnownDiffTestFile(t, crate, `[{"fn":"count","args":["a"],"why":"local review probe"}]`)

	if err := runDiff([]string{"--held-out-cases", "0", crate}, true); err == nil || !strings.Contains(err.Error(), "1 entry was added to known-diffs.json") {
		t.Fatalf("new accepted difference without a baseline: %v", err)
	}
	baselinePath := filepath.Join(crate, filepath.FromSlash(knownDiffBaselineFile))
	if _, err := os.Stat(baselinePath); !os.IsNotExist(err) {
		t.Fatalf("a failed review wrote a baseline: %v", err)
	}

	if err := runDiff([]string{"--held-out-cases", "0", "--accept-known-diffs", "1", crate}, true); err != nil {
		t.Fatalf("explicitly reviewed gate: %v", err)
	}
	baseline := readKnownDiffBaseline(crate)
	if baseline == nil || baseline.KnownDiffIDs == nil || len(*baseline.KnownDiffIDs) != 1 {
		t.Fatalf("passing gate baseline = %+v", baseline)
	}
	if err := runDiff([]string{"--held-out-cases", "0", crate}, true); err != nil {
		t.Fatalf("rerun with the reviewed baseline: %v", err)
	}

	// Replace the mismatch with another call while keeping one entry in the list. The new call
	// cannot inherit the old call's review even though the count and accepted share match.
	replacement := strings.Replace(portText, `if text == "a"`, `if text == "0"`, 1)
	if err := os.WriteFile(portPath, []byte(replacement), 0o644); err != nil {
		t.Fatal(err)
	}
	writeKnownDiffTestFile(t, crate, `[{"fn":"count","args":["0"],"why":"local review probe"}]`)
	if err := runDiff([]string{"--held-out-cases", "0", crate}, true); err == nil || !strings.Contains(err.Error(), "1 entry was added to known-diffs.json") {
		t.Fatalf("same-count replacement without a new review: %v", err)
	}
}

func TestSaveKnownDiffBaselineRoundTripsAndRejectsARunningEdit(t *testing.T) {
	dir := t.TempDir()
	writeKnownDiffTestFile(t, dir, `[{"fn":"f","args":[1],"why":"reviewed"},{"fn":"f","args":[2],"why":"reviewed"}]`)
	ids := knownDiffTestIDs(t, dir)
	if err := saveKnownDiffBaseline(dir, ids, 2); err != nil {
		t.Fatal(err)
	}
	baseline := readKnownDiffBaseline(dir)
	if baseline == nil || baseline.KnownDiffs == nil || *baseline.KnownDiffs != 2 ||
		baseline.KnownDiffIDs == nil || !reflect.DeepEqual(*baseline.KnownDiffIDs, ids) ||
		baseline.KnownDiffsAccepted == nil || *baseline.KnownDiffsAccepted != 2 {
		t.Fatalf("saved baseline = %+v (ids %v)", baseline, ids)
	}
	rawBefore, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(knownDiffBaselineFile)))
	if err != nil {
		t.Fatal(err)
	}
	writeKnownDiffTestFile(t, dir, `[{"fn":"f","args":[1],"why":"reviewed"},{"fn":"f","args":[3],"why":"changed"}]`)
	if err := saveKnownDiffBaseline(dir, ids, 2); err == nil || !strings.Contains(err.Error(), "changed while gate was running") {
		t.Fatalf("running edit error = %v, want changed while gate was running", err)
	}
	rawAfter, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(knownDiffBaselineFile)))
	if err != nil {
		t.Fatal(err)
	}
	if string(rawAfter) != string(rawBefore) {
		t.Fatalf("failed save changed the baseline:\nbefore %s\nafter  %s", rawBefore, rawAfter)
	}
}

func TestKnownFailuresWithoutBaselineNeedTheExactOwnerCount(t *testing.T) {
	dir := t.TempDir()
	ids := []string{
		"f 0000000000000001",
		"f 0000000000000002",
		"f 0000000000000003",
		"f 0000000000000004",
		"f 0000000000000005",
	}
	writeKnownFailuresTestFile(t, dir, ids...)
	got := checkKnownFailures(dir, ids, 5, 10, 0)
	if got == nil || got.Passed {
		t.Fatalf("listed failures without a baseline passed: %+v", got)
	}
	if !strings.Contains(got.Detail, "5 entries in known-failures.txt cannot be compared because there is no tests baseline") ||
		!strings.Contains(got.Detail, "fresh clone or CI") ||
		!strings.Contains(got.OwnerOptions, "--accept-known-failures 5") {
		t.Fatalf("review = %+v, want the missing-baseline finding and the count of 5", got)
	}
	if got.Fix != "fix the port so that these cases match, and remove their lines from known-failures.txt" {
		t.Fatalf("fix = %q, want the port-fix guidance", got.Fix)
	}
	if line := got.failureLine(); !strings.Contains(line, got.Fix) || !strings.Contains(line, got.OwnerOptions) {
		t.Fatalf("failure line = %q, want both the fix and the owner command", line)
	}
	for _, count := range []int{4, 6} {
		got := checkKnownFailures(dir, ids, 5, 10, count)
		if got == nil || got.Passed {
			t.Fatalf("inexact acceptance count %d passed without a baseline: %+v", count, got)
		}
		if !strings.Contains(got.OwnerOptions, "--accept-known-failures 5") {
			t.Fatalf("acceptance count %d offered %q, want the actual count 5", count, got.OwnerOptions)
		}
	}
	accepted := checkKnownFailures(dir, ids, 5, 10, 5)
	if accepted == nil || !accepted.Passed {
		t.Fatalf("naming all five listed failures should pass: %+v", accepted)
	}
	if accepted.Detail != "5 of 10 fail as listed in known-failures.txt; the list is the work left" {
		t.Fatalf("detail = %q", accepted.Detail)
	}
	wantNote := "5 entries in known-failures.txt accepted without a tests baseline (fresh clone or CI) with --accept-known-failures"
	if accepted.Note != wantNote {
		t.Fatalf("note = %q, want %q", accepted.Note, wantNote)
	}
}

func TestKnownFailuresAddedSinceBaselineNeedReview(t *testing.T) {
	dir := t.TempDir()
	ids := []string{
		"f 0000000000000001",
		"f 0000000000000002",
		"f 0000000000000003",
		"f 0000000000000004",
		"f 0000000000000005",
	}
	writeKnownFailuresTestFile(t, dir, ids[:3]...)
	if err := saveKnownDiffBaseline(dir, nil, 0); err != nil {
		t.Fatal(err)
	}
	writeKnownFailuresTestFile(t, dir, ids...)

	got := checkKnownFailures(dir, ids, 5, 10, 0)
	if got == nil || got.Passed || got.Added != 2 {
		t.Fatalf("two added entries without acceptance = %+v", got)
	}
	if !strings.Contains(got.Detail, "2 entries added to known-failures.txt since the last passing gate") ||
		!strings.Contains(got.OwnerOptions, "--accept-known-failures 2") {
		t.Fatalf("review = %+v, want the two-entry regression and command", got)
	}
	if one := checkKnownFailures(dir, ids, 5, 10, 1); one == nil || one.Passed ||
		!strings.Contains(one.OwnerOptions, "--accept-known-failures 2") {
		t.Fatalf("accepting one of two additions = %+v, want a failure", one)
	}
	two := checkKnownFailures(dir, ids, 5, 10, 2)
	if two == nil || !two.Passed {
		t.Fatalf("accepting exactly the two additions should pass: %+v", two)
	}
	if two.Note != "2 entries added to known-failures.txt: accepted with --accept-known-failures" {
		t.Fatalf("note = %q", two.Note)
	}
}

func TestKnownFailuresReplacementNeedsReviewAtTheSameCount(t *testing.T) {
	dir := t.TempDir()
	ids := []string{
		"f 0000000000000001",
		"f 0000000000000002",
		"f 0000000000000003",
	}
	writeKnownFailuresTestFile(t, dir, ids...)
	if err := saveKnownDiffBaseline(dir, nil, 0); err != nil {
		t.Fatal(err)
	}
	swapped := []string{ids[1], ids[2], "g 0000000000000009"}
	writeKnownFailuresTestFile(t, dir, swapped...)
	got := checkKnownFailures(dir, swapped, 3, 30, 0)
	if got == nil || got.Passed || got.Added != 1 {
		t.Fatalf("same-count replacement = %+v, want one added identity", got)
	}
	if !strings.Contains(got.Detail, "1 entry added to known-failures.txt since the last passing gate") ||
		!strings.Contains(got.OwnerOptions, "--accept-known-failures 1") {
		t.Fatalf("replacement finding = %+v, want a one-entry command", got)
	}
	if one := checkKnownFailures(dir, swapped, 3, 30, 1); one == nil || !one.Passed {
		t.Fatalf("naming the replacement should pass: %+v", one)
	}
}

func TestKnownFailuresOwnerCommandQuotesTheCratePath(t *testing.T) {
	dir := t.TempDir()
	ids := []string{"f 0000000000000001"}
	writeKnownFailuresTestFile(t, dir, ids...)
	got := checkKnownFailures("my crate", ids, 1, 10, 0)
	if got == nil || got.Passed {
		t.Fatalf("want a failed check, got %+v", got)
	}
	if want := "golang-anything gate 'my crate' --accept-known-failures 1"; !strings.Contains(got.OwnerOptions, want) {
		t.Fatalf("owner options = %q, want quoted command %q", got.OwnerOptions, want)
	}
	if line := got.failureLine(); !strings.Contains(line, "--accept-known-failures 1") {
		t.Fatalf("failure line = %q, want the owner command", line)
	}
}

func TestKnownFailuresBaselineRoundTripsAndRejectsARunningEdit(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "known-diffs.json"), []byte("[]"), 0o644); err != nil {
		t.Fatal(err)
	}
	first := knownDiffTestIDs(t, dir)
	ids := []string{"f 0000000000000001", "f 0000000000000002"}
	writeKnownFailuresTestFile(t, dir, ids...)
	failures, err := knownFailureIDs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveGateBaseline(dir, first, failures, 0); err != nil {
		t.Fatal(err)
	}
	baseline := readKnownDiffBaseline(dir)
	if baseline == nil || baseline.KnownFailures == nil || !reflect.DeepEqual(*baseline.KnownFailures, ids) {
		t.Fatalf("saved failure identities = %+v, want %v", baseline, ids)
	}
	rawBefore, err := os.ReadFile(filepath.Join(dir, knownfailures.File))
	if err != nil {
		t.Fatal(err)
	}
	writeKnownFailuresTestFile(t, dir, ids[0], "f 0000000000000003")
	if err := saveGateBaseline(dir, first, failures, 0); err == nil ||
		!strings.Contains(err.Error(), "known-failures.txt changed while gate was running") {
		t.Fatalf("running edit error = %v, want the changed-while-running error", err)
	}
	rawAfter, err := os.ReadFile(filepath.Join(dir, knownfailures.File))
	if err != nil {
		t.Fatal(err)
	}
	if string(rawAfter) == string(rawBefore) {
		t.Fatal("test setup failed to edit known-failures.txt")
	}
	baselineAfter := readKnownDiffBaseline(dir)
	if baselineAfter == nil || baselineAfter.KnownFailures == nil || !reflect.DeepEqual(*baselineAfter.KnownFailures, ids) {
		t.Fatalf("failed save changed the banked identities: %+v", baselineAfter)
	}
}

func TestGateRejectsANegativeKnownFailureCount(t *testing.T) {
	if err := runDiff([]string{"--accept-known-failures", "-1", "crate"}, true); err == nil ||
		!strings.Contains(err.Error(), "needs a count of 0 or more") {
		t.Fatalf("negative known-failure count error = %v", err)
	}
	if err := runDiff([]string{"--accept-known-failures", "1", "crate"}, false); err == nil ||
		!strings.Contains(err.Error(), "diff does not support --accept-known-failures") {
		t.Fatalf("diff accepted known-failure flag error = %v", err)
	}
}

func TestGateReviewsKnownFailuresByBaselineEndToEnd(t *testing.T) {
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
	port := string(original)
	const countHead = "func count(text string) (float64, error) {\n"
	if !strings.Contains(port, countHead) {
		t.Fatal("sample count function changed; update the known-failure fixture")
	}
	writeFailures := func(portText string) {
		t.Helper()
		if err := os.WriteFile(portPath, []byte(portText), 0o644); err != nil {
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
		n, err := knownfailures.Write(crate, list)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			t.Fatal("the failing port produced no known-failure entries")
		}
	}

	oneFailure := strings.Replace(port, countHead,
		countHead+"\tif text == \"a\" {\n\t\treturn 7, nil\n\t}\n", 1)
	writeFailures(oneFailure)
	if err := runDiff([]string{"--held-out-cases", "0", crate}, true); err == nil ||
		!strings.Contains(err.Error(), "known failures: 1 entry in known-failures.txt cannot be compared because there is no tests baseline") ||
		!strings.Contains(err.Error(), "--accept-known-failures 1") {
		t.Fatalf("unreviewed known failure without a baseline: %v", err)
	}
	baselinePath := filepath.Join(crate, filepath.FromSlash(knownDiffBaselineFile))
	if _, err := os.Stat(baselinePath); !os.IsNotExist(err) {
		t.Fatalf("a failed known-failure review wrote a baseline: %v", err)
	}

	if err := runDiff([]string{"--accept-known-failures", "1", crate}, true); err != nil {
		t.Fatalf("explicitly accepted known failure: %v", err)
	}
	failures, err := knownFailureIDs(crate)
	if err != nil {
		t.Fatal(err)
	}
	baseline := readKnownDiffBaseline(crate)
	if baseline == nil || baseline.KnownFailures == nil || !reflect.DeepEqual(*baseline.KnownFailures, failures) {
		t.Fatalf("passing baseline = %+v, want failure identities %v", baseline, failures)
	}
	if err := runDiff([]string{"--held-out-cases", "0", crate}, true); err != nil {
		t.Fatalf("rerun with the reviewed failure baseline: %v", err)
	}

	// A second failing call grows the list. The first reviewed failure remains, but the new
	// entry cannot inherit its acceptance.
	twoFailures := strings.Replace(oneFailure, countHead,
		countHead+"\tif text == \"a\" || text == \"0\" {\n\t\treturn 7, nil\n\t}\n", 1)
	writeFailures(twoFailures)
	if err := runDiff([]string{"--held-out-cases", "0", crate}, true); err == nil ||
		!strings.Contains(err.Error(), "known failures: 1 entry added to known-failures.txt since the last passing gate") ||
		!strings.Contains(err.Error(), "--accept-known-failures 1") {
		t.Fatalf("new known failure after a passing baseline: %v", err)
	}
	if err := runDiff([]string{"--accept-known-failures", "1", crate}, true); err != nil {
		t.Fatalf("explicitly accepted second known failure: %v", err)
	}
}
