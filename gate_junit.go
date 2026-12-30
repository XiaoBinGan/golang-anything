package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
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
			Name: check.Name, Passed: check.Passed, Skipped: check.Skipped,
			Detail: check.Detail, Fix: check.Fix,
		})
	}
	return junit.FromGateChecks(converted)
}

// readGateJUnitJSON reads at most one byte beyond the accepted report size. The converter
// rejects that extra byte; a huge file never has to fit in memory first.
func readGateJUnitJSON(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, gateJUnitLimit+1))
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
	// JSON whitespace is ASCII. bytes.TrimSpace would also discard non-JSON Unicode spaces
	// and could let a report through that a strict JSON reader rejects.
	trimmed := bytes.Trim(raw, " \t\r\n")
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, false, fmt.Errorf("is not diff/gate JSON: expected a JSON object")
	}
	if !json.Valid(trimmed) {
		return nil, false, fmt.Errorf("is not diff/gate JSON: invalid JSON")
	}
	if err := rejectDuplicateJSONKeys(trimmed); err != nil {
		return nil, false, fmt.Errorf("invalid or incomplete gate JSON")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &fields); err != nil {
		return nil, false, fmt.Errorf("is not diff/gate JSON: invalid JSON")
	}
	if schemaRaw, ok := fields["schema"]; ok {
		schema, ok := strictJSONString(schemaRaw)
		if !ok || schema != state.Schema("gate") {
			return nil, false, fmt.Errorf("expected gate JSON from `gate --json`")
		}
		if err := validateGateJSONShape(fields); err != nil {
			return nil, true, err
		}
		var saved lastGateResult
		if err := json.Unmarshal(trimmed, &saved); err != nil {
			return nil, true, fmt.Errorf("invalid or incomplete gate JSON")
		}
		checks, err := validateGateReport(saved)
		if err != nil {
			return nil, true, err
		}
		return junit.FromGateChecks(checks), true, nil
	}
	// A Go diff outcome has no schema. Recognize it by its own required fields rather than
	// turning any schema-less object (including an arbitrary partial gate report) into an
	// empty test suite.
	if _, ok := fields["cases"]; !ok {
		return nil, false, fmt.Errorf("is not diff/gate JSON: expected a diff outcome")
	}
	if _, ok := fields["mismatches"]; !ok {
		return nil, false, fmt.Errorf("is not diff/gate JSON: expected a diff outcome")
	}
	var legacy diff.Outcome
	if err := json.Unmarshal(trimmed, &legacy); err != nil {
		return nil, false, fmt.Errorf("is not diff/gate JSON: %w", err)
	}
	return junit.FromDiff(legacy), false, nil
}

