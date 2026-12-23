package main

import (
	"github.com/XiaoBinGan/golang-anything/internal/audit"
	"github.com/XiaoBinGan/golang-anything/internal/state"
)

// lastGateCheck is one check in the saved gate receipt. Upstream's GateOutcome saves each full
// Check (name, passed, outcome, detail and optional advice); the Go gate fills those same fields
// from its GateCheck. Skipped checks stay passed and also keep the Go-specific skipped marker,
// while outcome is "not_run", as in upstream's Check. Reason and duration are not yet produced.
type lastGateCheck struct {
	Name         string `json:"name"`
	Passed       bool   `json:"passed"`
	Outcome      string `json:"outcome"`
	Detail       string `json:"detail"`
	Fix          string `json:"fix,omitempty"`
	OwnerOptions string `json:"owner_options,omitempty"`
	Skipped      bool   `json:"skipped,omitempty"`
}

// lastGateResult is the saved summary of a gate run. Its stamp is flattened the way upstream's
// GateOutcome flattens state::Stamp (schema, at and port beside passed), and the evidence fields
// follow the same JSON names: failed, behavior, checks, held_out, notes, gate_input_id and
// replay_id. The Go gate has no progress, structured comparison object or gate inputs to report
// yet, so those upstream fields are absent rather than invented.
type lastGateResult struct {
	state.Stamp
	Passed      bool                 `json:"passed"`
	Failed      []string             `json:"failed"`
	Behavior    *audit.Count         `json:"behavior,omitempty"`
	Checks      []lastGateCheck      `json:"checks"`
	HeldOut     *audit.HeldOutCounts `json:"held_out,omitempty"`
	Notes       []string             `json:"notes"`
	GateInputID string               `json:"gate_input_id,omitempty"`
	ReplayID    string               `json:"replay_id,omitempty"`
}

// copyGateCount keeps a saved count from aliasing the caller's value.
func copyGateCount(c *audit.Count) *audit.Count {
	if c == nil {
		return nil
	}
	copied := *c
	return &copied
}

// copyHeldOut keeps saved held-out evidence from aliasing the caller's value.
func copyHeldOut(c *audit.HeldOutCounts) *audit.HeldOutCounts {
	if c == nil {
		return nil
	}
	copied := *c
	return &copied
}

// saveLastGateOutcome records every gate outcome, including a failed one: an earlier pass that
// saved the tests baseline must remain visible after the next run fails. It saves the same
// GateOutcome evidence the audit writer reports. Comparison is rendered as a note because the Go
// gate keeps the text, not upstream's structured Loosening object.
func saveLastGateOutcome(crateDir string, outcome audit.GateOutcome) {
	failed := make([]string, 0)
	checks := make([]lastGateCheck, 0, len(outcome.Checks))
	for _, check := range outcome.Checks {
		if !check.Passed {
			failed = append(failed, check.Name)
		}
		checks = append(checks, lastGateCheck{
			Name:         check.Name,
			Passed:       check.Passed,
			Outcome:      gateCheckOutcome(check),
			Detail:       check.Detail,
			Fix:          check.Fix,
			OwnerOptions: check.OwnerOptions,
			Skipped:      check.Skipped,
		})
	}
	notes := make([]string, 0, len(outcome.Notes)+1)
	notes = append(notes, outcome.Notes...)
	if outcome.Comparison != "" {
		notes = append(notes, outcome.Comparison)
	}
	result := lastGateResult{
		Stamp:       state.NewStamp(portVersion(crateDir), "gate"),
		Passed:      outcome.Passed,
		Failed:      failed,
		Behavior:    copyGateCount(outcome.Cases),
		Checks:      checks,
		HeldOut:     copyHeldOut(outcome.HeldOut),
		Notes:       notes,
		GateInputID: outcome.GateInputID,
		ReplayID:    outcome.ReplayID,
	}
	// Upstream saves the outcome even when the write fails; state.Save reports that failure as a
	// warning without turning the verdict already reached into a different result.
	state.Save(crateDir, state.LastGate, result)
}

// saveLastGateResult is the earlier summary-only entry point, kept for its callers. It records
// the verdict and check names with the same stamp and shape as a full outcome.
func saveLastGateResult(crateDir string, checks []audit.GateCheck, passed bool) {
	saveLastGateOutcome(crateDir, audit.GateOutcome{Passed: passed, Checks: checks})
}
