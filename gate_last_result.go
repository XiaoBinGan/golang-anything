package main

import (
	"os"
	"path/filepath"

	"github.com/XiaoBinGan/golang-anything/internal/audit"
	"github.com/XiaoBinGan/golang-anything/internal/diff"
	"github.com/XiaoBinGan/golang-anything/internal/evidence"
	"github.com/XiaoBinGan/golang-anything/internal/knownfailures"
	"github.com/XiaoBinGan/golang-anything/internal/recording"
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
// follow the same JSON names: failed, behavior, progress, checks, held_out, comparison, notes,
// gate_input_id and replay_id. Comparison is the structured policy the verdict was reached under;
// progress separates passing, known-failing and failing recorded cases the way upstream's
// GateOutcome does.
type lastGateResult struct {
	state.Stamp
	Passed      bool                    `json:"passed"`
	Failed      []string                `json:"failed"`
	Behavior    *audit.Count            `json:"behavior,omitempty"`
	Progress    *knownfailures.Progress `json:"progress,omitempty"`
	Checks      []lastGateCheck         `json:"checks"`
	HeldOut     *audit.HeldOutCounts    `json:"held_out,omitempty"`
	Comparison  recording.Loosening     `json:"comparison"`
	Notes       []string                `json:"notes"`
	GateInputID string                  `json:"gate_input_id,omitempty"`
	ReplayID    string                  `json:"replay_id,omitempty"`
}

// gateProgressFor turns the diff totals and the known-failure file into the progress summary
// upstream reports beside a gate verdict. It is present for every replay, including a passing one.
func gateProgressFor(crateDir string, out diff.Outcome) *knownfailures.Progress {
	entries, _ := knownfailures.Read(crateDir)
	failing := out.Cases - out.Matched - out.KnownFailing
	if failing < 0 {
		failing = 0
	}
	return &knownfailures.Progress{
		Passing:      out.Matched,
		KnownFailing: out.KnownFailing,
		Failing:      failing,
		Total:        out.Cases,
		Listed:       len(entries),
		Fixed:        append([]knownfailures.Fixed(nil), out.Fixed...),
	}
}

// copyGateProgress keeps saved progress from aliasing the caller's value.
func copyGateProgress(p *knownfailures.Progress) *knownfailures.Progress {
	if p == nil {
		return nil
	}
	copied := *p
	copied.Fixed = append([]knownfailures.Fixed(nil), p.Fixed...)
	return &copied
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

// lastGateResultFor converts the shared audit outcome into the receipt and JSON shape. Every
// failed check names its id in failed, while checks keep their evidence and advice; the optional
// progress and comparison fields explain a verdict that was loosened by known cases or recording
// settings.
func lastGateResultFor(crateDir string, outcome audit.GateOutcome, progress *knownfailures.Progress) lastGateResult {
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
	return lastGateResult{
		Stamp:       state.NewStamp(portVersion(crateDir), "gate"),
		Passed:      outcome.Passed,
		Failed:      failed,
		Behavior:    copyGateCount(outcome.Cases),
		Progress:    copyGateProgress(progress),
		Checks:      checks,
		HeldOut:     copyHeldOut(outcome.HeldOut),
		Comparison:  recording.ReadLoosening(crateDir),
		Notes:       notes,
		GateInputID: outcome.GateInputID,
		ReplayID:    outcome.ReplayID,
	}
}

// saveLastGateOutcome records every gate outcome, including a failed one: an earlier pass that
// saved the tests baseline must remain visible after the next run fails. It returns the exact
// receipt saved so `gate --json` and the next run read one shape, not two.
func saveLastGateOutcome(crateDir string, outcome audit.GateOutcome, progress ...*knownfailures.Progress) lastGateResult {
	var p *knownfailures.Progress
	if len(progress) > 0 {
		p = progress[0]
	}
	result := lastGateResultFor(crateDir, outcome, p)
	if result.GateInputID == "" {
		if _, statErr := os.Stat(filepath.Join(crateDir, "golang-anything.json")); statErr == nil {
			if id, err := evidence.InputID(crateDir); err == nil {
				result.GateInputID = id
			}
		}
	}
	// Upstream saves the outcome even when the write fails; state.Save reports that failure as a
	// warning without turning the verdict already reached into a different result.
	state.Save(crateDir, state.LastGate, result)
	return result
}

// saveLastGateResult is the earlier summary-only entry point, kept for its callers. It records
// the verdict and check names with the same stamp and shape as a full outcome.
func saveLastGateResult(crateDir string, checks []audit.GateCheck, passed bool) {
	saveLastGateOutcome(crateDir, audit.GateOutcome{Passed: passed, Checks: checks})
}
