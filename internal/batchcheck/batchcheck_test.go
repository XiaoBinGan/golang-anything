package batchcheck

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func ptr(s string) *string { return &s }

func TestBatchDiffOK(t *testing.T) {
	tests := []struct {
		name string
		diff BatchDiff
		want bool
	}{
		{"no failures", BatchDiff{Cases: 3, Passed: 3}, true},
		{"failed case", BatchDiff{Cases: 3, Passed: 2, Failed: 1}, false},
		{"failed rank check", BatchDiff{Cases: 3, Passed: 3, RankChecks: 1, RankFailed: 1}, false},
		{"execution error", BatchDiff{Error: ptr("boom")}, false},
		{"empty error string still an error", BatchDiff{Error: ptr("")}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.diff.OK(); got != tt.want {
				t.Fatalf("OK() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLeftOutGroups(t *testing.T) {
	diff := BatchDiff{
		LeftOut:    5,
		LeftOutWhy: map[string]int{"z reason": 1, "a reason": 2, "empty reason": 0},
		NotDecoded: 1,
	}
	got := diff.LeftOutGroups()
	want := []LeftOut{
		{Cases: 2, Why: "a reason"},
		{Cases: 0, Why: "empty reason"},
		{Cases: 1, Why: "z reason"},
		{Cases: 2, Why: "values the batch's Rust types cannot hold"},
		{Cases: 1, Why: "values that panicked when the check built them as the batch's Rust types"},
	}
	if len(got) != len(want) {
		t.Fatalf("LeftOutGroups() = %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("LeftOutGroups()[%d] = %#v, want %#v", i, got[i], want[i])
		}
	}

	if groups := (BatchDiff{}).LeftOutGroups(); len(groups) != 0 {
		t.Fatalf("zero omissions yielded %#v", groups)
	}
	if groups := (BatchDiff{LeftOut: 2}).LeftOutGroups(); len(groups) != 1 || groups[0].Cases != 2 {
		t.Fatalf("unnamed omissions = %#v, want one group of two", groups)
	}
}

func TestPlanValidateAcceptsConsistentReports(t *testing.T) {
	plan := TestPlan{
		Function:    "rank",
		Index:       "RankIndex",
		Recorded:    10,
		Permissions: []int{0, 2},
	}
	tests := []struct {
		name   string
		report BatchDiff
	}{
		{
			name: "complete pass",
			report: BatchDiff{
				Function: "rank", Index: "RankIndex", Groups: 2,
				Cases: 10, Passed: 10,
				RankChecks: 3, RankPassed: 3,
				UsedKnownDiffs: []int{0, 2},
			},
		},
		{
			name: "one tenth omitted on a pass",
			report: BatchDiff{
				Function: "rank", Index: "RankIndex", Groups: 1,
				Cases: 9, Passed: 9, LeftOut: 1,
				LeftOutWhy: map[string]int{"not representable": 1},
			},
		},
		{
			name: "failed cases are allowed through validation",
			report: BatchDiff{
				Function: "rank", Index: "RankIndex", Groups: 1,
				Cases: 4, Passed: 2, Failed: 2,
				RankChecks: 2, RankPassed: 1, RankFailed: 1,
				LeftOut: 1, NotDecoded: 5,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := plan.Validate(tt.report); err != nil {
				t.Fatalf("Validate() = %v", err)
			}
		})
	}
}

func TestPlanValidateRejectsInconsistentReports(t *testing.T) {
	plan := TestPlan{
		Function:    "rank",
		Index:       "RankIndex",
		Recorded:    10,
		Permissions: []int{0, 2},
	}
	base := func() BatchDiff {
		return BatchDiff{Function: "rank", Index: "RankIndex", Groups: 2, Cases: 10, Passed: 10}
	}
	tests := []struct {
		name   string
		change func(*BatchDiff)
		want   string
	}{
		{"wrong function", func(b *BatchDiff) { b.Function = "other" }, "expected a report for RankIndex (rank)"},
		{"wrong index", func(b *BatchDiff) { b.Index = "other" }, "expected a report for RankIndex (rank)"},
		{"cases do not add up", func(b *BatchDiff) { b.Cases = 9 }, "inconsistent counts for 10 recorded cases"},
		{"omissions do not add up", func(b *BatchDiff) { b.LeftOut = 1 }, "inconsistent counts for 10 recorded cases"},
		{"negative case count", func(b *BatchDiff) { b.Cases = -1 }, "inconsistent counts for 10 recorded cases"},
		{"negative failed count", func(b *BatchDiff) { b.Failed = -1 }, "inconsistent counts for 10 recorded cases"},
		{"negative omitted reason", func(b *BatchDiff) {
			b.LeftOutWhy = map[string]int{"bad": -1}
		}, "inconsistent counts for 10 recorded cases"},
		{"pass count exceeds cases", func(b *BatchDiff) {
			b.Cases = 5
			b.Passed = 6
			b.LeftOut = 5
		}, "inconsistent counts for 10 recorded cases"},
		{"rank counts do not agree", func(b *BatchDiff) {
			b.RankChecks = 2
			b.RankPassed = 1
			b.RankFailed = 0
		}, "inconsistent counts for 10 recorded cases"},
		{"known difference outside function", func(b *BatchDiff) {
			b.UsedKnownDiffs = []int{1}
		}, "known difference outside this function"},
		{"pass with no compared cases", func(b *BatchDiff) {
			b.Cases = 0
			b.Passed = 0
			b.LeftOut = 10
		}, "passing report lacks successful comparisons"},
		{"pass with unlisted mismatch", func(b *BatchDiff) {
			b.Cases = 9
			b.Passed = 9
			b.LeftOut = 1
			b.MismatchesTotal = 1
		}, "passing report lacks successful comparisons"},
		{"pass with listed mismatch", func(b *BatchDiff) {
			b.Mismatches = []any{map[string]any{"fn": "rank"}}
		}, "passing report lacks successful comparisons"},
		{"pass leaves out more than a tenth", func(b *BatchDiff) {
			b.Cases = 9
			b.Passed = 9
			b.LeftOut = 2
		}, "passing report lacks successful comparisons"},
		{"overflowing omission sum", func(b *BatchDiff) {
			b.LeftOut = int(^uint(0) >> 1)
			b.NotDecoded = 1
			b.Cases = 0
			b.Passed = 0
		}, "inconsistent counts for 10 recorded cases"},
	}
	// The "more than a tenth" case needs an eleven-case recording so one
	// omitted case is not already at the ten-percent boundary.
	planFor := func(name string) TestPlan {
		if name == "pass leaves out more than a tenth" {
			p := plan
			p.Recorded = 11
			return p
		}
		return plan
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report := base()
			tt.change(&report)
			err := planFor(tt.name).Validate(report)
			if err == nil {
				t.Fatalf("Validate() accepted %#v", report)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Validate() = %q, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestPlanValidateNegativeRecordedAndMaxIntBoundary(t *testing.T) {
	plan := TestPlan{Function: "f", Index: "I", Recorded: -1}
	if err := plan.Validate(BatchDiff{Function: "f", Index: "I", Cases: -1}); err == nil {
		t.Fatal("negative recorded count was accepted")
	}

	maxInt := int(^uint(0) >> 1)
	plan.Recorded = maxInt
	if err := plan.Validate(BatchDiff{Function: "f", Index: "I", Cases: maxInt, Passed: maxInt}); err != nil {
		t.Fatalf("max-int case count rejected: %v", err)
	}
	if err := plan.Validate(BatchDiff{Function: "f", Index: "I", Cases: maxInt, Passed: maxInt - 1, Failed: 1}); err != nil {
		t.Fatalf("max-int failed report rejected: %v", err)
	}
}

func writeReport(t *testing.T, dir, name string, report any) {
	t.Helper()
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("marshal %s: %v", name, err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), raw, 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

func passingReport(function, index string, cases int) BatchDiff {
	return BatchDiff{
		Function: function,
		Index:    index,
		Groups:   1,
		Cases:    cases,
		Passed:   cases,
	}
}

func twoPlans() []TestPlan {
	return []TestPlan{
		{Function: "rank", Index: "RankIndex", ReportFile: "0_rank.json", Recorded: 2},
		{Function: "sort", Index: "SortIndex", ReportFile: "1_sort.json", Recorded: 1},
	}
}

func TestCollectResultsReturnsValidReports(t *testing.T) {
	dir := t.TempDir()
	plans := twoPlans()
	writeReport(t, dir, "0_rank.json", passingReport("rank", "RankIndex", 2))
	writeReport(t, dir, "1_sort.json", passingReport("sort", "SortIndex", 1))

	got, err := CollectResults(plans, dir, true, "", "")
	if err != nil {
		t.Fatalf("CollectResults() = %v", err)
	}
	if len(got) != 2 || !got[0].OK() || !got[1].OK() {
		t.Fatalf("CollectResults() = %#v", got)
	}
	if got[0].Function != "rank" || got[1].Index != "SortIndex" {
		t.Fatalf("reports are out of plan order: %#v", got)
	}
}

func TestCollectResultsEmptyPlanSet(t *testing.T) {
	got, err := CollectResults(nil, t.TempDir(), true, "", "")
	if err != nil || got != nil {
		t.Fatalf("CollectResults(nil) = (%#v, %v), want (nil, nil)", got, err)
	}
}

func TestCollectResultsRejectsFailedProcessAfterPassingReports(t *testing.T) {
	dir := t.TempDir()
	plans := twoPlans()
	writeReport(t, dir, "0_rank.json", passingReport("rank", "RankIndex", 2))
	writeReport(t, dir, "1_sort.json", passingReport("sort", "SortIndex", 1))

	got, err := CollectResults(plans, dir, false, "exit status 1", "panic: after writing reports")
	if err == nil {
		t.Fatalf("CollectResults() = %#v, want an exit error", got)
	}
	want := "batch index test binary exited with exit status 1 after reporting passing results:\npanic: after writing reports"
	if err.Error() != want {
		t.Fatalf("error = %q, want %q", err, want)
	}
	if got != nil {
		t.Fatalf("reports survived a failed binary: %#v", got)
	}
}

func TestCollectResultsKeepsFailedReportsWhenProcessFails(t *testing.T) {
	dir := t.TempDir()
	plans := twoPlans()
	failed := BatchDiff{Function: "rank", Index: "RankIndex", Groups: 1, Cases: 2, Passed: 1, Failed: 1}
	writeReport(t, dir, "0_rank.json", failed)
	writeReport(t, dir, "1_sort.json", passingReport("sort", "SortIndex", 1))

	got, err := CollectResults(plans, dir, false, "exit status 1", "test failed")
	if err != nil {
		t.Fatalf("CollectResults() = %v", err)
	}
	if len(got) != 2 || got[0].Failed != 1 || !got[1].OK() {
		t.Fatalf("CollectResults() = %#v", got)
	}
}

func TestCollectResultsNoValidReports(t *testing.T) {
	t.Run("failed process keeps full output", func(t *testing.T) {
		dir := t.TempDir()
		plans := twoPlans()
		_, err := CollectResults(plans, dir, false, "exit status 2", "compile failed\ndetail")
		want := "batch index check failed to run (exit status 2):\ncompile failed\ndetail"
		if err == nil || err.Error() != want {
			t.Fatalf("error = %v, want %q", err, want)
		}
	})

	t.Run("successful process with malformed report returns parse error", func(t *testing.T) {
		dir := t.TempDir()
		plans := twoPlans()
		if err := os.WriteFile(filepath.Join(dir, "0_rank.json"), []byte("{"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := CollectResults(plans, dir, true, "", "")
		if err == nil || !strings.Contains(err.Error(), "parsing batch index result from "+filepath.Join(dir, "0_rank.json")) {
			t.Fatalf("error = %v, want parse error", err)
		}
	})

	t.Run("successful process with no reports", func(t *testing.T) {
		dir := t.TempDir()
		plans := twoPlans()
		_, err := CollectResults(plans, dir, true, "", "")
		want := "batch index check reported 0 of 2 custom batch results"
		if err == nil || err.Error() != want {
			t.Fatalf("error = %v, want %q", err, want)
		}
	})

	t.Run("successful process with invalid report returns validation error", func(t *testing.T) {
		dir := t.TempDir()
		plans := twoPlans()
		writeReport(t, dir, "0_rank.json", BatchDiff{Function: "other", Index: "RankIndex"})
		_, err := CollectResults(plans, dir, true, "", "")
		if err == nil || err.Error() != "invalid batch report for RankIndex: expected a report for RankIndex (rank)" {
			t.Fatalf("error = %v, want invalid report error", err)
		}
	})
}

func TestCollectResultsPartialFailureAttachesExecutionErrorOnce(t *testing.T) {
	dir := t.TempDir()
	plans := []TestPlan{
		{Function: "a", Index: "AIndex", ReportFile: "a.json", Recorded: 1},
		{Function: "b", Index: "BIndex", ReportFile: "b.json", Recorded: 1},
		{Function: "c", Index: "CIndex", ReportFile: "c.json", Recorded: 1},
		{Function: "d", Index: "DIndex", ReportFile: "d.json", Recorded: 1},
	}
	if err := os.WriteFile(filepath.Join(dir, "a.json"), []byte("not-json"), 0o644); err != nil {
		t.Fatal(err)
	}
	// b.json is absent on purpose: it exercises a missing report after a
	// malformed one has already consumed the execution detail.
	writeReport(t, dir, "c.json", passingReport("c", "CIndex", 1))
	writeReport(t, dir, "d.json", BatchDiff{Function: "wrong", Index: "DIndex"})

	got, err := CollectResults(plans, dir, false, "exit status 1", "panic: boom")
	if err != nil {
		t.Fatalf("CollectResults() = %v", err)
	}
	if len(got) != 4 {
		t.Fatalf("got %d reports, want 4", len(got))
	}
	if !got[2].OK() || got[2].Function != "c" {
		t.Fatalf("valid report was not preserved: %#v", got[2])
	}
	exec := "batch index check failed to run (exit status 1):\npanic: boom"
	if got[0].Error == nil || !strings.HasPrefix(*got[0].Error, "parsing batch index result from "+filepath.Join(dir, "a.json")+":") ||
		!strings.HasSuffix(*got[0].Error, "\n"+exec) {
		t.Fatalf("first malformed report = %#v, want parse error plus execution detail", got[0].Error)
	}
	if got[1].Error == nil || *got[1].Error != "batch index check failed to run (exit status 1): no report produced for BIndex" {
		t.Fatalf("second missing report = %#v", got[1].Error)
	}
	if got[3].Error == nil || *got[3].Error != "invalid batch report for DIndex: expected a report for DIndex (d)" {
		t.Fatalf("invalid report = %#v", got[3].Error)
	}
}

func TestCollectResultsPartialSuccessAttachesNoExecutionError(t *testing.T) {
	dir := t.TempDir()
	plans := []TestPlan{
		{Function: "a", Index: "AIndex", ReportFile: "a.json", Recorded: 1},
		{Function: "b", Index: "BIndex", ReportFile: "b.json", Recorded: 1},
		{Function: "c", Index: "CIndex", ReportFile: "c.json", Recorded: 1},
	}
	if err := os.WriteFile(filepath.Join(dir, "a.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeReport(t, dir, "c.json", passingReport("c", "CIndex", 1))

	got, err := CollectResults(plans, dir, true, "", "")
	if err != nil {
		t.Fatalf("CollectResults() = %v", err)
	}
	if len(got) != 3 || !got[2].OK() {
		t.Fatalf("CollectResults() = %#v", got)
	}
	if got[0].Error == nil || !strings.HasPrefix(*got[0].Error, "parsing batch index result from ") {
		t.Fatalf("malformed report error = %#v", got[0].Error)
	}
	if got[1].Error == nil || *got[1].Error != "batch index check did not produce a report for this index" {
		t.Fatalf("missing report error = %#v", got[1].Error)
	}
}

func TestCollectResultsPartialMissingFirstAttachesRunDetail(t *testing.T) {
	dir := t.TempDir()
	plans := []TestPlan{
		{Function: "a", Index: "AIndex", ReportFile: "a.json", Recorded: 1},
		{Function: "b", Index: "BIndex", ReportFile: "b.json", Recorded: 1},
	}
	writeReport(t, dir, "b.json", passingReport("b", "BIndex", 1))

	got, err := CollectResults(plans, dir, false, "signal: killed", "killed while running")
	if err != nil {
		t.Fatalf("CollectResults() = %v", err)
	}
	if got[0].Error == nil || *got[0].Error != "batch index check failed to run (signal: killed):\nkilled while running" {
		t.Fatalf("first missing report = %#v", got[0].Error)
	}
	if !got[1].OK() {
		t.Fatalf("valid report was not preserved: %#v", got[1])
	}
}

func TestUsedKnownDiffsCountsDistinctEntries(t *testing.T) {
	batches := []BatchDiff{
		{UsedKnownDiffs: []int{4, 0}},
		{UsedKnownDiffs: []int{0, 2, 4}},
		{UsedKnownDiffs: nil},
		{UsedKnownDiffs: []int{2, 1}},
	}
	if got := UsedKnownDiffs(batches); got != 4 {
		t.Fatalf("UsedKnownDiffs() = %d, want 4", got)
	}
	if got := UsedKnownDiffs(nil); got != 0 {
		t.Fatalf("UsedKnownDiffs(nil) = %d, want 0", got)
	}
}

func TestDiffLine(t *testing.T) {
	tests := []struct {
		name string
		diff BatchDiff
		want string
	}{
		{
			name: "wildcard process error",
			diff: BatchDiff{Function: "*", Error: ptr("boom")},
			want: "Batch check failed: boom",
		},
		{
			name: "named process error",
			diff: BatchDiff{Function: "rank", Index: "RankIndex", Error: ptr("boom")},
			want: "Batch RankIndex (rank): failed to run: boom",
		},
		{
			name: "plural groups",
			diff: BatchDiff{Function: "rank", Index: "RankIndex", Groups: 2, Cases: 4, Passed: 4},
			want: "Batch RankIndex (rank): 4/4 cases match across 2 groups",
		},
		{
			name: "singular group",
			diff: BatchDiff{Function: "rank", Index: "RankIndex", Groups: 1, Cases: 1, Passed: 1},
			want: "Batch RankIndex (rank): 1/1 cases match across 1 group",
		},
		{
			name: "failed cases and unlisted differences",
			diff: BatchDiff{
				Function: "rank", Index: "Idx", Groups: 2, Cases: 8, Passed: 6, Failed: 2,
				Mismatches: []any{nil, nil}, MismatchesTotal: 5,
			},
			want: "Batch Idx (rank): 6/8 cases match across 2 groups (2 failed), 3 more differences not listed",
		},
		{
			name: "one unlisted difference is singular",
			diff: BatchDiff{
				Function: "rank", Index: "Idx", Groups: 1, Cases: 2, Passed: 2,
				Mismatches: []any{nil}, MismatchesTotal: 2,
			},
			want: "Batch Idx (rank): 2/2 cases match across 1 group, 1 more difference not listed",
		},
		{
			name: "left out cases and rank checks",
			diff: BatchDiff{
				Function: "rank", Index: "Idx", Groups: 1, Cases: 7, Passed: 7, Failed: 2,
				Mismatches: []any{nil, nil}, MismatchesTotal: 5,
				LeftOut: 2, LeftOutWhy: map[string]int{"bad type": 1}, NotDecoded: 1,
				RankChecks: 3, RankPassed: 2, RankFailed: 1,
			},
			want: "Batch Idx (rank): 7/7 cases match across 1 group (2 failed), 3 more differences not listed " +
				"(7 of 10 recorded cases compared; 1 left out: bad type; 1 left out: values the batch's Rust types cannot hold; " +
				"1 left out: values that panicked when the check built them as the batch's Rust types), 2/3 rank checks match (1 failed)",
		},
		{
			name: "rank checks without failures",
			diff: BatchDiff{
				Function: "rank", Index: "Idx", Groups: 1, Cases: 1, Passed: 1,
				RankChecks: 2, RankPassed: 2,
			},
			want: "Batch Idx (rank): 1/1 cases match across 1 group, 2/2 rank checks match",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := DiffLine(tt.diff); got != tt.want {
				t.Fatalf("DiffLine() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFailureSummarySuffix(t *testing.T) {
	tests := []struct {
		name    string
		batches []BatchDiff
		want    string
	}{
		{"none", nil, ""},
		{"all pass", []BatchDiff{{Cases: 1, Passed: 1}}, ""},
		{"mismatch only", []BatchDiff{{Cases: 1, Passed: 0, Failed: 1}}, " (custom batch index differs)"},
		{"error only", []BatchDiff{{Error: ptr("boom")}}, " (custom batch index check failed to run)"},
		{
			"mixed error type keeps its classified batch",
			[]BatchDiff{{Cases: 1, Failed: 1, Error: ptr("boom")}},
			" (custom batch index check failed to run)",
		},
		{
			"mismatch and error",
			[]BatchDiff{{Cases: 1, Passed: 0, Failed: 1}, {Error: ptr("boom")}},
			" (custom batch index differs and check failed to run)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FailureSummarySuffix(tt.batches); got != tt.want {
				t.Fatalf("FailureSummarySuffix() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestReportFailure(t *testing.T) {
	if got := ReportFailure(nil, nil); got != nil {
		t.Fatalf("ReportFailure(nil, nil) = %#v, want nil", got)
	}

	got := ReportFailure(nil, errors.New("generation failed\nsecond line"))
	if len(got) != 1 || got[0].Function != "*" || got[0].Index != "BatchIndex" ||
		got[0].Error == nil || *got[0].Error != "generation failed\nsecond line" {
		t.Fatalf("wildcard failure = %#v", got)
	}

	indexes := []IndexRef{{Function: "rank", Index: "RankIndex"}, {Function: "sort", Index: "SortIndex"}}
	got = ReportFailure(indexes, errors.New("generation failed\nsecond line"))
	if len(got) != 2 {
		t.Fatalf("ReportFailure() returned %d entries, want 2", len(got))
	}
	if got[0].Error == nil || *got[0].Error != "generation failed\nsecond line" {
		t.Fatalf("first error = %#v, want full detail", got[0].Error)
	}
	if got[1].Error == nil || *got[1].Error != "generation failed" {
		t.Fatalf("second error = %#v, want summary", got[1].Error)
	}
	if got[0].Function != "rank" || got[0].Index != "RankIndex" ||
		got[1].Function != "sort" || got[1].Index != "SortIndex" {
		t.Fatalf("failure entries lost their index identity: %#v", got)
	}
}

func TestBatchDiffJSONMatchesUpstreamShape(t *testing.T) {
	raw := []byte(`{
		"function":"rank",
		"index":"RankIndex",
		"groups":2,
		"cases":9,
		"passed":8,
		"failed":1,
		"rank_checks":2,
		"rank_passed":1,
		"rank_failed":1,
		"left_out":1,
		"left_out_why":{"not representable":1},
		"not_decoded":0,
		"mismatches":[{"fn":"rank","expected":"ok"}],
		"mismatches_total":3,
		"error":"later failure",
		"used_known_diffs":[1,3]
	}`)
	var got BatchDiff
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("Unmarshal() = %v", err)
	}
	if got.Function != "rank" || got.Index != "RankIndex" || got.Groups != 2 ||
		got.Cases != 9 || got.Passed != 8 || got.Failed != 1 ||
		got.RankChecks != 2 || got.RankPassed != 1 || got.RankFailed != 1 ||
		got.LeftOut != 1 || got.LeftOutWhy["not representable"] != 1 ||
		got.NotDecoded != 0 || len(got.Mismatches) != 1 || got.MismatchesTotal != 3 {
		t.Fatalf("decoded report = %#v", got)
	}
	if got.Error == nil || *got.Error != "later failure" {
		t.Fatalf("error = %#v, want pointer to later failure", got.Error)
	}
	if len(got.UsedKnownDiffs) != 2 || got.UsedKnownDiffs[0] != 1 || got.UsedKnownDiffs[1] != 3 {
		t.Fatalf("used_known_diffs = %#v", got.UsedKnownDiffs)
	}

	out, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("Marshal() = %v", err)
	}
	var roundTrip BatchDiff
	if err := json.Unmarshal(out, &roundTrip); err != nil {
		t.Fatalf("round-trip Unmarshal() = %v", err)
	}
	if roundTrip.Error == nil || *roundTrip.Error != "later failure" ||
		roundTrip.UsedKnownDiffs[0] != 1 || roundTrip.UsedKnownDiffs[1] != 3 {
		t.Fatalf("round-trip report = %#v", roundTrip)
	}

	empty, err := json.Marshal(BatchDiff{Function: "f", Index: "I"})
	if err != nil {
		t.Fatalf("Marshal(empty) = %v", err)
	}
	for _, omitted := range []string{"rank_checks", "left_out", "left_out_why", "not_decoded", "mismatches", "mismatches_total", "error", "used_known_diffs"} {
		if strings.Contains(string(empty), `"`+omitted+`"`) {
			t.Fatalf("empty report %s unexpectedly contains %q", empty, omitted)
		}
	}
}
