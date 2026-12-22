package main

import (
	"fmt"
	"path/filepath"
	"strconv"

	"github.com/XiaoBinGan/golang-anything/internal/audit"
	"github.com/XiaoBinGan/golang-anything/internal/diff"
	"github.com/XiaoBinGan/golang-anything/internal/frontdoor"
	"github.com/XiaoBinGan/golang-anything/internal/fuzz"
)

// gateBaseChecks lists the checks a Go gate run has already decided by the time the recorded
// cases are compared: whether they matched, whether a known difference went stale, and whether
// a known failure now passes. The names follow the upstream gate's check names so one audit log
// reads the same for either tool.
func gateBaseChecks(out diff.Outcome, staleKnown int) []audit.GateCheck {
	return []audit.GateCheck{
		{Name: "behavior", Passed: out.Cases > 0 && out.Matched+out.KnownFailing == out.Cases},
		{Name: "known diffs", Passed: staleKnown == 0},
		{Name: "known failures", Passed: len(out.Fixed) == 0},
	}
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

// recordGateAudit writes one gate entry through the upstream-shaped audit writer. A crate with
// no manifest has no audit repository and the writer records nothing, leaving the gate result
// unchanged.
func recordGateAudit(crate string, out diff.Outcome, checks []audit.GateCheck, heldOut *audit.HeldOutCounts, notes []string, passed bool) {
	audit.Gate(crate, audit.GateOutcome{
		Passed:  passed,
		Checks:  checks,
		Cases:   &audit.Count{Matched: out.Matched, Total: out.Cases},
		HeldOut: heldOut,
		Notes:   notes,
	})
}

// heldOutCounts turns the Go fuzz run into the counts the audit's held-out field carries. The
// Go fuzz runner has no explored/perturbed classes, so those stay zero rather than being
// invented.
func heldOutCounts(requested int, res fuzz.Result) *audit.HeldOutCounts {
	var seed uint64
	if res.Seed > 0 {
		seed = uint64(res.Seed)
	}
	compared := res.Calls - res.Skipped
	accepted := res.Matched
	if accepted < 0 {
		accepted = 0
	}
	if accepted > compared {
		accepted = compared
	}
	return &audit.HeldOutCounts{
		Requested: requested,
		Seed:      seed,
		Fresh:     compared,
		Accepted:  accepted,
		Failed:    compared - accepted,
	}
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
