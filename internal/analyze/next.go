package analyze

import "fmt"

// Next is the recommendation shown by rust-anything's analyze next.
type Next struct {
	About     string   `json:"about"`
	Why       string   `json:"why"`
	Undecided []string `json:"undecided,omitempty"`
	LookAt    []string `json:"look_at,omitempty"`
	Plan      *Plan    `json:"plan,omitempty"`
}

// Advice returns the remediation sentence for a check.
func Advice(check Check) string {
	switch check {
	case CheckParse:
		return "Fix the parse errors and rerun analyze before relying on the export list."
	case CheckNameCollision:
		return "Rename one export. If they are in separate files, you can bridge a file alone."
	case CheckBlocked:
		return "Resolve the blocker or isolate this dependency behind a data-only interface."
	case CheckKeep:
		return "Keep the host code in place and isolate a call with plain inputs and outputs."
	case CheckUnresolved:
		return "Resolve the missing imports and check the dependency order again."
	case CheckOutsideScope:
		return "Include the omitted runtime imports or document how they will stay in the host."
	case CheckWorkspace:
		return "Locate the imported workspace entry point and verify its contract first."
	case CheckUnknownPackage:
		return "Verify the external package boundary before choosing a Rust replacement."
	case CheckCycle:
		return "Trace one entry through the cycle and test that boundary before splitting it."
	case CheckState:
		return "Check for shared state on this path. Compare repeated calls and a fresh run."
	case CheckClockOrRandom:
		return "Check for time or randomness on this path. Pin those inputs before recording."
	case CheckConcurrency:
		return "Check concurrent access and verify ordering under repeated runs."
	case CheckMutation:
		return "Compare arguments after each call as well as the return value."
	case CheckStdout:
		return "Capture and compare stdout. Check constructor output separately from class replay."
	case CheckCaution:
		return "Review this dependency's risks before relying on it."
	}
	return ""
}

// FormatNext renders a compact sentence for a recommendation.
func FormatNext(n Next) string {
	return fmt.Sprintf("%s: %s", n.About, n.Why)
}