// validateGateJSONShape checks the required fields and their JSON types before the forgiving
// Go decoder sees them. In particular, encoding/json accepts null for required maps, slices
// and strings, and missing numeric fields become zero; none of those are complete reports.
func validateGateJSONShape(fields map[string]json.RawMessage) error {
	for _, key := range []string{"schema", "at", "port", "passed", "failed", "notes", "comparison", "checks"} {
		if _, ok := fields[key]; !ok {
			return fmt.Errorf("invalid or incomplete gate JSON")
		}
	}
	for _, key := range []string{"schema", "at", "port"} {
		if _, ok := strictJSONString(fields[key]); !ok {
			return fmt.Errorf("invalid or incomplete gate JSON")
		}
	}
	if _, ok := strictJSONBool(fields["passed"]); !ok {
		return fmt.Errorf("invalid or incomplete gate JSON")
	}
	if _, ok := strictJSONStringArray(fields["failed"]); !ok {
		return fmt.Errorf("invalid or incomplete gate JSON")
	}
	if _, ok := strictJSONStringArray(fields["notes"]); !ok {
		return fmt.Errorf("invalid or incomplete gate JSON")
	}
	if _, ok := strictJSONObject(fields["comparison"]); !ok {
		return fmt.Errorf("invalid or incomplete gate JSON")
	}
	checks, ok := strictJSONArray(fields["checks"])
	if !ok || len(checks) == 0 {
		return fmt.Errorf("invalid or incomplete gate JSON")
	}
	for _, raw := range checks {
		check, ok := strictJSONObject(raw)
		if !ok {
			return fmt.Errorf("invalid or incomplete gate JSON")
		}
		if _, ok := strictJSONString(check["name"]); !ok {
			return fmt.Errorf("invalid or incomplete gate JSON")
		}
		if _, ok := strictJSONBool(check["passed"]); !ok {
			return fmt.Errorf("invalid or incomplete gate JSON")
		}
		if _, ok := strictJSONString(check["detail"]); !ok {
			return fmt.Errorf("invalid or incomplete gate JSON")
		}
		if raw, ok := check["fix"]; ok && !isJSONNull(raw) {
			if _, ok := strictJSONString(raw); !ok {
				return fmt.Errorf("invalid or incomplete gate JSON")
			}
		}
		if raw, ok := check["skipped"]; ok {
			if _, ok := strictJSONBool(raw); !ok {
				return fmt.Errorf("invalid or incomplete gate JSON")
			}
		}
		if raw, ok := check["outcome"]; ok {
			if _, ok := strictJSONString(raw); !ok {
				return fmt.Errorf("invalid or incomplete gate JSON")
			}
		}
	}
	if raw, ok := fields["progress"]; ok && !isJSONNull(raw) {
		if err := validateProgressJSONShape(raw); err != nil {
			return err
		}
	}
	if raw, ok := fields["behavior"]; ok && !isJSONNull(raw) {
		if err := validateGateCountJSONShape(raw); err != nil {
			return err
		}
	}
	if raw, ok := fields["held_out"]; ok && !isJSONNull(raw) {
		if err := validateHeldOutJSONShape(raw); err != nil {
			return err
		}
	}
	return nil
}

func validateProgressJSONShape(raw json.RawMessage) error {
	progress, ok := strictJSONObject(raw)
	if !ok {
		return fmt.Errorf("invalid or incomplete gate JSON")
	}
	for _, key := range []string{"passing", "known_failing", "failing", "total"} {
		if _, ok := strictNonNegativeInt(progress[key]); !ok {
			return fmt.Errorf("invalid or incomplete gate JSON")
		}
	}
	if raw, ok := progress["listed"]; ok {
		if _, ok := strictNonNegativeInt(raw); !ok {
			return fmt.Errorf("invalid or incomplete gate JSON")
		}
	}
	if raw, ok := progress["fixed"]; ok {
		if isJSONNull(raw) {
			return fmt.Errorf("invalid or incomplete gate JSON")
		}
		fixed, ok := strictJSONArray(raw)
		if !ok {
			return fmt.Errorf("invalid or incomplete gate JSON")
		}
		for _, raw := range fixed {
			entry, ok := strictJSONObject(raw)
			if !ok {
				return fmt.Errorf("invalid or incomplete gate JSON")
			}
			if _, ok := strictNonNegativeInt(entry["line"]); !ok {
				return fmt.Errorf("invalid or incomplete gate JSON")
			}
			if _, ok := strictJSONString(entry["entry"]); !ok {
				return fmt.Errorf("invalid or incomplete gate JSON")
			}
		}
	}
	return nil
}

func validateGateCountJSONShape(raw json.RawMessage) error {
	count, ok := strictJSONObject(raw)
	if !ok {
		return fmt.Errorf("invalid or incomplete gate JSON")
	}
	for _, key := range []string{"matched", "total"} {
		if _, ok := strictNonNegativeInt(count[key]); !ok {
			return fmt.Errorf("invalid or incomplete gate JSON")
		}
	}
	return nil
}

func validateHeldOutJSONShape(raw json.RawMessage) error {
	heldOut, ok := strictJSONObject(raw)
	if !ok {
		return fmt.Errorf("invalid or incomplete gate JSON")
	}
	if _, ok := strictJSONUint64(heldOut["seed"]); !ok {
		return fmt.Errorf("invalid or incomplete gate JSON")
	}
	for _, key := range []string{"requested", "fresh", "explored", "perturbed", "accepted", "failed", "ill_typed"} {
		if _, ok := strictNonNegativeInt(heldOut[key]); !ok {
			return fmt.Errorf("invalid or incomplete gate JSON")
		}
	}
	return nil
}

func strictJSONObject(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, false
	}
	var value map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return nil, false
	}
	return value, true
}

