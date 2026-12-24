package recording

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Language is the source language of a recording. TypeScript/JavaScript follows JavaScript's
// number semantics when cases are identified; every other language keeps JSON integer and float
// spellings distinct. The zero value is TypeScript/JavaScript, matching upstream's default.
type Language string

const (
	LangTS         Language = "ts"
	LangPython     Language = "python"
	LangC          Language = "c"
	LangGo         Language = "go"
	LangRuby       Language = "ruby"
	LangJava       Language = "java"
	LangKotlin     Language = "kotlin"
	LangPhp        Language = "php"
	LangCSharp     Language = "csharp"
	LangPowerShell Language = "powershell"
	LangSwift      Language = "swift"
)

func (language Language) javaScriptNumbers() bool {
	return language == "" || language == LangTS
}

// StampSources puts the `from` of the input each recorded line came from onto that line. Inputs a
// driver left out are skipped: a line first matches the next input with the same structural case
// id, then the next input with the same function or class name. The rest of each line is edited
// as text, preserving number spellings. The second result is false when no input has a `from`.
func StampSources(text string, inputs []map[string]any, language Language) (string, bool) {
	hasSource := false
	for _, input := range inputs {
		if _, ok := input[CaseSourceField]; ok {
			hasSource = true
			break
		}
	}
	if !hasSource {
		return text, false
	}

	indices := make(map[string][]int, len(inputs))
	for i, input := range inputs {
		id := caseIDForLanguage(input, language)
		indices[id] = append(indices[id], i)
	}
	heads := make(map[string]int, len(indices))
	next := 0
	var out strings.Builder
	out.Grow(len(text))
	for _, line := range rustLines(text) {
		stamped := line
		decoded, err := decodeJSONValue([]byte(line))
		if err == nil {
			id := caseIDForValue(decoded, language)
			positions := indices[id]
			head := heads[id]
			for head < len(positions) && positions[head] < next {
				head++
			}
			at := -1
			if head < len(positions) {
				at = positions[head]
				heads[id] = head + 1
			} else {
				heads[id] = head
				if next < len(inputs) {
					inputName, inputNamed := caseName(inputs[next])
					lineName, lineNamed := caseNameValue(decoded)
					if inputNamed == lineNamed && (!inputNamed || inputName == lineName) {
						at = next
					}
				}
			}
			if at >= 0 {
				next = at + 1
				if from, ok := inputs[at][CaseSourceField]; ok {
					stamped = WithFrom(line, from)
				}
			}
		}
		out.WriteString(stamped)
		out.WriteByte('\n')
	}
	return out.String(), true
}

// StampRecording rewrites a recorded JSONL file in place with StampSources.
func StampRecording(path string, inputs []map[string]any, language Language) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("reading %s: %w", path, err)
	}
	if !utf8.Valid(data) {
		return fmt.Errorf("reading %s: stream did not contain valid UTF-8", path)
	}
	if stamped, ok := StampSources(string(data), inputs, language); ok {
		if err := os.WriteFile(path, []byte(stamped), 0o644); err != nil {
			return fmt.Errorf("writing %s: %w", path, err)
		}
	}
	return nil
}

// SourcesKept reports whether recorded-from.json says the last recording put a `from` on every
// case it did not generate, making an unmarked line a generated case.
func SourcesKept(crateDir string) bool {
	data, err := os.ReadFile(filepath.Join(crateDir, RecordedFromFile))
	if err != nil {
		return false
	}
	var manifest map[string]any
	if err := json.Unmarshal(data, &manifest); err != nil {
		return false
	}
	kept, ok := manifest[SourcesKeptField].(bool)
	return ok && kept
}

func caseIDForValue(value any, language Language) string {
	decoded, ok := unwrapJSON(value)
	if ok {
		if object, isObject := decoded.(map[string]any); isObject {
			return caseIDForLanguage(object, language)
		}
	}
	return caseIDForLanguage(map[string]any{}, language)
}

