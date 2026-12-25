package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/XiaoBinGan/golang-anything/internal/audit"
	"github.com/XiaoBinGan/golang-anything/internal/diff"
	"github.com/XiaoBinGan/golang-anything/internal/junit"
	"github.com/XiaoBinGan/golang-anything/internal/state"
)

// gateJUnitLimit mirrors upstream gate_junit's bound on a saved report. Refusing an oversized
// input before decoding keeps a corrupt or hostile file from becoming an unbounded CI artifact.
const gateJUnitLimit = 8 << 20

// gateJUnitForChecks renders the same one-testcase-per-check report as `gate --junit-from`,
// straight from the verdict this run just assembled. Writing the checks rather than only the
// recorded function names keeps `--junit-out` complete even when an early check failed.
func gateJUnitForChecks(checks []audit.GateCheck) []byte {
	converted := make([]junit.GateCheck, 0, len(checks))
	for _, check := range checks {
		converted = append(converted, junit.GateCheck{
			Name: check.Name, Passed: check.Passed, Detail: check.Detail, Fix: check.Fix,
		})
	}
	return junit.FromGateChecks(converted)
}

// gateJUnitFromJSON accepts the complete `gate --json` verdict and, for compatibility with
// saved diff output and earlier Go versions, a diff Outcome. A gate verdict is validated as a
// whole before any XML is emitted; the legacy diff shape keeps its existing one-case-per-call
// report. The bool reports whether the input was a complete gate verdict.
func gateJUnitFromJSON(raw []byte) (report []byte, completeGate bool, err error) {
	if len(raw) > gateJUnitLimit {
		return nil, false, fmt.Errorf("gate JSON exceeds 8 MiB")
	}
	raw = bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
	if !utf8.Valid(raw) {
		return nil, false, fmt.Errorf("expected gate JSON in UTF-8")
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, false, fmt.Errorf("is not diff/gate JSON: expected a JSON object")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &fields); err != nil {
		return nil, false, fmt.Errorf("is not diff/gate JSON: %w", err)
	}
	if schemaRaw, ok := fields["schema"]; ok {
		var schema string
		if json.Unmarshal(schemaRaw, &schema) == nil && schema == state.Schema("gate") {
			var saved lastGateResult
			if err := json.Unmarshal(trimmed, &saved); err != nil {
				return nil, true, fmt.Errorf("invalid or incomplete gate JSON: %w", err)
			}
			checks, err := validateGateReport(saved)
			if err != nil {
				return nil, true, err
			}
			return junit.FromGateChecks(checks), true, nil
		}
	}
	var legacy diff.Outcome
	if err := json.Unmarshal(trimmed, &legacy); err != nil {
		return nil, false, fmt.Errorf("is not diff/gate JSON: %w", err)
	}
	return junit.FromDiff(legacy), false, nil
}

// validateGateReport checks the invariants a complete saved verdict must satisfy before JUnit
// can claim it is the gate's result: a non-empty stamp, unique check names, `failed` exactly
// matching the failed checks, and progress counts that agree with `passed` and `behavior`.
func validateGateReport(saved lastGateResult) ([]junit.GateCheck, error) {
	if saved.Schema != state.Schema("gate") {
		return nil, fmt.Errorf("expected gate JSON from `gate --json`")
	}
	if strings.TrimSpace(saved.At) == "" || strings.TrimSpace(saved.Port) == "" {
		return nil, fmt.Errorf("incomplete gate stamp")
	}
	if len(saved.Checks) == 0 {
		return nil, fmt.Errorf("gate verdict has no checks")
	}
	seen := map[string]bool{}
	failedSet := map[string]bool{}
	failed := make([]string, 0)
	checks := make([]junit.GateCheck, 0, len(saved.Checks))
	for _, check := range saved.Checks {
		if check.Name == "" || strings.TrimSpace(check.Name) != check.Name ||
			strings.ContainsFunc(check.Name, func(r rune) bool { return unicode.IsControl(r) || r == '\ufffe' || r == '\uffff' }) {
			return nil, fmt.Errorf("invalid gate check name")
		}
		if seen[check.Name] {
			return nil, fmt.Errorf("duplicate gate check %q", check.Name)
		}
		seen[check.Name] = true
		if !check.Passed {
			failed = append(failed, check.Name)
			failedSet[check.Name] = true
		}
		checks = append(checks, junit.GateCheck{Name: check.Name, Passed: check.Passed, Detail: check.Detail, Fix: check.Fix})
	}
	if len(failed) != len(saved.Failed) {
		return nil, fmt.Errorf("gate verdict disagrees with the checks")
	}
	for i := range failed {
		if failed[i] != saved.Failed[i] {
			return nil, fmt.Errorf("gate verdict disagrees with the checks")
		}
	}
	if saved.Passed != (len(saved.Failed) == 0) {
		return nil, fmt.Errorf("gate verdict disagrees with the checks")
	}
	if saved.Progress != nil {
		p := saved.Progress
		if p.Passing < 0 || p.KnownFailing < 0 || p.Failing < 0 || p.Total <= 0 || p.Listed < 0 || p.Listed < len(p.Fixed) {
			return nil, fmt.Errorf("gate progress disagrees with replay")
		}
		if p.Passing+p.KnownFailing+p.Failing != p.Total {
			return nil, fmt.Errorf("gate progress disagrees with replay")
		}
		if (p.Failing > 0) != failedSet["behavior"] {
			return nil, fmt.Errorf("gate progress disagrees with replay")
		}
		if p.KnownFailing > 0 && saved.HeldOut != nil {
			return nil, fmt.Errorf("gate progress disagrees with replay")
		}
		if p.Listed > 0 && !seen["known failures"] {
			return nil, fmt.Errorf("gate progress disagrees with replay")
		}
		if len(p.Fixed) > 0 && !failedSet["known failures"] {
			return nil, fmt.Errorf("gate progress disagrees with replay")
		}
		for _, fixed := range p.Fixed {
			if fixed.Line <= 0 || strings.TrimSpace(fixed.Entry) == "" {
				return nil, fmt.Errorf("gate progress disagrees with replay")
			}
		}
		if saved.Behavior != nil {
			if saved.Behavior.Matched != p.Passing || saved.Behavior.Total != p.Total {
				return nil, fmt.Errorf("gate progress disagrees with behavior counts")
			}
		}
	} else if saved.Behavior != nil {
		b := saved.Behavior
		if !seen["api"] || b.Total <= 0 || b.Matched < 0 || b.Matched > b.Total || (b.Matched < b.Total) != failedSet["behavior"] {
			return nil, fmt.Errorf("behavior counts disagree with replay")
		}
	}
	if saved.HeldOut != nil {
		h := saved.HeldOut
		total := h.Fresh + h.Explored + h.Perturbed
		if !seen["held-out"] || h.Requested == 0 || h.Failed < 0 || h.Accepted < 0 || h.Failed+h.Accepted > total {
			return nil, fmt.Errorf("held-out counts disagree with the gate")
		}
	}
	return checks, nil
}