func strictJSONArray(raw json.RawMessage) ([]json.RawMessage, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, false
	}
	var value []json.RawMessage
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return nil, false
	}
	return value, true
}

func strictJSONString(raw json.RawMessage) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '"' {
		return "", false
	}
	var value string
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return "", false
	}
	return value, true
}

func strictJSONStringArray(raw json.RawMessage) ([]string, bool) {
	items, ok := strictJSONArray(raw)
	if !ok {
		return nil, false
	}
	values := make([]string, 0, len(items))
	for _, item := range items {
		value, ok := strictJSONString(item)
		if !ok {
			return nil, false
		}
		values = append(values, value)
	}
	return values, true
}

func strictJSONBool(raw json.RawMessage) (bool, bool) {
	switch string(bytes.TrimSpace(raw)) {
	case "true":
		return true, true
	case "false":
		return false, true
	default:
		return false, false
	}
}

func strictNonNegativeInt(raw json.RawMessage) (int, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] < '0' || trimmed[0] > '9' {
		return 0, false
	}
	var value int
	if err := json.Unmarshal(trimmed, &value); err != nil || value < 0 {
		return 0, false
	}
	return value, true
}

func strictJSONUint64(raw json.RawMessage) (uint64, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] < '0' || trimmed[0] > '9' {
		return 0, false
	}
	var value uint64
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return 0, false
	}
	return value, true
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// validateGateReport checks the invariants a complete saved verdict must satisfy before JUnit
// can claim it is the gate's result: a non-empty stamp, unique check names, `failed` exactly
// matching the failed checks, and progress counts that agree with `passed` and `behavior`.
// Check-set requirements that name one language's tools are intentionally not copied here:
// Go gate reports have their own check family, and the converter must not reject one tool's
// complete verdict for lacking another tool's checks.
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
		if check.Skipped && !check.Passed {
			return nil, fmt.Errorf("invalid gate check state")
		}
		if seen[check.Name] {
			return nil, fmt.Errorf("duplicate gate check")
		}
		seen[check.Name] = true
		if !check.Passed {
			failed = append(failed, check.Name)
			failedSet[check.Name] = true
		}
		checks = append(checks, junit.GateCheck{
			Name: check.Name, Passed: check.Passed, Skipped: check.Skipped,
			Detail: check.Detail, Fix: check.Fix,
		})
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
		if !seen["api"] || !seen["behavior"] {
			return nil, fmt.Errorf("gate progress disagrees with replay")
		}
		if p.Passing < 0 || p.KnownFailing < 0 || p.Failing < 0 || p.Total <= 0 || p.Listed < 0 || p.Listed < len(p.Fixed) {
			return nil, fmt.Errorf("gate progress disagrees with replay")
		}
		total, ok := gateCountSum(p.Passing, p.KnownFailing, p.Failing)
		if !ok || total != p.Total {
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
			if saved.Behavior.Matched < 0 || saved.Behavior.Total < 0 ||
				saved.Behavior.Matched != p.Passing || saved.Behavior.Total != p.Total {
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
		total, totalOK := gateCountSum(h.Fresh, h.Explored, h.Perturbed)
		outcomes, outcomesOK := gateCountSum(h.Failed, h.Accepted)
		if !seen["held-out"] || h.Requested <= 0 || h.Fresh < 0 || h.Explored < 0 || h.Perturbed < 0 ||
			h.Failed < 0 || h.Accepted < 0 || !totalOK || !outcomesOK || outcomes > total {
			return nil, fmt.Errorf("held-out counts disagree with the gate")
		}
		if h.Failed > 0 && !failedSet["held-out"] {
			return nil, fmt.Errorf("held-out counts disagree with the gate")
		}
		if total == 0 && failedSet["held-out"] {
			return nil, fmt.Errorf("held-out counts disagree with the gate")
		}
	}
	return checks, nil
}

// gateCountSum adds non-negative counts without wrapping through the platform integer width.
func gateCountSum(values ...int) (int, bool) {
	maxInt := int(^uint(0) >> 1)
	total := 0
	for _, value := range values {
		if value < 0 || total > maxInt-value {
			return 0, false
		}
		total += value
	}
	return total, true
}
