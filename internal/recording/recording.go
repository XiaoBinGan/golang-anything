// Package recording ports the recorded-case wire contract, source provenance, and known-difference
// helpers from rust-anything's src/recording.rs.
//
// A recording is a JSONL stream of cases. Each case records either one function answer or one class
// scenario, and may carry a "from" object saying where the call came from. These helpers validate
// the fields a recorder may write, stamp and label sources without re-encoding the rest of a case
// line, and read and match the reviewed exceptions in known-diffs.jsonl.
package recording

import (
	"fmt"
	"sort"
	"strings"
)

const (
	// RecordedFromFile is the recording's manifest of the original source it was made from.
	RecordedFromFile = "recorded-from.json"
	// KnownDiffsFile lists cases where a port intentionally differs from the original.
	KnownDiffsFile = "known-diffs.jsonl"
	// CaseSourceField is the key on a case line that says where the case came from.
	CaseSourceField = "from"
	// SourcesKeptField is set in RecordedFromFile when a recording marks every non-generated case
	// with CaseSourceField.
	SourcesKeptField = "sources"

	sourceGenerated = "generated"
	sourceUnknown   = "unknown"
)

// caseFields are the top-level fields a recorder may write on a line of cases.jsonl, in any
// language and any recording version: function inputs, class scenarios, Python's pre-call
// snapshot, each outcome form, side effects, and CaseSourceField.
var caseFields = [...]string{
	"fn",
	"args",
	"kwargs",
	"python_initialized",
	"class",
	"ctor",
	"calls",
	"results",
	"state",
	"ok",
	"error",
	"error_type",
	"error_base",
	"post",
	"args_after",
	"kwargs_after",
	"stdout",
	"stdout_empty",
	"output",
	"panic",
	"sentinel",
	"sentinel_placeholder",
	"missing",
	CaseSourceField,
}

// stepFields are the fields a single step in a class scenario's results may contain.
var stepFields = [...]string{"ok", "error", "error_type", "error_base"}

// CaseFields returns the top-level fields a recorder may write on a case line.
func CaseFields() []string {
	return append([]string(nil), caseFields[:]...)
}

// StepFields returns the fields a class scenario's result step may contain.
func StepFields() []string {
	return append([]string(nil), stepFields[:]...)
}

// UnknownCaseField returns the first field no recorder writes, as "`name`" or
// "`results[2].name`". A misspelled field is never compared, so a case carrying one would check
// less than it appears to. The empty string means every field is known.
func UnknownCaseField(value map[string]any) string {
	if field, ok := firstUnknown(value, caseFields[:]); ok {
		return "`" + field + "`"
	}
	results, _ := value["results"].([]any)
	for n, raw := range results {
		step, _ := raw.(map[string]any)
		if field, ok := firstUnknown(step, stepFields[:]); ok {
			return fmt.Sprintf("`results[%d].%s`", n, field)
		}
	}
	return ""
}

// firstUnknown picks the lexicographically first unknown key so diagnostics are deterministic.
func firstUnknown(value map[string]any, allowed []string) (string, bool) {
	known := make(map[string]bool, len(allowed))
	for _, field := range allowed {
		known[field] = true
	}
	var unknown []string
	for field := range value {
		if !known[field] {
			unknown = append(unknown, field)
		}
	}
	if len(unknown) == 0 {
		return "", false
	}
	sort.Strings(unknown)
	return unknown[0], true
}

// UnknownFieldMessage explains a field returned by UnknownCaseField.
func UnknownFieldMessage(field string) string {
	return fmt.Sprintf(
		"unknown field %s: no recorder writes it, so it is never compared (a typo, or a "+
			"recording from a newer rust-anything: update it)",
		field,
	)
}

// FunctionResult reports whether a function case has exactly one of the outcomes `ok`, `error`,
// or `panic`. A present key counts even when its value is null.
func FunctionResult(value map[string]any) bool {
	count := 0
	for _, field := range [...]string{"ok", "error", "panic"} {
		if _, present := value[field]; present {
			count++
		}
	}
	return count == 1
}

// ValidMethodCall reports whether a class scenario call has a non-blank method name and an
// argument array. Recording and schedule verification apply the same input contract.
func ValidMethodCall(call map[string]any) bool {
	method, ok := call["method"].(string)
	if !ok || strings.TrimSpace(method) == "" {
		return false
	}
	_, ok = call["args"].([]any)
	return ok
}

// ClassSchedule reports whether a class case has a constructor argument array and a calls array
// whose every entry is a valid method call.
func ClassSchedule(value map[string]any) bool {
	if _, ok := value["ctor"].([]any); !ok {
		return false
	}
	calls, ok := value["calls"].([]any)
	if !ok {
		return false
	}
	for _, raw := range calls {
		call, _ := raw.(map[string]any)
		if !ValidMethodCall(call) {
			return false
		}
	}
	return true
}

// AcceptedLine formats the line `diff` prints when known-diffs.jsonl entries accept some cases:
// those cases are not counted as exact matches. The accepted count is clamped only in the number
// of exact matches; the line still reports every accepted case.
func AcceptedLine(passed, total, accepted int) string {
	exact := passed - accepted
	if exact < 0 {
		exact = 0
	}
	kind := "known differences"
	if accepted == 1 {
		kind = "a known difference"
	}
	return fmt.Sprintf(
		"%d/%d cases match exactly, %d more accepted as %s (%s)",
		exact,
		total,
		accepted,
		kind,
		KnownDiffsFile,
	)
}
