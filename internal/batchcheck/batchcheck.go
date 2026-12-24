// Package batchcheck ports the bounded report half of rust-anything's
// src/batch_check.rs. Upstream's diff and gate generate a Rust integration test
// for each custom batch index, run it, and validate the JSON report it writes.
// The generated test is Rust-specific; the checks on that report are not, and a
// malformed or incomplete report must never become a passing batch check.
//
// The Go tool currently generates per-item bridges and has no custom batch
// index to execute. This package therefore provides the reusable verification
// core: report shape, count and coverage validation, collection of complete or
// partial results, known-difference accounting, and the human-readable summary.
// Running generated tests and discovering custom indexes stay outside it.
package batchcheck

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// BatchDiff is the report emitted for one custom batch index. Fields and JSON
// names follow upstream BatchDiff. Error is a pointer so an absent error stays
// distinct from a present-but-empty one, as upstream's Option<String> does.
type BatchDiff struct {
	Function string `json:"function"`
	Index    string `json:"index"`
	Groups   int    `json:"groups"`
	Cases    int    `json:"cases"`
	Passed   int    `json:"passed"`
	Failed   int    `json:"failed"`

	RankChecks int `json:"rank_checks,omitempty"`
	RankPassed int `json:"rank_passed,omitempty"`
	RankFailed int `json:"rank_failed,omitempty"`

	// LeftOut counts recorded cases whose values cannot be written as the
	// batch's Rust types. LeftOutWhy groups those cases by reason.
	LeftOut    int            `json:"left_out,omitempty"`
	LeftOutWhy map[string]int `json:"left_out_why,omitempty"`
	// NotDecoded counts cases whose values were written but panicked while
	// the check built them, so they were not compared.
	NotDecoded int `json:"not_decoded,omitempty"`

	// Mismatches holds the differences the report keeps (upstream keeps at
	// most 20). MismatchesTotal counts every difference found, listed or not.
	Mismatches      []any   `json:"mismatches,omitempty"`
	MismatchesTotal int     `json:"mismatches_total,omitempty"`
	Error           *string `json:"error,omitempty"`

	// UsedKnownDiffs indexes the known-diff entries a result was accepted
	// through. The generated test writes this field; upstream does not
	// serialize it back, while keeping it here makes the report lossless.
	UsedKnownDiffs []int `json:"used_known_diffs,omitempty"`
}

// OK reports whether the batch index matched: no execution error and no failed
// case or rank comparison.
func (b BatchDiff) OK() bool {
	return b.Error == nil && b.Failed == 0 && b.RankFailed == 0
}

// LeftOut is one reason cases were not compared, with the affected count.
type LeftOut struct {
	Cases int
	Why   string
}

// LeftOutGroups returns the omitted cases grouped by reason, in stable key
// order. The unnamed remainder of LeftOut is reported rather than lost, and
// cases that panicked while being decoded get their own group.
func (b BatchDiff) LeftOutGroups() []LeftOut {
	reasons := make([]string, 0, len(b.LeftOutWhy))
	for why := range b.LeftOutWhy {
		reasons = append(reasons, why)
	}
	sort.Strings(reasons)

	groups := make([]LeftOut, 0, len(reasons)+2)
	named := 0
	for _, why := range reasons {
		cases := b.LeftOutWhy[why]
		groups = append(groups, LeftOut{Cases: cases, Why: why})
		named += cases
	}
	if b.LeftOut > named {
		groups = append(groups, LeftOut{
			Cases: b.LeftOut - named,
			Why:   "values the batch's Rust types cannot hold",
		})
	}
	if b.NotDecoded > 0 {
		groups = append(groups, LeftOut{
			Cases: b.NotDecoded,
			Why:   "values that panicked when the check built them as the batch's Rust types",
		})
	}
	return groups
}

// TestPlan is what the collector knows about one generated batch test before
// it reads that test's report.
type TestPlan struct {
	Function string
	Index    string
	// ReportFile is the file name inside the shared result directory.
	ReportFile string
	// Recorded is how many recorded cases the function has.
	Recorded int
	// Permissions indexes the known-diff entries that belong to Function.
	Permissions []int
}

// Validate checks a report against the plan used to generate its test. A
// failed run may omit or fail cases, but all counts must still describe the
// recording. Only a passing report must account for every compared case, leave
// at most a tenth of the recording out, and list no mismatches.
func (p TestPlan) Validate(report BatchDiff) error {
	if report.Function != p.Function || report.Index != p.Index {
		return fmt.Errorf("expected a report for %s (%s)", p.Index, p.Function)
	}
	if validateCounts(p.Recorded, report) != nil {
		return fmt.Errorf("inconsistent counts for %d recorded cases", p.Recorded)
	}
	if err := validateKnownDiffs(report.UsedKnownDiffs, p.Permissions); err != nil {
		return err
	}
	if report.OK() {
		if report.Cases == 0 ||
			report.Passed != report.Cases ||
			recordedMismatch(report, p.Recorded) ||
			len(report.Mismatches) != 0 ||
			report.MismatchesTotal != 0 {
			return fmt.Errorf("passing report lacks successful comparisons or contains mismatches")
		}
	}
	return nil
}

