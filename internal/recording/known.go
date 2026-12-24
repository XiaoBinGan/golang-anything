package recording

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/XiaoBinGan/golang-anything/internal/replayjson"
)

// IntBeyondI64 is the one `when` class a known-difference entry may name: every mismatch whose
// original result contains a Python int outside the int64 range, written as `{"$int": "..."}`.
const IntBeyondI64 = "int-beyond-i64"

// LocatedKnownDiff is a known-diffs.jsonl entry and the one-based line it came from.
type LocatedKnownDiff struct {
	Line  int
	Entry map[string]any
}

// DiffOutcome is the part of a diff result that known differences can change. Mismatch fields
// named args, expected, and actual may hold json.RawMessage; keeping the raw value lets matching
// check object key order as well as value equality.
type DiffOutcome struct {
	Total      int              `json:"total"`
	Passed     int              `json:"passed"`
	Failed     int              `json:"failed"`
	Missing    []string         `json:"missing,omitempty"`
	Mismatches []map[string]any `json:"mismatches,omitempty"`
	Accepted   int              `json:"accepted,omitempty"`
	StaleKnown []map[string]any `json:"stale_known,omitempty"`
}

// KnownDiffsAt reads the entries of known-diffs.jsonl with their line numbers. A missing file has
// no entries. A BOM and // comments are accepted; a file that is not UTF-8 is refused.
func KnownDiffsAt(crateDir string) ([]LocatedKnownDiff, error) {
	path := filepath.Join(crateDir, KnownDiffsFile)
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", path, err)
	}
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("%s is not UTF-8 (UTF-16 from PowerShell?): save it as UTF-8", path)
	}
	text := strings.TrimPrefix(string(data), "\ufeff")
	var entries []LocatedKnownDiff
	for i, raw := range rustLines(text) {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		entry, err := parseKnownDiff(line, path, i+1)
		if err != nil {
			return nil, err
		}
		entries = append(entries, LocatedKnownDiff{Line: i + 1, Entry: entry})
	}
	return entries, nil
}

// KnownDiffs returns the entries of known-diffs.jsonl. See KnownDiffsAt for the file rules.
func KnownDiffs(crateDir string) ([]map[string]any, error) {
	located, err := KnownDiffsAt(crateDir)
	if err != nil {
		return nil, err
	}
	entries := make([]map[string]any, len(located))
	for i, entry := range located {
		entries[i] = entry.Entry
	}
	return entries, nil
}

func parseKnownDiff(line, path string, number int) (map[string]any, error) {
	fail := func(format string, args ...any) (map[string]any, error) {
		return nil, fmt.Errorf("%s:%d: %s", path, number, fmt.Sprintf(format, args...))
	}
	if err := replayjson.Validate([]byte(line)); err != nil {
		if strings.Contains(err.Error(), "duplicate JSON key") {
			return fail("not JSON: %v", err)
		}
		return fail("not JSON")
	}
	rawFields := map[string]json.RawMessage{}
	if err := json.Unmarshal([]byte(line), &rawFields); err != nil && !json.Valid([]byte(line)) {
		return fail("not JSON")
	}
	entry := make(map[string]any, len(rawFields))
	for key, raw := range rawFields {
		switch key {
		case "args", "actual":
			entry[key] = json.RawMessage(append([]byte(nil), raw...))
		default:
			value, err := decodeJSONValue(raw)
			if err != nil {
				return fail("not JSON")
			}
			entry[key] = value
		}
	}
	_, hasFn := rawFields["fn"]
	_, hasArgs := rawFields["args"]
	_, hasActual := rawFields["actual"]
	_, hasWhen := rawFields["when"]
	if hasWhen {
		if !hasFn {
			return fail("an entry needs `fn`")
		}
		when, ok := entry["when"].(string)
		if !ok || when != IntBeyondI64 {
			return fail("`when` can only be %q", IntBeyondI64)
		}
		if hasArgs || hasActual {
			return fail("an entry with `when` covers a class of inputs: drop its `args` and `actual`")
		}
	} else {
		for _, key := range []string{"fn", "args", "actual"} {
			switch key {
			case "fn":
				if !hasFn {
					return fail("an entry needs `%s`", key)
				}
			case "args":
				if !hasArgs {
					return fail("an entry needs `%s`", key)
				}
			case "actual":
				if !hasActual {
					return fail("an entry needs `%s`", key)
				}
			}
		}
	}
	reason, ok := entry["reason"].(string)
	if !ok || strings.TrimSpace(reason) == "" {
		return fail("an entry needs a `reason`: why the port is meant to differ here")
	}
	return entry, nil
}

// EntryLabel names an entry in messages: `f(args)`, `f when int-beyond-i64`, or a redacted
// entry whose arguments were replaced by a case hash.
func EntryLabel(entry map[string]any) string {
	name := "?"
	if fn, ok := entry["fn"].(string); ok {
		name = fn
	}
	if when, ok := entry["when"].(string); ok {
		return name + " when " + when
	}
	args, ok := entry["args"]
	if !ok {
		args = entry["case"]
	}
	if rendered, ok := compactJSON(args); ok {
		return name + "(" + string(rendered) + ")"
	}
	return name + "(null)"
}

