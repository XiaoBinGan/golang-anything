package app

// Structured body attribution for live shadow mismatches. The live comparer still requires
// byte-identical bodies; this file only says where two JSON object/array bodies part, using the
// upstream shadow path and cause vocabulary. It is deliberately bounded to one first difference:
// it does not port the recording normalizers or the whole replay value walker.

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// shadowLocation is the first structured difference inside a JSON body. Path keeps array indices
// and raw quoted keys; callers redact the path before it enters an outcome.
type shadowLocation struct {
	Path  string
	Kind  string
	Cause string
}

// shadowJSONMaxDepth bounds live-response parsing. Deeper bodies keep the pathless text shape
// instead of making an untrusted response drive unbounded recursion.
const shadowJSONMaxDepth = 1024

// shadowJSONObject keeps source key order. The upstream mismatch walker visits object keys in
// their recorded order; encoding/json maps would make the attributed first difference unstable.
type shadowJSONObject struct {
	keys   []string
	values map[string]any
}

// locateShadowJSONBody reports the first difference between two live response bodies when both
// are JSON objects or arrays. Scalar JSON bodies keep the older text-shape fallback, matching the
// upstream text locator's structured-value boundary.
func locateShadowJSONBody(original, build []byte) (shadowLocation, bool) {
	expected, ok := decodeShadowJSONValueBytes(original)
	if !ok || !shadowStructuredValue(expected) {
		return shadowLocation{}, false
	}
	actual, ok := decodeShadowJSONValueBytes(build)
	if !ok || !shadowStructuredValue(actual) {
		return shadowLocation{}, false
	}
	if shadowJSONEqual(expected, actual) {
		// The bytes differ, but the JSON values are equal: only spacing, escaping, key order or a
		// final newline can account for it. The upstream locator calls this "formatting" and keeps
		// the path absent.
		return shadowLocation{Kind: "formatting"}, true
	}
	return shadowWalkJSON(expected, actual, "$")
}

func decodeShadowJSONValueBytes(data []byte) (any, bool) {
	if !utf8.Valid(data) {
		return nil, false
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	value, err := decodeShadowJSONValue(decoder, 0)
	if err != nil {
		return nil, false
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, false
	}
	return value, true
}

func decodeShadowJSONValue(decoder *json.Decoder, depth int) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return token, nil
	}
	if depth >= shadowJSONMaxDepth {
		return nil, errors.New("JSON nesting exceeds shadow parser limit")
	}
	switch delimiter {
	case '{':
		object := &shadowJSONObject{values: make(map[string]any)}
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			key, ok := keyToken.(string)
			if !ok {
				return nil, errors.New("non-string JSON object key")
			}
			value, err := decodeShadowJSONValue(decoder, depth+1)
			if err != nil {
				return nil, err
			}
			if _, exists := object.values[key]; !exists {
				object.keys = append(object.keys, key)
			}
			object.values[key] = value
		}
		if _, err := decoder.Token(); err != nil {
			return nil, err
		}
		return object, nil
	case '[':
		array := []any{}
		for decoder.More() {
			value, err := decodeShadowJSONValue(decoder, depth+1)
			if err != nil {
				return nil, err
			}
			array = append(array, value)
		}
		if _, err := decoder.Token(); err != nil {
			return nil, err
		}
		return array, nil
	default:
		return nil, errors.New("unexpected JSON delimiter")
	}
}

func shadowStructuredValue(value any) bool {
	switch value.(type) {
	case *shadowJSONObject, []any:
		return true
	default:
		return false
	}
}