// recordedMismatch reports whether too much of the recording was left out for
// a pass: more than a tenth, or counts that cannot describe the recording.
func recordedMismatch(b BatchDiff, recorded int) bool {
	if recorded < 0 {
		return true
	}
	omitted, ok := addNonNegative(b.LeftOut, b.NotDecoded)
	if !ok || omitted > recorded || recorded-b.Cases != omitted {
		return true
	}
	return omitted > recorded/10
}

func validateCounts(recorded int, report BatchDiff) error {
	counts := []struct {
		name  string
		value int
	}{
		{"recorded", recorded},
		{"groups", report.Groups},
		{"cases", report.Cases},
		{"passed", report.Passed},
		{"failed", report.Failed},
		{"rank_checks", report.RankChecks},
		{"rank_passed", report.RankPassed},
		{"rank_failed", report.RankFailed},
		{"left_out", report.LeftOut},
		{"not_decoded", report.NotDecoded},
		{"mismatches_total", report.MismatchesTotal},
	}
	for _, count := range counts {
		if count.value < 0 {
			return fmt.Errorf("%s is negative", count.name)
		}
	}
	for why, cases := range report.LeftOutWhy {
		if cases < 0 {
			return fmt.Errorf("left_out_why[%q] is negative", why)
		}
	}

	omitted, ok := addNonNegative(report.LeftOut, report.NotDecoded)
	if !ok {
		return fmt.Errorf("left_out + not_decoded overflows")
	}
	total, ok := addNonNegative(omitted, report.Cases)
	if !ok {
		return fmt.Errorf("omitted cases + cases overflows")
	}
	if total != recorded {
		return fmt.Errorf("left_out + not_decoded + cases = %d", total)
	}
	if report.Passed > report.Cases {
		return fmt.Errorf("passed %d exceeds cases %d", report.Passed, report.Cases)
	}
	ranks, ok := addNonNegative(report.RankPassed, report.RankFailed)
	if !ok {
		return fmt.Errorf("rank_passed + rank_failed overflows")
	}
	if ranks != report.RankChecks {
		return fmt.Errorf("rank_passed + rank_failed = %d, want rank_checks %d", ranks, report.RankChecks)
	}
	return nil
}

func validateKnownDiffs(used, permissions []int) error {
	allowed := make(map[int]struct{}, len(permissions))
	for _, i := range permissions {
		allowed[i] = struct{}{}
	}
	for _, i := range used {
		if _, ok := allowed[i]; !ok {
			return fmt.Errorf("the report refers to a known difference outside this function")
		}
	}
	return nil
}

func addNonNegative(a, b int) (int, bool) {
	if a < 0 || b < 0 {
		return 0, false
	}
	maxInt := int(^uint(0) >> 1)
	if a > maxInt-b {
		return 0, false
	}
	return a + b, true
}

// CollectResults reads and validates one report per plan from resultDir.
//
// success is the generated test binary's status, status names that status for
// error text (for example "exit status 1"), and failureDetail is the trimmed
// process output. Valid reports survive a partial failure: only indexes with a
// missing or invalid report receive the execution error. If the binary failed
// after every report claimed a pass, no result is accepted.
func CollectResults(plans []TestPlan, resultDir string, success bool, status, failureDetail string) ([]BatchDiff, error) {
	if len(plans) == 0 {
		return nil, nil
	}
	if status == "" && !success {
		status = "failed"
	}

	type parsedReport struct {
		report *BatchDiff
		err    string
	}
	parsed := make([]parsedReport, len(plans))
	valid := 0
	for i, plan := range plans {
		path := filepath.Join(resultDir, plan.ReportFile)
		raw, err := os.ReadFile(path)
		if err != nil {
			continue // missing or unreadable, handled as no report below
		}
		var report BatchDiff
		if err := json.Unmarshal(raw, &report); err != nil {
			parsed[i].err = fmt.Sprintf("parsing batch index result from %s: %v", path, err)
			continue
		}
		if err := plan.Validate(report); err != nil {
			parsed[i].err = fmt.Sprintf("invalid batch report for %s: %v", plan.Index, err)
			continue
		}
		parsed[i].report = &report
		valid++
	}

	if valid == 0 {
		if !success {
			return nil, fmt.Errorf("batch index check failed to run (%s):\n%s", status, failureDetail)
		}
		for _, item := range parsed {
			if item.err != "" {
				return nil, fmt.Errorf("%s", item.err)
			}
		}
		return nil, fmt.Errorf("batch index check reported 0 of %d custom batch results", len(plans))
	}

	if valid == len(plans) {
		results := make([]BatchDiff, 0, len(plans))
		allOK := true
		for _, item := range parsed {
			results = append(results, *item.report)
			allOK = allOK && item.report.OK()
		}
		if !success && allOK {
			return nil, fmt.Errorf("batch index test binary exited with %s after reporting passing results:\n%s", status, failureDetail)
		}
		return results, nil
	}

	execDetail := "batch index check did not produce a report for this index"
	if !success {
		execDetail = fmt.Sprintf("batch index check failed to run (%s):\n%s", status, failureDetail)
	}
	detailAttached := false
	results := make([]BatchDiff, 0, len(plans))
	for i, plan := range plans {
		item := parsed[i]
		if item.report != nil {
			results = append(results, *item.report)
			continue
		}
		var detail string
		if item.err != "" {
			detail = item.err
			if !success && !detailAttached {
				detail += "\n" + execDetail
				detailAttached = true
			}
		} else if !success {
			if !detailAttached {
				detail = execDetail
				detailAttached = true
			} else {
				detail = fmt.Sprintf("batch index check failed to run (%s): no report produced for %s", status, plan.Index)
			}
		} else {
			detail = execDetail
		}
		results = append(results, BatchDiff{
			Function: plan.Function,
			Index:    plan.Index,
			Error:    &detail,
		})
	}
	return results, nil
}