func holdsIntBeyondI64(value any) bool {
	value, ok := unwrapJSON(value)
	if !ok {
		return false
	}
	switch typed := value.(type) {
	case map[string]any:
		if len(typed) == 1 {
			if raw, hasInt := typed["$int"]; hasInt {
				digitsValue, ok := unwrapJSON(raw)
				if !ok {
					return false
				}
				digits, ok := digitsValue.(string)
				if !ok {
					return false
				}
				unsigned := strings.TrimPrefix(digits, "-")
				if unsigned == "" {
					return false
				}
				for i := 0; i < len(unsigned); i++ {
					if unsigned[i] < '0' || unsigned[i] > '9' {
						return false
					}
				}
				_, err := strconv.ParseInt(digits, 10, 64)
				return err != nil
			}
		}
		for _, item := range typed {
			if holdsIntBeyondI64(item) {
				return true
			}
		}
	case []any:
		for _, item := range typed {
			if holdsIntBeyondI64(item) {
				return true
			}
		}
	}
	return false
}

var effectKeys = [...]string{"args_after", "kwargs_after", "stdout", "stdout_empty"}

func resultHoldsIntBeyondI64(expected any) bool {
	expected, ok := unwrapJSON(expected)
	if !ok {
		return false
	}
	switch typed := expected.(type) {
	case []any:
		for _, item := range typed {
			if resultHoldsIntBeyondI64(item) {
				return true
			}
		}
		return false
	case map[string]any:
		if _, hasInt := typed["$int"]; !hasInt {
			for key, item := range typed {
				effect := false
				for _, effectKey := range effectKeys {
					if key == effectKey {
						effect = true
						break
					}
				}
				if !effect && holdsIntBeyondI64(item) {
					return true
				}
			}
			return false
		}
	}
	return holdsIntBeyondI64(expected)
}

func missingResult(mismatch map[string]any, missing []string) bool {
	actual, _ := objectField(mismatch["actual"], "missing")
	if unwrapped, ok := unwrapJSON(actual); ok {
		if flag, isBool := unwrapped.(bool); isBool && flag {
			return true
		}
	}
	for _, key := range []string{"fn", "class"} {
		value, has := objectField(mismatch, key)
		if !has {
			continue
		}
		unwrapped, ok := unwrapJSON(value)
		if !ok {
			continue
		}
		name, ok := unwrapped.(string)
		if !ok {
			continue
		}
		for _, export := range missing {
			if export == name {
				return true
			}
		}
		return false
	}
	return false
}

func explains(entry, mismatch map[string]any) bool {
	if !sameJSONValue(entry["fn"], mismatch["fn"]) {
		return false
	}
	if _, hasWhen := entry["when"]; hasWhen {
		return resultHoldsIntBeyondI64(mismatch["expected"])
	}
	return sameListedValue(entry["args"], mismatch["args"]) &&
		sameListedValue(entry["actual"], mismatch["actual"])
}

// ApplyKnown counts the mismatches an entry explains as passed (in Accepted) and lists entries
// no mismatch matched in StaleKnown. A mismatch is explained only when the port produced exactly
// the listed result. An entry with `when` explains any mismatch of its function whose expected
// result holds an int outside int64, but not an int in args_after, kwargs_after, stdout, or
// stdout_empty. Accepted counts cases, so one entry can explain several recorded copies.
func ApplyKnown(outcome DiffOutcome, entries []map[string]any) DiffOutcome {
	if len(entries) == 0 {
		return outcome
	}
	used := make([]bool, len(entries))
	mismatches := make([]map[string]any, 0, len(outcome.Mismatches))
	for _, mismatch := range outcome.Mismatches {
		if missingResult(mismatch, outcome.Missing) {
			mismatches = append(mismatches, mismatch)
			continue
		}
		explained := false
		for i, entry := range entries {
			if explains(entry, mismatch) {
				used[i] = true
				explained = true
			}
		}
		if !explained {
			mismatches = append(mismatches, mismatch)
		}
	}
	accepted := len(outcome.Mismatches) - len(mismatches)
	outcome.Mismatches = mismatches
	outcome.Accepted = accepted
	if accepted >= outcome.Failed {
		outcome.Failed = 0
	} else {
		outcome.Failed -= accepted
	}
	outcome.Passed += accepted
	outcome.StaleKnown = make([]map[string]any, 0)
	for i, entry := range entries {
		if !used[i] {
			outcome.StaleKnown = append(outcome.StaleKnown, Listed(entry))
		}
	}
	return outcome
}

// Listed returns an entry as stale_known lists it, without its actual result.
func Listed(entry map[string]any) map[string]any {
	if when, hasWhen := entry["when"]; hasWhen {
		return map[string]any{
			"fn":     cloneJSONValue(entry["fn"]),
			"when":   cloneJSONValue(when),
			"reason": cloneJSONValue(entry["reason"]),
		}
	}
	return map[string]any{
		"fn":     cloneJSONValue(entry["fn"]),
		"args":   cloneJSONValue(entry["args"]),
		"reason": cloneJSONValue(entry["reason"]),
	}
}

// rustLines splits text the way Rust's str::lines does: a final newline does not add an empty line,
// and a carriage return immediately before a newline is not part of the line.
func rustLines(text string) []string {
	if text == "" {
		return nil
	}
	var lines []string
	start := 0
	for i := 0; i < len(text); i++ {
		if text[i] != '\n' {
			continue
		}
		line := text[start:i]
		if strings.HasSuffix(line, "\r") {
			line = line[:len(line)-1]
		}
		lines = append(lines, line)
		start = i + 1
	}
	if start < len(text) {
		lines = append(lines, text[start:])
	}
	return lines
}