// shadowJSONEqual follows serde_json's Value equality: object key order is irrelevant, arrays are
// ordered, and an integer and a float with the same numeric value are distinct kinds.
func shadowJSONEqual(expected, actual any) bool {
	switch left := expected.(type) {
	case nil:
		return actual == nil
	case bool:
		right, ok := actual.(bool)
		return ok && left == right
	case string:
		right, ok := actual.(string)
		return ok && left == right
	case json.Number:
		right, ok := actual.(json.Number)
		if !ok {
			return false
		}
		leftKind, leftValue, leftOK := shadowJSONNumber(left)
		rightKind, rightValue, rightOK := shadowJSONNumber(right)
		if !leftOK || !rightOK || leftKind != rightKind {
			return false
		}
		if leftKind == "float" {
			return leftValue == rightValue
		}
		leftInt, leftIntOK := new(big.Int).SetString(string(left), 10)
		rightInt, rightIntOK := new(big.Int).SetString(string(right), 10)
		return leftIntOK && rightIntOK && leftInt.Cmp(rightInt) == 0
	case []any:
		right, ok := actual.([]any)
		if !ok || len(left) != len(right) {
			return false
		}
		for i := range left {
			if !shadowJSONEqual(left[i], right[i]) {
				return false
			}
		}
		return true
	case *shadowJSONObject:
		right, ok := actual.(*shadowJSONObject)
		if !ok || len(left.values) != len(right.values) {
			return false
		}
		for key, leftValue := range left.values {
			rightValue, exists := right.values[key]
			if !exists || !shadowJSONEqual(leftValue, rightValue) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func shadowJSONNumber(number json.Number) (kind string, value float64, ok bool) {
	value, err := strconv.ParseFloat(string(number), 64)
	if err != nil && !math.IsInf(value, 0) {
		return "", 0, false
	}
	if strings.ContainsAny(string(number), ".eE") {
		return "float", value, true
	}
	return "int", value, true
}

func shadowNumberMarker(value any) (kind string, number float64, ok bool) {
	object, ok := value.(*shadowJSONObject)
	if !ok || len(object.values) != 1 {
		return "", 0, false
	}
	for key, raw := range object.values {
		text, ok := raw.(string)
		if !ok {
			return "", 0, false
		}
		parsed, err := strconv.ParseFloat(text, 64)
		switch key {
		case "$float":
			if err == nil && !math.IsInf(parsed, 0) && !math.IsNaN(parsed) && parsed == math.Trunc(parsed) {
				return "float", parsed, true
			}
		case "$num":
			switch text {
			case "NaN":
				return "float", math.NaN(), true
			case "Infinity":
				return "float", math.Inf(1), true
			case "-Infinity":
				return "float", math.Inf(-1), true
			case "-0":
				return "float", math.Copysign(0, -1), true
			}
		case "$int":
			if err == nil {
				return "int", parsed, true
			}
		}
		return "", 0, false
	}
	return "", 0, false
}

func shadowNumberValue(value any) (kind string, number float64, ok bool) {
	switch typed := value.(type) {
	case json.Number:
		return shadowJSONNumber(typed)
	case *shadowJSONObject:
		return shadowNumberMarker(value)
	default:
		return "", 0, false
	}
}

func shadowNonFiniteOrNegativeZero(value any) bool {
	object, ok := value.(*shadowJSONObject)
	if !ok || len(object.values) != 1 {
		return false
	}
	_, exists := object.values["$num"]
	return exists
}

func shadowIsUndefined(value any) bool {
	object, ok := value.(*shadowJSONObject)
	if !ok || len(object.values) != 1 {
		return false
	}
	_, exists := object.values["$undefined"]
	return exists
}

func shadowFloatRounding(expected, actual float64) string {
	const exactIntegerLimit = 9007199254740992.0
	if expected == math.Trunc(expected) && actual == math.Trunc(actual) &&
		math.Abs(expected) < exactIntegerLimit && math.Abs(actual) < exactIntegerLimit {
		return ""
	}
	scale := math.Max(math.Abs(expected), math.Abs(actual))
	scale = math.Max(scale, math.SmallestNonzeroFloat64)
	epsilon := math.Nextafter(1, 2) - 1
	if math.Abs(expected-actual) <= 4*epsilon*scale {
		return "float rounding"
	}
	return ""
}

func shadowNumberAsText(number float64, text string) bool {
	parsed, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	return err == nil && parsed == number
}

func shadowValueCause(expected, actual any) string {
	if shadowNonFiniteOrNegativeZero(expected) || shadowNonFiniteOrNegativeZero(actual) {
		_, expectedValue, expectedOK := shadowNumberValue(expected)
		_, actualValue, actualOK := shadowNumberValue(actual)
		if expectedOK && actualOK && expectedValue == 0 && actualValue == 0 {
			return "-0 vs 0"
		}
		return ""
	}
	expectedKind, expectedValue, expectedOK := shadowNumberValue(expected)
	actualKind, actualValue, actualOK := shadowNumberValue(actual)
	if expectedOK && actualOK {
		if expectedValue == actualValue {
			if expectedKind != actualKind {
				return "int vs float"
			}
			return ""
		}
		if expectedKind != "float" && actualKind != "float" {
			return ""
		}
		return shadowFloatRounding(expectedValue, actualValue)
	}
	if expectedOK {
		if text, ok := actual.(string); ok && shadowNumberAsText(expectedValue, text) {
			return "number as text"
		}
	}
	if actualOK {
		if text, ok := expected.(string); ok && shadowNumberAsText(actualValue, text) {
			return "number as text"
		}
	}
	if (expected == nil && shadowIsUndefined(actual)) || (actual == nil && shadowIsUndefined(expected)) {
		return "null vs undefined"
	}
	return ""
}

func shadowStringCause(expected, actual string) string {
	if strings.Join(strings.Fields(expected), " ") == strings.Join(strings.Fields(actual), " ") {
		return "whitespace"
	}
	if strings.ToLower(expected) == strings.ToLower(actual) {
		return "letter case"
	}
	expectedRunes, actualRunes := []rune(expected), []rune(actual)
	index := 0
	for index < len(expectedRunes) && index < len(actualRunes) && expectedRunes[index] == actualRunes[index] {
		index++
	}
	if (index < len(expectedRunes) && expectedRunes[index] > unicode.MaxASCII) ||
		(index < len(actualRunes) && actualRunes[index] > unicode.MaxASCII) {
		return "unicode"
	}
	return ""
}

func shadowWalkJSON(expected, actual any, path string) (shadowLocation, bool) {
	if shadowJSONEqual(expected, actual) {
		return shadowLocation{}, false
	}
	_, _, expectedIsNumberMarker := shadowNumberMarker(expected)
	_, _, actualIsNumberMarker := shadowNumberMarker(actual)
	if expectedIsNumberMarker || actualIsNumberMarker {
		expectedKind, _, expectedOK := shadowNumberValue(expected)
		actualKind, _, actualOK := shadowNumberValue(actual)
		if expectedOK && actualOK {
			kind := "value"
			if expectedKind != actualKind &&
				!shadowNonFiniteOrNegativeZero(expected) && !shadowNonFiniteOrNegativeZero(actual) {
				kind = "type"
			}
			return shadowLocation{Path: path, Kind: kind, Cause: shadowValueCause(expected, actual)}, true
		}
		return shadowLocation{Path: path, Kind: "type", Cause: shadowValueCause(expected, actual)}, true
	}
	switch left := expected.(type) {
	case string:
		right, ok := actual.(string)
		if !ok {
			return shadowLocation{Path: path, Kind: "type", Cause: shadowValueCause(expected, actual)}, true
		}
		return shadowLocation{Path: path, Kind: "value", Cause: shadowStringCause(left, right)}, true
	case json.Number:
		if _, ok := actual.(json.Number); !ok {
			return shadowLocation{Path: path, Kind: "type", Cause: shadowValueCause(expected, actual)}, true
		}
		return shadowLocation{Path: path, Kind: "value", Cause: shadowValueCause(expected, actual)}, true
	case bool:
		if _, ok := actual.(bool); !ok {
			return shadowLocation{Path: path, Kind: "type", Cause: shadowValueCause(expected, actual)}, true
		}
		return shadowLocation{Path: path, Kind: "value"}, true
	case nil:
		if actual == nil {
			return shadowLocation{Path: path, Kind: "value"}, true
		}
		return shadowLocation{Path: path, Kind: "type", Cause: shadowValueCause(expected, actual)}, true
	case *shadowJSONObject:
		right, ok := actual.(*shadowJSONObject)
		if !ok {
			return shadowLocation{Path: path, Kind: "type", Cause: shadowValueCause(expected, actual)}, true
		}
		for _, key := range left.keys {
			childPath := shadowKeyPath(path, key)
			expectedValue := left.values[key]
			actualValue, exists := right.values[key]
			if !exists {
				cause := ""
				if shadowIsUndefined(expectedValue) {
					cause = "undefined vs missing"
				}
				return shadowLocation{Path: childPath, Kind: "missing key", Cause: cause}, true
			}
			if location, changed := shadowWalkJSON(expectedValue, actualValue, childPath); changed {
				return location, true
			}
		}
		for _, key := range right.keys {
			if _, exists := left.values[key]; exists {
				continue
			}
			cause := ""
			if shadowIsUndefined(right.values[key]) {
				cause = "undefined vs missing"
			}
			return shadowLocation{Path: shadowKeyPath(path, key), Kind: "extra key", Cause: cause}, true
		}
		return shadowLocation{Path: path, Kind: "value"}, true
	case []any:
		right, ok := actual.([]any)
		if !ok {
			return shadowLocation{Path: path, Kind: "type", Cause: shadowValueCause(expected, actual)}, true
		}
		common := len(left)
		if len(right) < common {
			common = len(right)
		}
		for index := 0; index < common; index++ {
			if location, changed := shadowWalkJSON(left[index], right[index], path+"["+strconv.Itoa(index)+"]"); changed {
				return location, true
			}
		}
		if len(left) != len(right) {
			return shadowLocation{Path: path, Kind: "length"}, true
		}
		return shadowLocation{Path: path, Kind: "value"}, true
	default:
		return shadowLocation{Path: path, Kind: "type", Cause: shadowValueCause(expected, actual)}, true
	}
}

func shadowPlainJSONKey(key string) bool {
	if key == "" || (key[0] >= '0' && key[0] <= '9') {
		return false
	}
	for _, character := range key {
		if !unicode.IsLetter(character) && !unicode.IsNumber(character) && character != '_' && character != '$' {
			return false
		}
	}
	return true
}

func shadowJSONQuotedString(text string) string {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(text)
	return strings.TrimSuffix(buffer.String(), "\n")
}

func shadowKeyPath(path, key string) string {
	if shadowPlainJSONKey(key) {
		return path + "." + key
	}
	return path + "[" + shadowJSONQuotedString(key) + "]"
}

// shadowWithoutIndices is the upstream grouping form of a path: `$.items[2].name` becomes
// `$.items[].name`, while digits inside a quoted key stay part of that key.
func shadowWithoutIndices(path string) string {
	var out strings.Builder
	quoted := false
	escaped := false
	runes := []rune(path)
	for index := 0; index < len(runes); index++ {
		character := runes[index]
		out.WriteRune(character)
		if quoted {
			if escaped {
				escaped = false
			} else if character == '\\' {
				escaped = true
			} else if character == '"' {
				quoted = false
			}
			continue
		}
		if character == '"' {
			quoted = true
			continue
		}
		if character == '[' && index+1 < len(runes) && runes[index+1] >= '0' && runes[index+1] <= '9' {
			for index+1 < len(runes) && runes[index+1] >= '0' && runes[index+1] <= '9' {
				index++
			}
		}
	}
	return out.String()
}

func shadowJSONStringEnd(text string) int {
	escaped := false
	for index := 1; index < len(text); index++ {
		switch {
		case escaped:
			escaped = false
		case text[index] == '\\':
			escaped = true
		case text[index] == '"':
			return index + 1
		}
	}
	return -1
}

// shadowRedactPath replaces each JSON key that needed quoting with its upstream-compatible FNV-1a
// hash, so a response key that itself carries user data never reaches a mismatch log or group.
func shadowRedactPath(path string) string {
	var out strings.Builder
	rest := path
	for {
		at := strings.Index(rest, `["`)
		if at < 0 {
			out.WriteString(rest)
			break
		}
		out.WriteString(rest[:at])
		end := shadowJSONStringEnd(rest[at+1:])
		if end < 0 {
			out.WriteString(rest[at:])
			break
		}
		raw := rest[at+1 : at+1+end]
		var key string
		if err := json.Unmarshal([]byte(raw), &key); err != nil {
			out.WriteString(rest[at:])
			break
		}
		out.WriteString(`["#`)
		out.WriteString(shadowHash(shadowJSONQuotedString(key)))
		out.WriteString(`"`)
		rest = rest[at+1+end:]
	}
	return out.String()
}
