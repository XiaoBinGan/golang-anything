// This file ports the case-line aggregation half of upstream
// src/obligations/evidence/unit.rs: which recorded unit cases actually call a function, construct
// a class, or call an aligned method, and which manifest exports still have no case. The manifest
// reader, index, verdicts and error-path reachability stay outside this bounded port; callers
// supply the already-read manifest exports/classes and unit cases.

package obligations

import (
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/recording"
	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

// evidenceUnitJSOnly is an export the bridge kept in the original, with its reason.
type evidenceUnitJSOnly struct {
	Name   string
	File   string
	Reason string
}

// evidenceUnitManifest is the part of a bridge manifest the unit evidence rules read. Unit is the
// source file or folder the unit covers; JSOnly is the list of exports deliberately left in the
// original. Root, when set, lets TypeScript export aliases resolve against original source text.
type evidenceUnitManifest struct {
	Unit     string
	Language Language
	Root     string
	JSOnly   []evidenceUnitJSOnly
	Exports  []ts.ExportedFn
	Classes  []ts.ExportedClass
}

// evidenceUnitUncased is an export the manifest lists without a recorded case.
type evidenceUnitUncased struct {
	ID   string
	Name string
}

// evidenceUnitIsCall reports whether a case names key as name and carries a valid recorded
// outcome. A case without an ok/error/panic result or a class case whose results do not line up
// with its calls exercises nothing.
func evidenceUnitIsCall(value map[string]any, key, name string) bool {
	got, ok := value[key].(string)
	return ok && got == name && recording.OutcomeProblem(value) == ""
}

// evidenceUnitCalls reports whether a class case calls method, by its bare or full name.
func evidenceUnitCalls(value map[string]any, method, full string) bool {
	calls, ok := value["calls"].([]any)
	if !ok {
		return false
	}
	for _, raw := range calls {
		call, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		got, ok := call["method"].(string)
		if ok && (got == method || got == full) {
			return true
		}
	}
	return false
}

// evidenceUnitAligned reports whether the constructor reached the calls: the case is a valid
// outcome and its first result has an ok member. When the constructor failed, the later results
// cannot be attributed to the recorded calls.
func evidenceUnitAligned(value map[string]any) bool {
	if recording.OutcomeProblem(value) != "" {
		return false
	}
	results, ok := value["results"].([]any)
	if !ok || len(results) == 0 {
		return false
	}
	first, ok := results[0].(map[string]any)
	if !ok {
		return false
	}
	_, ok = first["ok"]
	return ok
}

// evidenceUnitFnCaseLines returns the lines of cases that validly call the function name.
func evidenceUnitFnCaseLines(cases []evidenceUnitCase, name string) []int {
	lines := make([]int, 0)
	for _, unitCase := range cases {
		if evidenceUnitIsCall(unitCase.Value, "fn", name) {
			lines = append(lines, unitCase.Line)
		}
	}
	return lines
}

// evidenceUnitClassCaseLines returns the lines of cases that validly construct the class name.
func evidenceUnitClassCaseLines(cases []evidenceUnitCase, name string) []int {
	lines := make([]int, 0)
	for _, unitCase := range cases {
		if evidenceUnitIsCall(unitCase.Value, "class", name) {
			lines = append(lines, unitCase.Line)
		}
	}
	return lines
}

// evidenceUnitMethodCaseLines returns the lines of class cases that call method (or its full
// entry name), split into those whose results line up with the calls and those that call it
// without knowing which result belongs to which call.
func evidenceUnitMethodCaseLines(cases []evidenceUnitCase, class, method, entryName string) ([]int, []int) {
	linedUp := make([]int, 0)
	off := make([]int, 0)
	for _, unitCase := range cases {
		if !evidenceUnitIsCall(unitCase.Value, "class", class) ||
			!evidenceUnitCalls(unitCase.Value, method, entryName) {
			continue
		}
		if evidenceUnitAligned(unitCase.Value) {
			linedUp = append(linedUp, unitCase.Line)
		} else {
			off = append(off, unitCase.Line)
		}
	}
	return linedUp, off
}

// evidenceUnitExportID is upstream obligations::export_id.
func evidenceUnitExportID(file, name string) string {
	return "export:" + strings.ReplaceAll(file, "\\", "/") + "#" + name
}

// evidenceUnitExportsWithoutCase returns the manifest's functions, classes and methods that have
// no recorded case that exercises them. Cases are judged by the same line rules as the evidence.
func evidenceUnitExportsWithoutCase(manifest evidenceUnitManifest, cases []evidenceUnitCase) []evidenceUnitUncased {
	out := make([]evidenceUnitUncased, 0)
	push := func(file, name string) {
		out = append(out, evidenceUnitUncased{
			ID:   evidenceUnitExportID(file, name),
			Name: name,
		})
	}
	for _, fn := range manifest.Exports {
		if len(evidenceUnitFnCaseLines(cases, fn.Name)) == 0 {
			push(fn.File, fn.Name)
		}
	}
	for _, class := range manifest.Classes {
		if len(evidenceUnitClassCaseLines(cases, class.Name)) == 0 {
			push(class.File, class.Name)
		}
		for _, methodEntry := range class.Methods {
			method := strings.TrimPrefix(methodEntry.Name, class.Name+".")
			linedUp, _ := evidenceUnitMethodCaseLines(cases, class.Name, method, methodEntry.Name)
			if len(linedUp) == 0 {
				push(class.File, class.Name+"."+method)
			}
		}
	}
	return out
}
