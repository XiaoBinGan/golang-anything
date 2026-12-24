// Package replayjson is the bounded replay-evidence JSON core shared by the
// Go readers and writers of recordings.
//
// It follows the upstream replay_json rule that a JSON object must not name
// the same member twice: Go's map and struct decoders otherwise keep the last
// value, so two tools can read the same evidence differently. Parsed values
// retain the number spelling through json.Number, and Marshal writes compact
// JSON without the HTML escaping serde_json never adds.
package replayjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"
)

// Validate reports whether data is exactly one JSON value whose object members
// are unique after unescaping. It rejects invalid UTF-8 and unpaired UTF-16
// surrogates, which encoding/json would otherwise replace with U+FFFD.
func Validate(data []byte) error {
	return validate(data)
}

// Parse reads exactly one strict JSON value. Numbers are returned as
// json.Number so integer precision and the difference between 1 and 1.0
// survive the round trip, as they do in upstream replay_json::parse.
func Parse(data []byte) (any, error) {
	if err := validateText(data); err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	value, err := readValue(decoder, true)
	if err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		if err == nil {
			return nil, errors.New("trailing data after the JSON value")
		}
		return nil, err
	}
	return value, nil
}

// Unmarshal validates data and then decodes it into dst with encoding/json.
// It keeps the typed API and numeric Go types of json.Unmarshal while refusing
// duplicate members before they can overwrite one another in a struct.
func Unmarshal(data []byte, dst any) error {
	if err := Validate(data); err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}

// Marshal writes compact JSON like serde_json::to_vec: object keys are sorted
// by encoding/json, HTML characters are not escaped, and U+2028/U+2029 are
// written as UTF-8 rather than Go's JSONP-safe escapes. No trailing newline is
// added. Rust strings cannot contain invalid UTF-8; Go strings are rendered by
// encoding/json's replacement rule in that case.
func Marshal(v any) ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(v); err != nil {
		return nil, err
	}
	encoded := bytes.TrimSuffix(out.Bytes(), []byte("\n"))
	return unescapeLineSeparators(encoded), nil
}

// unescapeLineSeparators turns odd-length backslash runs spelling \u2028 or
// \u2029 back into the characters themselves. The parity check matters for
// a literal backslash followed by "u2028": encoding/json writes two
// backslashes there, which is already the right JSON spelling.
func unescapeLineSeparators(data []byte) []byte {
	if !bytes.Contains(data, []byte(`u202`)) {
		return data
	}
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); {
		if data[i] != '\\' {
			out = append(out, data[i])
			i++
			continue
		}
		start := i
		for i < len(data) && data[i] == '\\' {
			i++
		}
		run := i - start
		separator := ""
		if run%2 == 1 && i+5 <= len(data) && data[i] == 'u' {
			switch string(data[i+1 : i+5]) {
			case "2028":
				separator = "\u2028"
			case "2029":
				separator = "\u2029"
			}
		}
		if separator == "" {
			out = append(out, data[start:i]...)
			continue
		}
		out = append(out, data[start:i-1]...)
		out = append(out, separator...)
		i += 5
	}
	return out
}

func validateText(data []byte) error {
	if !utf8.Valid(data) {
		return errors.New("invalid UTF-8")
	}
	return validateSurrogates(data)
}

func validate(data []byte) error {
	if err := validateText(data); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if _, err := readValue(decoder, false); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		if err == nil {
			return errors.New("trailing data after the JSON value")
		}
		return err
	}
	return nil
}

// readValue consumes one value from decoder. With collect false it still walks
// every token and checks the member names, but builds no maps or arrays for
// callers that only need validation before their own typed decode.
func readValue(decoder *json.Decoder, collect bool) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	delimiter, isDelimiter := token.(json.Delim)
	if !isDelimiter {
		if collect {
			return token, nil
		}
		return nil, nil
	}
	switch delimiter {
	case '{':
		seen := make(map[string]struct{})
		var object map[string]any
		if collect {
			object = make(map[string]any)
		}
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			key, ok := keyToken.(string)
			if !ok {
				return nil, fmt.Errorf("object key is %T, not a string", keyToken)
			}
			if _, duplicate := seen[key]; duplicate {
				return nil, fmt.Errorf("duplicate JSON key %q", key)
			}
			seen[key] = struct{}{}
			value, err := readValue(decoder, collect)
			if err != nil {
				return nil, err
			}
			if collect {
				object[key] = value
			}
		}
		end, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		if end != json.Delim('}') {
			return nil, fmt.Errorf("object ends with %v, not }", end)
		}
		if collect {
			return object, nil
		}
		return nil, nil
	case '[':
		var items []any
		for decoder.More() {
			value, err := readValue(decoder, collect)
			if err != nil {
				return nil, err
			}
			if collect {
				items = append(items, value)
			}
		}
		end, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		if end != json.Delim(']') {
			return nil, fmt.Errorf("array ends with %v, not ]", end)
		}
		if collect {
			if items == nil {
				items = []any{}
			}
			return items, nil
		}
		return nil, nil
	default:
		return nil, fmt.Errorf("unexpected JSON delimiter %q", delimiter)
	}
}

// validateSurrogates rejects an unpaired \uD800-\uDFFF escape. JSON strings
// in replay evidence carry lone UTF-16 code units as {"$utf16": [...]}; a raw
// lone surrogate would be silently turned into U+FFFD by encoding/json.
func validateSurrogates(data []byte) error {
	inString := false
	for i := 0; i < len(data); {
		b := data[i]
		if !inString {
			if b == '"' {
				inString = true
			}
			i++
			continue
		}
		if b == '"' {
			inString = false
			i++
			continue
		}
		if b != '\\' {
			i++
			continue
		}
		if i+1 >= len(data) {
			break
		}
		if data[i+1] != 'u' || i+6 > len(data) {
			i += 2
			continue
		}
		code, ok := hexQuad(data[i+2 : i+6])
		if !ok {
			i += 2
			continue
		}
		switch {
		case code >= 0xd800 && code <= 0xdbff:
			if i+12 > len(data) || data[i+6] != '\\' || data[i+7] != 'u' {
				return errors.New("lone leading surrogate in hex escape")
			}
			low, ok := hexQuad(data[i+8 : i+12])
			if !ok || low < 0xdc00 || low > 0xdfff {
				return errors.New("lone leading surrogate in hex escape")
			}
			i += 12
		case code >= 0xdc00 && code <= 0xdfff:
			return errors.New("lone trailing surrogate in hex escape")
		default:
			i += 6
		}
	}
	return nil
}

func hexQuad(data []byte) (uint16, bool) {
	if len(data) != 4 {
		return 0, false
	}
	var value uint16
	for _, b := range data {
		value <<= 4
		switch {
		case b >= '0' && b <= '9':
			value |= uint16(b - '0')
		case b >= 'a' && b <= 'f':
			value |= uint16(b-'a') + 10
		case b >= 'A' && b <= 'F':
			value |= uint16(b-'A') + 10
		default:
			return 0, false
		}
	}
	return value, true
}
