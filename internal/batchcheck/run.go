package batchcheck

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/toolchain"
)

// Run checks a crate's custom batch indexes against the recorded cases and
// returns one report per index. A crate with no custom <Fn>Index keeps the
// pre-existing behavior: no generated file, no process and no results.
//
// The generated test is removed after the run. Reports are collected from a
// private temporary directory through CollectResults, so a partial or failed
// run keeps the same semantics as upstream's collect_results.
func Run(crateDir string, tolerance float64) ([]BatchDiff, error) {
	plans, err := Sync(crateDir)
	if err != nil {
		return nil, err
	}
	if len(plans) == 0 {
		return nil, nil
	}
	defer removeGenerated(crateDir)

	resultDir, err := os.MkdirTemp("", "golang-anything-batch-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(resultDir)

	cmd := exec.Command(toolchain.Go(), "test", "-count=1", "-run", "^TestCustomBatchIndexes$", "./"+filepath.ToSlash(GeneratedDir))
	cmd.Dir = crateDir
	cmd.Env = append(os.Environ(),
		ResultDirEnv+"="+resultDir,
		ToleranceEnv+"="+strconv.FormatFloat(tolerance, 'g', -1, 64),
	)
	output, runErr := cmd.CombinedOutput()
	success := runErr == nil
	status := "exit status 0"
	if runErr != nil {
		status = runErr.Error()
	}
	detail := processFailureDetail(output)
	testPlans := make([]TestPlan, 0, len(plans))
	for _, plan := range plans {
		testPlans = append(testPlans, plan.TestPlan())
	}
	return CollectResults(testPlans, resultDir, success, status, detail)
}

// RunOrReport turns planning, generation and execution errors into per-index
// BatchDiff entries, as upstream's run_or_report does. With no discoverable
// custom index the wildcard result keeps the failure visible.
func RunOrReport(crateDir string, tolerance float64) []BatchDiff {
	results, err := Run(crateDir, tolerance)
	if err == nil {
		return results
	}
	plans, _ := Prepare(crateDir)
	refs := make([]IndexRef, 0, len(plans))
	for _, plan := range plans {
		refs = append(refs, IndexRef{Function: plan.Function, Index: plan.Index})
	}
	return ReportFailure(refs, err)
}

// processFailureDetail keeps the last non-empty lines of a failed go test run.
func processFailureDetail(output []byte) string {
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			kept = append(kept, line)
		}
	}
	if len(kept) > 25 {
		kept = kept[len(kept)-25:]
	}
	if len(kept) == 0 {
		return "(no output)"
	}
	return strings.Join(kept, "\n")
}

// AllOK reports whether every batch index matched without an execution error.
func AllOK(batches []BatchDiff) bool {
	for _, batch := range batches {
		if !batch.OK() {
			return false
		}
	}
	return true
}

// GateDetail is the multi-line gate check detail: each index's diff line, with
// the first listed difference for a mismatch the report did not pass.
func GateDetail(batches []BatchDiff) string {
	lines := make([]string, 0, len(batches))
	for _, batch := range batches {
		line := DiffLine(batch)
		if batch.Error == nil && !batch.OK() && len(batch.Mismatches) > 0 {
			if raw, err := marshalFirstMismatch(batch.Mismatches[0]); err == nil {
				line += "; first: " + raw
			}
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func marshalFirstMismatch(mismatch any) (string, error) {
	raw, err := json.Marshal(mismatch)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}