// IndexRef identifies one custom batch index without a report plan. It lets a
// generation or execution error still be reported per index.
type IndexRef struct {
	Function string
	Index    string
}

// ReportFailure turns a run error into failed BatchDiff entries. The first
// index carries the full detail and later indexes carry its first line. With
// no known indexes the wildcard entry matches upstream's report fallback.
func ReportFailure(indexes []IndexRef, err error) []BatchDiff {
	if err == nil {
		return nil
	}
	detail := err.Error()
	if len(indexes) == 0 {
		return []BatchDiff{{
			Function: "*",
			Index:    "BatchIndex",
			Error:    &detail,
		}}
	}
	summary := detail
	if line, _, found := strings.Cut(detail, "\n"); found {
		summary = line
	} else if detail == "" {
		summary = "batch index check failed to run"
	}
	results := make([]BatchDiff, 0, len(indexes))
	for i, index := range indexes {
		text := summary
		if i == 0 {
			text = detail
		}
		results = append(results, BatchDiff{
			Function: index.Function,
			Index:    index.Index,
			Error:    &text,
		})
	}
	return results
}

// UsedKnownDiffs counts the distinct known-diff entries the batch reports
// accepted a result through.
func UsedKnownDiffs(batches []BatchDiff) int {
	used := make(map[int]struct{})
	for _, batch := range batches {
		for _, i := range batch.UsedKnownDiffs {
			used[i] = struct{}{}
		}
	}
	return len(used)
}

// DiffLine is the one-line batch outcome, with process errors, failed cases,
// unlisted differences, omitted cases, and rank checks named separately.
func DiffLine(b BatchDiff) string {
	if b.Error != nil {
		if b.Function == "*" {
			return fmt.Sprintf("Batch check failed: %s", *b.Error)
		}
		return fmt.Sprintf("Batch %s (%s): failed to run: %s", b.Index, b.Function, *b.Error)
	}
	groupWord := "groups"
	if b.Groups == 1 {
		groupWord = "group"
	}
	var line strings.Builder
	fmt.Fprintf(&line, "Batch %s (%s): %d/%d cases match across %d %s",
		b.Index, b.Function, b.Passed, b.Cases, b.Groups, groupWord)
	if b.Failed > 0 {
		fmt.Fprintf(&line, " (%d failed)", b.Failed)
	}
	listed := len(b.Mismatches)
	if b.MismatchesTotal > listed {
		fmt.Fprintf(&line, ", %s not listed", count(b.MismatchesTotal-listed, "more difference"))
	}
	line.WriteString(comparedOfAvailable(b.Cases, b.LeftOutGroups()))
	if b.RankChecks > 0 {
		fmt.Fprintf(&line, ", %d/%d rank checks match", b.RankPassed, b.RankChecks)
		if b.RankFailed > 0 {
			fmt.Fprintf(&line, " (%d failed)", b.RankFailed)
		}
	}
	return line.String()
}

func comparedOfAvailable(compared int, leftOut []LeftOut) string {
	skipped := 0
	groups := make([]string, 0, len(leftOut))
	for _, group := range leftOut {
		if group.Cases <= 0 {
			continue
		}
		skipped += group.Cases
		groups = append(groups, fmt.Sprintf("%d left out: %s", group.Cases, group.Why))
	}
	if skipped == 0 {
		return ""
	}
	return fmt.Sprintf(" (%d of %d recorded cases compared; %s)",
		compared, compared+skipped, strings.Join(groups, "; "))
}

func count(n int, singular string) string {
	if n == 1 {
		return "1 " + singular
	}
	return fmt.Sprintf("%d %ss", n, singular)
}

// FailureSummarySuffix distinguishes a batch index mismatch, a run failure,
// and both, for enable refusal messages.
func FailureSummarySuffix(batches []BatchDiff) string {
	hasDiff, hasErr := false, false
	for _, batch := range batches {
		if batch.OK() {
			continue
		}
		if batch.Error != nil {
			hasErr = true
		} else {
			hasDiff = true
		}
	}
	switch {
	case hasDiff && hasErr:
		return " (custom batch index differs and check failed to run)"
	case hasErr:
		return " (custom batch index check failed to run)"
	case hasDiff:
		return " (custom batch index differs)"
	default:
		return ""
	}
}
