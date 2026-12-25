package main

import (
	"fmt"
	"path/filepath"
	"strconv"

	"github.com/XiaoBinGan/golang-anything/internal/audit"
	"github.com/XiaoBinGan/golang-anything/internal/diff"
	"github.com/XiaoBinGan/golang-anything/internal/frontdoor"
)

// gateBaseChecks lists the checks a Go gate run has already decided by the time the recorded
// cases are compared: whether they matched, whether a known difference went stale, and whether
// a known failure now passes. The names follow the upstream gate's check names so one audit log
// reads the same for either tool. Each check keeps the evidence behind its verdict for the saved
// receipt and the gate report.
func gateBaseChecks(out diff.Outcome, staleKnown int) []audit.GateCheck {
	behavior := audit.GateCheck{
		Name:   "behavior",
		Passed: out.Cases > 0 && out.Matched+out.KnownFailing == out.Cases,
		Detail: fmt.Sprintf("%d/%d recorded cases match", out.Matched, out.Cases),
	}
	if out.KnownFailing > 0 {
		behavior.Detail = fmt.Sprintf("%s; %d known-failing", behavior.Detail, out.KnownFailing)
	}
	knownDiffs := audit.GateCheck{
		Name:   "known diffs",
		Passed: staleKnown == 0,
		Detail: "all recorded diffs match",
	}
	if staleKnown > 0 {
		word := "entries"
		if staleKnown == 1 {
			word = "entry"
		}
		knownDiffs.Detail = fmt.Sprintf(
			"known-diffs entries have %d stale %s that no longer match a recorded call",
			staleKnown, word,
		)
		knownDiffs.Fix = "remove the stale entries from known-diffs.json or known-diffs.jsonl"
	}
	knownFailures := audit.GateCheck{
		Name:   "known failures",
		Passed: len(out.Fixed) == 0,
		Detail: "all listed known failures are still failing",
	}
	if len(out.Fixed) > 0 {
		word := "entries"
		if len(out.Fixed) == 1 {
			word = "entry"
		}
		knownFailures.Detail = fmt.Sprintf("%d listed known-failure %s now pass", len(out.Fixed), word)
		knownFailures.Fix = "delete those lines, or run `golang-anything diff --prune-known-failures`"
	}
	return []audit.GateCheck{behavior, knownDiffs, knownFailures}
}

// gateAuditNotes records the comparison the verdict leaned on. The default tolerance is the
// Go gate's always-on comparison, so only a flag that widens it adds a note.
func gateAuditNotes(tolerance float64, acceptedKnown int) []string {
	var notes []string
	if tolerance != 1e-9 {
		notes = append(notes, "float tolerance "+strconv.FormatFloat(tolerance, 'g', -1, 64))
	}
	if acceptedKnown > 0 {
		word := "differences"
		if acceptedKnown == 1 {
			word = "difference"
		}
		notes = append(notes, fmt.Sprintf("accepted %d known %s", acceptedKnown, word))
	}
	return notes
}

// gateAuditOutcome fills the GateOutcome both the audit log and the saved last-gate receipt
// report, so the two records cannot disagree about the verdict or the evidence behind it.
func gateAuditOutcome(out diff.Outcome, checks []audit.GateCheck, heldOut *audit.HeldOutCounts, notes []string, passed bool) audit.GateOutcome {
	return audit.GateOutcome{
		Passed:  passed,
		Checks:  checks,
		Cases:   &audit.Count{Matched: out.Matched, Total: out.Cases},
		HeldOut: heldOut,
		Notes:   notes,
	}
}

// recordGateAudit writes one gate entry through the upstream-shaped audit writer. A crate with
// no manifest has no audit repository and the writer records nothing, leaving the gate result
// unchanged.
func recordGateAudit(crate string, out diff.Outcome, checks []audit.GateCheck, heldOut *audit.HeldOutCounts, notes []string, passed bool) {
	audit.Gate(crate, gateAuditOutcome(out, checks, heldOut, notes, passed))
}

// auditRepoForFrontDoor returns the repository an app wire or app lift belongs to. The front
// door normally lives at <repo>/go-app; a door built elsewhere is its own audit root, the way
// the earlier audit entries were placed.
func auditRepoForFrontDoor(frontDoor string) string {
	abs, err := filepath.Abs(frontDoor)
	if err != nil {
		return frontDoor
	}
	if filepath.Base(abs) == frontdoor.Dir {
		return filepath.Dir(abs)
	}
	return abs
}
