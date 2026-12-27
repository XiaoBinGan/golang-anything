package recording

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// CasesFile is the recording's line-per-case file checked by InspectCases.
const CasesFile = "cases.jsonl"

// KindCAbi is the manifest kind of a drop-in C replacement: an `extern "C"` unit with a C ABI.
const KindCAbi = "c-abi"

// CaseLine is one nonblank line of a recording and its one-based physical line number.
type CaseLine struct {
	Number int
	Text   string
}

// CaseLines returns the nonblank lines of a recording with their one-based physical line
// numbers. Only a leading BOM is ignored; each returned line keeps its text as written, without
// the line ending. Fingerprints and change checks use the original text, not these lines.
func CaseLines(text string) []CaseLine {
	text = strings.TrimPrefix(text, "\ufeff")
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	out := make([]CaseLine, 0, len(lines))
	for i, line := range lines {
		line = strings.TrimSuffix(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		out = append(out, CaseLine{Number: i + 1, Text: line})
	}
	return out
}

// InspectionManifest is the part of a unit manifest that InspectCases needs: the recording's
// language, its bridge kind, and the names of its exported functions and classes.
type InspectionManifest struct {
	Language Language
	Kind     string
	Exports  []string
	Classes  []string
}

// Verification is what inspecting a recording found. Problems fail the recording; Notes say
// something the verdict must carry although it does not fail it. Cases counts every nonblank
// case line, including the ones that are invalid. Generated and Dropped are the counts
// recorded-from.json saved, and Legacy says the recording is marked as one made before
// fingerprints, so the stale and edited-recording checks did not run.
type Verification struct {
	Problems  []string
	Notes     []string
	Cases     int
	Generated *uint64
	Dropped   *uint64
	Legacy    bool
	// minimized is the receipt of a minimized recording, present only when the recorded lines
	// are intact and the receipt names their current case hash. MinimizedFrom decides whether
	// it may be credited.
	minimized *Minimization
}

// OK reports whether inspecting the recording found no problem.
func (v Verification) OK() bool { return len(v.Problems) == 0 }

// Refusal joins the problems as one error text for a command that refuses to go on.
func (v Verification) Refusal() string { return strings.Join(v.Problems, "\n") }

// InspectCases validates every nonblank line of cases.jsonl, even lines appended after record
// saved its fingerprint, and counts every line. Only valid cases count towards per-export
// coverage. Diagnostics are limited to three, but the remaining lines are still read for the
// count and coverage. dir appears only in the hint for an export without a case.
//
// A python_initialized snapshot is accepted only in a Python recording. It must follow the
// scenario it supplements: function args/kwargs, a class constructor, or canonical zero-based
// method indices whose calls are all present and did not run after a throwing constructor.
func InspectCases(text string, manifest InspectionManifest, perExport bool, dir string) Verification {
	var v Verification
	haveFn := map[string]bool{}
	haveClass := map[string]bool{}
	for _, row := range CaseLines(text) {
		v.Cases++
		fields := map[string]any{}
		problem := ""
		decoded, err := decodeJSONValue([]byte(row.Text))
		if err != nil {
			problem = "invalid JSON"
		} else {
			if object, ok := decoded.(map[string]any); ok {
				fields = object
			}
			if field := UnknownCaseField(fields); field != "" {
				problem = UnknownFieldMessage(field)
			} else if _, has := fields["python_initialized"]; has && manifest.Language != LangPython {
				problem = "python_initialized requires a Python recording"
			} else if outcome := OutcomeProblem(fields); outcome != "" {
				problem = outcome
			} else if _, present := fields["python_initialized"]; present {
				if scenario, err := parseJSONNode([]byte(row.Text)); err == nil &&
					!pythonInitializedOrderOK(scenario) {
					problem = "python_initialized must match the original arguments and preserve each imported " +
						"class and module (requires a loaded dataclass)"
				}
			}
		}
		if problem != "" {
			if len(v.Problems) < 3 {
				v.Problems = append(v.Problems, fmt.Sprintf("%s line %d: %s", CasesFile, row.Number, problem))
			}
			continue
		}
		if !perExport {
			continue
		}
		if name, ok := fields["fn"].(string); ok {
			if manifest.Kind != KindCAbi || !CNotRerun(fields) {
				haveFn[name] = true
			}
		} else if name, ok := fields["class"].(string); ok {
			haveClass[name] = true
		}
	}
	if perExport && v.Cases > 0 {
		missing := make([]string, 0)
		for _, name := range manifest.Exports {
			if !haveFn[name] {
				missing = append(missing, name)
			}
		}
		for _, name := range manifest.Classes {
			if !haveClass[name] {
				missing = append(missing, name)
			}
		}
		if len(missing) > 0 {
			kind := "recorded"
			if manifest.Kind == KindCAbi {
				kind = "replayable C"
			}
			v.Problems = append(v.Problems, fmt.Sprintf(
				"no %s case for %s: a port nothing checks proves nothing; give inputs with "+
					"`rust-anything record %s --inputs <file>`, or keep the function in the original",
				kind, strings.Join(missing, ", "), dir,
			))
		}
	}
	return v
}

// OutcomeProblem reports why a recorded case is not a valid outcome, or the empty string when it
// is valid. A function case needs a name, an argument array, optional keyword arguments as an
// object, and exactly one of `ok`, `error` or `panic`. A class case needs a name, constructor
// arguments, valid method calls, and one result per step that ran. A sentinel placeholder needs
// a named function error, a nonempty sentinel and a true flag.
func OutcomeProblem(value map[string]any) string {
	if problem := validatePythonInitialized(value); problem != "" {
		return problem
	}
	if flag, present := value["sentinel_placeholder"]; present {
		_, errIsString := value["error"].(string)
		_, fnIsString := value["fn"].(string)
		sentinel, sentinelIsString := value["sentinel"].(string)
		if flag != true || !errIsString || !fnIsString || !sentinelIsString || sentinel == "" {
			return "a sentinel placeholder needs a named function error and a true flag"
		}
	}
	fn, fnPresent := value["fn"]
	class, classPresent := value["class"]
	if name, ok := fn.(string); fnPresent && ok && name != "" && !classPresent {
		_, argsArray := value["args"].([]any)
		kwargs, kwargsPresent := value["kwargs"]
		if !argsArray {
			return "a function needs an argument array and any keyword arguments must be an object"
		}
		if kwargsPresent {
			if _, ok := kwargs.(map[string]any); !ok {
				return "a function needs an argument array and any keyword arguments must be an object"
			}
		}
		if !FunctionResult(value) {
			return "expected exactly one of `ok`, `error` or `panic`"
		}
		return ""
	}
	if name, ok := class.(string); classPresent && ok && name != "" && !fnPresent {
		calls, callsArray := value["calls"].([]any)
		results, resultsArray := value["results"].([]any)
		if !callsArray || !resultsArray {
			return "a class case needs `calls` and `results` arrays"
		}
		if !ClassSchedule(value) {
			return "a class needs a constructor argument array and each call needs a method name and argument array"
		}
		if len(results) == 0 {
			return "each class step needs an `ok` value or an `error`"
		}
		for _, result := range results {
			if !classResult(result) {
				return "each class step needs an `ok` value or an `error`"
			}
		}
		ran := len(calls)
		if first, ok := results[0].(map[string]any); ok {
			if _, threw := first["error"]; threw {
				ran = 0
			}
		}
		if len(results) != ran+1 {
			return "class results do not line up with the constructor and calls"
		}
		return ""
	}
	return "expected a case with one function or class name"
}

// classResult reports whether a step has one outcome: `ok` without `error`, or `error` as a
// string or object without `ok`. A class whose constructor throws can have scheduled calls
// with no results, because they never ran.
func classResult(raw any) bool {
	step, ok := raw.(map[string]any)
	if !ok {
		return false
	}
	_, hasOK := step["ok"]
	errorValue, hasError := step["error"]
	if hasOK && !hasError {
		return true
	}
	if hasOK || !hasError {
		return false
	}
	switch errorValue.(type) {
	case string, map[string]any:
		return true
	default:
		return false
	}
}

// CNotRerun reports a C case the C driver cannot compare: the original crashed or returned or
// wrote a pointer outside its inputs. Such a case stays in the recording but does not credit an
// export for which no call can reach the Go port.
func CNotRerun(caseValue map[string]any) bool {
	message, ok := caseValue["error"].(string)
	if !ok {
		return false
	}
	return strings.HasPrefix(message, "crash:") ||
		message == "returns a pointer outside its arguments" ||
		message == "writes a pointer outside its arguments"
}

// pythonDescriptor returns the `$object` descriptor of an imported dataclass, when value is
// exactly a descriptor object: an object with two keys, `attrs` as an object and `$object` with
// exactly `$module` and `name` as strings.
func pythonDescriptor(value any) map[string]any {
	object, ok := value.(map[string]any)
	if !ok || len(object) != 2 {
		return nil
	}
	if _, ok := object["attrs"].(map[string]any); !ok {
		return nil
	}
	descriptor, ok := object["$object"].(map[string]any)
	if !ok || len(descriptor) != 2 {
		return nil
	}
	if _, ok := descriptor["$module"].(string); !ok {
		return nil
	}
	if _, ok := descriptor["name"].(string); !ok {
		return nil
	}
	return descriptor
}

// initializedSlot reports whether a saved argument still denotes the raw one. Only arguments
// containing an imported dataclass are re-encoded: defaults and __post_init__ can change its
// attributes, never its class or module.
func initializedSlot(raw, saved any) bool {
	if descriptor := pythonDescriptor(raw); descriptor != nil {
		other := pythonDescriptor(saved)
		return other != nil && sameJSONValue(descriptor, other)
	}
	switch typed := raw.(type) {
	case []any:
		return initializedArray(typed, saved)
	case map[string]any:
		if len(typed) == 1 {
			if literal, ok := typed["$object"].(map[string]any); ok {
				// A one-key $object escapes a literal dictionary. Only its values, not the
				// dictionary itself, can denote instances.
				savedMap, ok := saved.(map[string]any)
				if !ok || len(savedMap) != 1 {
					return false
				}
				return initializedMap(literal, savedMap["$object"])
			}
		}
		return initializedMap(typed, saved)
	default:
		return sameJSONValue(raw, saved)
	}
}

// initializedMap compares two objects key by key. Go maps do not carry key order, so a saved
// object with the same keys in a different order is accepted here while upstream, which keeps
// JSON key order, refuses it for dictionaries and keyword arguments.
func initializedMap(raw, saved any) bool {
	rawMap, ok := raw.(map[string]any)
	if !ok {
		return false
	}
	savedMap, ok := saved.(map[string]any)
	if !ok || len(rawMap) != len(savedMap) {
		return false
	}
	for key, item := range rawMap {
		other, ok := savedMap[key]
		if !ok || !initializedSlot(item, other) {
			return false
		}
	}
	return true
}

func initializedArray(raw []any, saved any) bool {
	savedArray, ok := saved.([]any)
	if !ok || len(raw) != len(savedArray) {
		return false
	}
	for i, item := range raw {
		if !initializedSlot(item, savedArray[i]) {
			return false
		}
	}
	return true
}

func initializedArgs(raw, saved any) bool {
	rawArray, ok := raw.([]any)
	if !ok {
		return false
	}
	// Compare identical lists once, outside recursive validation.
	return sameListedValue(rawArray, saved) || initializedArray(rawArray, saved)
}

// validatePythonInitialized enforces that a python_initialized snapshot supplements a raw
// scenario and never replaces its identity. It returns the problem, or the empty string.
func validatePythonInitialized(caseValue map[string]any) string {
	snapshot, present := caseValue["python_initialized"]
	if !present {
		return ""
	}
	fields, ok := snapshot.(map[string]any)
	if !ok || len(fields) == 0 {
		return "python_initialized must be a nonempty object"
	}
	_, fnIsString := caseValue["fn"].(string)
	_, fnPresent := caseValue["fn"]
	_, classPresent := caseValue["class"]
	function := fnPresent && fnIsString && !classPresent
	_, classIsString := caseValue["class"].(string)
	_, hasFn := caseValue["fn"]
	class := classIsString && !hasFn
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		saved := fields[key]
		valid := false
		switch key {
		case "args":
			if function {
				valid = initializedArgs(caseValue["args"], saved)
			} else {
				return "unexpected field for this scenario in python_initialized"
			}
		case "kwargs":
			if function {
				valid = initializedMap(caseValue["kwargs"], saved)
			} else {
				return "unexpected field for this scenario in python_initialized"
			}
		case "ctor":
			if class {
				valid = initializedArgs(caseValue["ctor"], saved)
			} else {
				return "unexpected field for this scenario in python_initialized"
			}
		case "calls":
			results, _ := caseValue["results"].([]any)
			constructorOK := true
			if len(results) > 0 {
				if first, ok := results[0].(map[string]any); ok {
					if _, threw := first["error"]; threw {
						constructorOK = false
					}
				}
			}
			if !class || !constructorOK {
				return "unexpected field for this scenario in python_initialized"
			}
			valid = initializedCalls(saved, caseValue["calls"])
		default:
			return "unexpected field for this scenario in python_initialized"
		}
		if !valid {
			return "python_initialized must match the original arguments and preserve each imported " +
				"class and module (requires a loaded dataclass)"
		}
	}
	return ""
}

// initializedCalls checks a saved `calls` snapshot: an object keyed by canonical zero-based
// method indices, each naming a call that exists in the raw scenario.
func initializedCalls(saved, rawCalls any) bool {
	indexed, ok := saved.(map[string]any)
	if !ok || len(indexed) == 0 {
		return false
	}
	calls, _ := rawCalls.([]any)
	indices := make([]string, 0, len(indexed))
	for index := range indexed {
		indices = append(indices, index)
	}
	sort.Strings(indices)
	for _, index := range indices {
		number, err := strconv.ParseUint(index, 10, 64)
		if err != nil || strconv.FormatUint(number, 10) != index {
			return false
		}
		if number >= uint64(len(calls)) {
			return false
		}
		call, ok := calls[number].(map[string]any)
		if !ok || !initializedArgs(call["args"], indexed[index]) {
			return false
		}
	}
	return true
}