func caseIDForLanguage(value map[string]any, language Language) string {
	if class, hasClass := value["class"]; hasClass {
		return encodeJSONTuple([]any{
			"class",
			normalizeForLanguage(class, language),
			normalizeForLanguage(value["ctor"], language),
			normalizeForLanguage(value["calls"], language),
		})
	}
	var kwargs any
	if raw, has := value["kwargs"]; has {
		if unwrapped, ok := unwrapJSON(raw); ok {
			if object, isObject := unwrapped.(map[string]any); isObject && len(object) > 0 {
				kwargs = normalizeForLanguage(object, language)
			}
		}
	}
	return encodeJSONTuple([]any{
		"fn",
		normalizeForLanguage(value["fn"], language),
		normalizeForLanguage(value["args"], language),
		kwargs,
	})
}

func encodeJSONTuple(value []any) string {
	encoded, ok := compactJSON(value)
	if !ok {
		return ""
	}
	return string(encoded)
}

// NormalizeForLanguage canonicalizes object keys and applies JavaScript number semantics only to
// TypeScript/JavaScript units. Other languages retain their integer and float distinctions.
func NormalizeForLanguage(value any, language Language) any {
	return normalizeForLanguage(value, language)
}

// normalizeForLanguage canonicalizes object keys and applies JavaScript number semantics only to
// TypeScript/JavaScript units. Other languages retain their integer and float distinctions.
func normalizeForLanguage(value any, language Language) any {
	if raw, ok := value.(json.RawMessage); ok {
		decoded, err := decodeJSONValue(raw)
		if err != nil {
			return raw
		}
		return normalizeForLanguage(decoded, language)
	}
	javaScript := language.javaScriptNumbers()
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			out[key] = normalizeForLanguage(item, language)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = normalizeForLanguage(item, language)
		}
		return out
	case json.Number:
		if javaScript {
			if number, err := typed.Float64(); err == nil && !math.IsInf(number, 0) && !math.IsNaN(number) {
				return number
			}
		}
		return typed
	case int:
		if javaScript {
			return float64(typed)
		}
		return json.Number(strconv.FormatInt(int64(typed), 10))
	case int8:
		if javaScript {
			return float64(typed)
		}
		return json.Number(strconv.FormatInt(int64(typed), 10))
	case int16:
		if javaScript {
			return float64(typed)
		}
		return json.Number(strconv.FormatInt(int64(typed), 10))
	case int32:
		if javaScript {
			return float64(typed)
		}
		return json.Number(strconv.FormatInt(int64(typed), 10))
	case int64:
		if javaScript {
			return float64(typed)
		}
		return json.Number(strconv.FormatInt(typed, 10))
	case uint:
		if javaScript {
			return float64(typed)
		}
		return json.Number(strconv.FormatUint(uint64(typed), 10))
	case uint8:
		if javaScript {
			return float64(typed)
		}
		return json.Number(strconv.FormatUint(uint64(typed), 10))
	case uint16:
		if javaScript {
			return float64(typed)
		}
		return json.Number(strconv.FormatUint(uint64(typed), 10))
	case uint32:
		if javaScript {
			return float64(typed)
		}
		return json.Number(strconv.FormatUint(uint64(typed), 10))
	case uint64:
		if javaScript {
			return float64(typed)
		}
		return json.Number(strconv.FormatUint(typed, 10))
	case float32:
		if javaScript {
			return float64(typed)
		}
		return json.Number(strconv.FormatFloat(float64(typed), 'g', -1, 32))
	case float64:
		if javaScript {
			return typed
		}
		return json.Number(strconv.FormatFloat(typed, 'g', -1, 64))
	default:
		return value
	}
}

func caseName(value map[string]any) (string, bool) {
	for _, key := range []string{"fn", "class"} {
		item, has := value[key]
		if !has {
			continue
		}
		decoded, ok := unwrapJSON(item)
		if !ok {
			continue
		}
		if name, ok := decoded.(string); ok {
			return name, true
		}
	}
	return "", false
}

func caseNameValue(value any) (string, bool) {
	decoded, ok := unwrapJSON(value)
	if !ok {
		return "", false
	}
	if object, isObject := decoded.(map[string]any); isObject {
		return caseName(object)
	}
	return "", false
}
