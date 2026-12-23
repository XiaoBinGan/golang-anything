package main

import (
	"github.com/XiaoBinGan/golang-anything/internal/audit"
	"github.com/XiaoBinGan/golang-anything/internal/state"
)

// lastGateResult is the saved summary of a gate run. Upstream saves its whole GateOutcome
// after audit::gate; the Go gate's missing-baseline rule only needs the verdict and the failed
// check names, so this slice saves those with the same stamp rather than pretending to persist
// evidence (cases, held-out counts, replay IDs) that the Go Outcome does not carry yet.
type lastGateResult struct {
	state.Stamp
	Passed bool     `json:"passed"`
	Failed []string `json:"failed"`
}

// saveLastGateResult records every gate outcome, including a failed one: an earlier pass that
// saved the tests baseline must remain visible after the next run fails. Failed names use the
// audit check names, the same stable ids upstream saves, so "tests baseline" keeps the
// missing-baseline rule active until the baseline is restored or accepted.
func saveLastGateResult(crateDir string, checks []audit.GateCheck, passed bool) {
	failed := make([]string, 0)
	for _, check := range checks {
		if !check.Passed {
			failed = append(failed, check.Name)
		}
	}
	result := lastGateResult{
		Stamp:  state.NewStamp(portVersion(crateDir), "gate"),
		Passed: passed,
		Failed: failed,
	}
	// Upstream saves the outcome even when the write fails; state.Save reports that failure as a
	// warning without turning the verdict already reached into a different result.
	state.Save(crateDir, state.LastGate, result)
}
