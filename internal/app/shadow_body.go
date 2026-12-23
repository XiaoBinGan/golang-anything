package app

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/XiaoBinGan/golang-anything/internal/mismatch"
)

// shadowBodyLocation reports where two structured JSON bodies first differ, as a redacted path,
// and a bounded cause for the differing leaf. Non-JSON bodies and JSON scalars keep the old
// value-free shape only. Array indices are left in the path and dropped when grouping.
func shadowBodyLocation(expected, actual []byte) (string, string) {
	left, okLeft := decodeShadowStructuredBody(expected)
	right, okRight := decodeShadowStructuredBody(actual)
	if !okLeft || !okRight {
		return "", ""
	}
	path, cause, differs := shadowJSONDifference(left, right, "$")
	if !differs {
		// Structured JSON that differs only in formatting still has a root difference.
		path = "$"
	}
	return mismatch.RedactPath(path), cause
}

func decodeShadowStructuredBody(body []byte) (any, bool) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, false
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, false
	}
	switch value.(type) {
	case map[string]any, []any:
		return value, true
	default:
		return nil, false
	}
}

func shadowJSONDifference(expected, actual any, path string) (string, string, bool) {
	switch left := expected.(type) {
	case map[string]any:
		right, ok := actual.(map[string]any)
		if !ok {
			return path, shadowValueCause(expected, actual), true
		}
		keys := make([]string, 0, len(left))
		for key := range left {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			rightValue, ok := right[key]
			child := shadowJSONKeyPath(path, key)
			if !ok {
				return child, "", true
			}
			if at, cause, differs := shadowJSONDifference(left[key], rightValue, child); differs {
				return at, cause, true
			}
		}
		keys = keys[:0]
		for key := range right {
			if _, ok := left[key]; !ok {
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		if len(keys) > 0 {
			return shadowJSONKeyPath(path, keys[0]), "", true
		}
		return "", "", false
	case []any:
		right, ok := actual.([]any)
		if !ok {
			return path, shadowValueCause(expected, actual), true
		}
		shared := len(left)
		if len(right) < shared {
			shared = len(right)
		}
		for i := 0; i < shared; i++ {
			if at, cause, differs := shadowJSONDifference(left[i], right[i], path+"["+strconv.Itoa(i)+"]"); differs {
				return at, cause, true
			}
		}
		if len(left) != len(right) {
			return path, "", true
		}
		return "", "", false
	case string:
		right, ok := actual.(string)
		if !ok {
			return path, shadowValueCause(expected, actual), true
		}
		if left == right {
			return "", "", false
		}
		return path, shadowStringCause(left, right), true
	case json.Number:
		right, ok := actual.(json.Number)
		if !ok {
			return path, shadowValueCause(expected, actual), true
		}
		differs, cause := shadowNumberDifference(left, right)
		if !differs {
			return "", "", false
		}
		return path, cause, true
	case nil:
		if actual == nil {
			return "", "", false
		}
		return path, shadowValueCause(expected, actual), true
	case bool:
		right, ok := actual.(bool)
		if ok && left == right {
			return "", "", false
		}
		return path, shadowValueCause(expected, actual), true
	default:
		return path, shadowValueCause(expected, actual), true
	}
}

func shadowJSONKeyPath(path, key string) string {
	plain := key != "" && !(key[0] >= '0' && key[0] <= '9')
	if plain {
		for _, r := range key {
			if !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != '_' && r != '$' {
				plain = false
				break
			}
		}
	}
	if plain {
		return path + "." + key
	}
	var quoted bytes.Buffer
	encoder := json.NewEncoder(&quoted)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(key); err != nil {
		return path + "." + key
	}
	return path + "[" + strings.TrimSuffix(quoted.String(), "\n") + "]"
}

// shadowStringCause mirrors the upstream leaf classifiers: whitespace-only changes, letter-case
// changes, then a first difference outside ASCII. Everything else stays unclassified.
func shadowStringCause(expected, actual string) string {
	leftFields, rightFields := strings.Fields(expected), strings.Fields(actual)
	if len(leftFields) == len(rightFields) {
		same := true
		for i := range leftFields {
			if leftFields[i] != rightFields[i] {
				same = false
				break
			}
		}
		if same {
			return "whitespace"
		}
	}
	if strings.ToLower(expected) == strings.ToLower(actual) {
		return "letter case"
	}
	left, right := []rune(expected), []rune(actual)
	shared := len(left)
	if len(right) < shared {
		shared = len(right)
	}
	for i := 0; i < shared; i++ {
		if left[i] != right[i] {
			if left[i] > unicode.MaxASCII || right[i] > unicode.MaxASCII {
				return "unicode"
			}
			return ""
		}
	}
	if len(left) != len(right) {
		if len(left) > shared && left[shared] > unicode.MaxASCII {
			return "unicode"
		}
		if len(right) > shared && right[shared] > unicode.MaxASCII {
			return "unicode"
		}
	}
	return ""
}

type shadowJSONNumber struct {
	raw     string
	value   float64
	isFloat bool
	valid   bool
}

func parseShadowJSONNumber(number json.Number) shadowJSONNumber {
	raw := number.String()
	parsed := shadowJSONNumber{raw: raw, isFloat: strings.ContainsAny(raw, ".eE")}
	value, err := strconv.ParseFloat(raw, 64)
	if err == nil {
		parsed.value, parsed.valid = value, true
	}
	return parsed
}

// shadowNumberDifference compares numbers as serde_json does: integer text stays exact, floats
// compare by value, and an integer against the same float is its own cause. A near-equal pair
// with at least one float is float rounding.
func shadowNumberDifference(expected, actual json.Number) (bool, string) {
	left, right := parseShadowJSONNumber(expected), parseShadowJSONNumber(actual)
	if !left.isFloat && !right.isFloat {
		return left.raw != right.raw, ""
	}
	if left.valid && right.valid && left.value == right.value {
		if left.isFloat != right.isFloat {
			return true, "int vs float"
		}
		return false, ""
	}
	if left.valid && right.valid {
		return true, shadowFloatRounding(left.value, right.value)
	}
	return true, ""
}

func shadowValueCause(expected, actual any) string {
	leftNumber, leftIsNumber := expected.(json.Number)
	rightNumber, rightIsNumber := actual.(json.Number)
	if leftIsNumber && rightIsNumber {
		_, cause := shadowNumberDifference(leftNumber, rightNumber)
		return cause
	}
	leftText, leftIsText := expected.(string)
	rightText, rightIsText := actual.(string)
	switch {
	case leftIsNumber && rightIsText:
		return shadowNumberAsText(leftNumber, rightText)
	case leftIsText && rightIsNumber:
		return shadowNumberAsText(rightNumber, leftText)
	default:
		return ""
	}
}

func shadowNumberAsText(number json.Number, text string) string {
	parsedNumber, numberErr := strconv.ParseFloat(number.String(), 64)
	parsedText, textErr := strconv.ParseFloat(strings.TrimSpace(text), 64)
	if numberErr == nil && textErr == nil && parsedNumber == parsedText {
		return "number as text"
	}
	return ""
}

func shadowFloatRounding(x, y float64) string {
	const exactIntegerLimit = 9007199254740992.0
	if x == math.Trunc(x) && y == math.Trunc(y) &&
		math.Abs(x) < exactIntegerLimit && math.Abs(y) < exactIntegerLimit {
		return ""
	}
	const minPositive = 2.2250738585072014e-308
	const epsilon = 2.220446049250313e-16
	scale := math.Max(math.Abs(x), math.Max(math.Abs(y), minPositive))
	if math.Abs(x-y) <= 4*epsilon*scale {
		return "float rounding"
	}
	return ""
}
