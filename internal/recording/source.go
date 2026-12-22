package recording

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
)

// SourceKind names where a case came from: its recorded source (`inputs`, `tests`, `fuzz`, a
// journal's source), `generated` for an unmarked case when the recording keeps sources, or
// `unknown` for an unmarked case from a recording made before sources were kept.
//
// A nil from means the case has no "from" field. A non-nil from with no string "source" is
// unknown, even when kept is true: it is not an unmarked generated case.
func SourceKind(from map[string]any, kept bool) string {
	if source, ok := from["source"].(string); ok {
		return source
	}
	if from == nil && kept {
		return sourceGenerated
	}
	return sourceUnknown
}

// SourceLabel renders where a case came from in one line, for example
// `tests "adds two" (test/add.test.ts:12)`, `inputs (cases.txt:3)`, `fuzz seed 7 round 2`, or
// `generated`.
func SourceLabel(from map[string]any, kept bool) string {
	out := SourceKind(from, kept)
	if from == nil {
		return out
	}
	if test, ok := from["test"].(string); ok {
		out += " " + strconv.Quote(test)
	}
	for _, key := range [...]string{"seed", "round"} {
		if n, ok := asUint64(from[key]); ok {
			out += fmt.Sprintf(" %s %d", key, n)
		}
	}
	file, hasFile := from["file"].(string)
	line, hasLine := asUint64(from["line"])
	switch {
	case hasFile && hasLine:
		out += fmt.Sprintf(" (%s:%d)", file, line)
	case hasFile:
		out += fmt.Sprintf(" (%s)", file)
	case hasLine:
		out += fmt.Sprintf(" (line %d)", line)
	}
	return out
}

// RedactFrom returns a copy of a "from" object without its test name, which can hold recorded
// values. The source, file, line, seed, and round fields stay. A nil input stays nil.
func RedactFrom(from map[string]any) map[string]any {
	if from == nil {
		return nil
	}
	out := make(map[string]any, len(from))
	for _, key := range [...]string{"source", "file", "line", "seed", "round"} {
		if value, ok := from[key]; ok {
			out[key] = value
		}
	}
	return out
}

// WithFrom appends `"from": from` as the last field of a JSON object line, unless the line already
// has a "from". The line is edited as text, so numbers and escapes in the rest of the case stay as
// written. Lines that are not JSON objects, already have a from, or cannot encode from are
// returned unchanged.
func WithFrom(line string, from any) string {
	trimmed := strings.TrimRightFunc(line, unicode.IsSpace)
	if !strings.HasSuffix(trimmed, "}") {
		return line
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &object); err != nil || object == nil {
		return line
	}
	if _, exists := object[CaseSourceField]; exists {
		return line
	}
	encoded, ok := compactJSON(from)
	if !ok {
		return line
	}
	body := strings.TrimSuffix(trimmed, "}")
	separator := ","
	if strings.HasSuffix(strings.TrimRightFunc(body, unicode.IsSpace), "{") {
		separator = ""
	}
	return body + separator + `"` + CaseSourceField + `":` + string(encoded) + "}"
}

// compactJSON encodes one value without HTML escaping, preserving readable source metadata.
func compactJSON(value any) ([]byte, bool) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, false
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), true
}

// asUint64 reads the JSON unsigned-integer shape used for a source's line, seed, and round. It
// accepts json.Number as well as the integer and float values a Go caller may construct.
func asUint64(value any) (uint64, bool) {
	switch n := value.(type) {
	case json.Number:
		if v, err := strconv.ParseUint(n.String(), 10, 64); err == nil {
			return v, true
		}
		return 0, false
	case uint64:
		return n, true
	case uint:
		return uint64(n), true
	case uint32:
		return uint64(n), true
	case uint16:
		return uint64(n), true
	case uint8:
		return uint64(n), true
	case int:
		if n >= 0 {
			return uint64(n), true
		}
	case int64:
		if n >= 0 {
			return uint64(n), true
		}
	case int32:
		if n >= 0 {
			return uint64(n), true
		}
	case int16:
		if n >= 0 {
			return uint64(n), true
		}
	case int8:
		if n >= 0 {
			return uint64(n), true
		}
	case float64:
		if n >= 0 && n < math.MaxUint64 && n == math.Trunc(n) {
			return uint64(n), true
		}
	}
	return 0, false
}
