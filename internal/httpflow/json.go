package httpflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/XiaoBinGan/golang-anything/internal/replayjson"
)

type jsonKind uint8

const (
	jsonNull jsonKind = iota
	jsonBool
	jsonNumber
	jsonString
	jsonArray
	jsonObject
)

type jsonField struct {
	key   string
	value *jsonValue
}

// jsonValue is an ordered JSON tree. Objects keep their fields in encounter
// order so a response rewrite changes only the referenced values and their
// compact formatting, not the order of unrelated fields.
type jsonValue struct {
	kind   jsonKind
	text   string
	truth  bool
	items  []*jsonValue
	fields []jsonField
}

// parseJSON decodes exactly one UTF-8 JSON value and rejects duplicate object
// keys after escapes have been decoded.
func parseJSON(data []byte) (*jsonValue, error) {
	if !utf8.Valid(data) {
		return nil, errors.New("invalid UTF-8 in JSON")
	}
	// encoding/json replaces an unpaired UTF-16 surrogate escape with U+FFFD;
	// serde_json, which the upstream flow uses, rejects it. Validate first so a
	// malformed response can neither seed a binding nor be rewritten as valid.
	if err := replayjson.Validate(data); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	value, err := readJSONValue(decoder)
	if err != nil {
		return nil, err
	}
	token, err := decoder.Token()
	if err == io.EOF {
		return value, nil
	}
	if err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	return nil, fmt.Errorf("invalid JSON: trailing data after %v", token)
}

func readJSONValue(decoder *json.Decoder) (*jsonValue, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	switch value := token.(type) {
	case json.Delim:
		switch value {
		case '{':
			out := &jsonValue{kind: jsonObject}
			seen := make(map[string]struct{})
			for decoder.More() {
				keyToken, err := decoder.Token()
				if err != nil {
					return nil, fmt.Errorf("invalid JSON: %w", err)
				}
				key, ok := keyToken.(string)
				if !ok {
					return nil, errors.New("invalid JSON: object key is not a string")
				}
				if _, duplicate := seen[key]; duplicate {
					return nil, errors.New("duplicate JSON key")
				}
				seen[key] = struct{}{}
				child, err := readJSONValue(decoder)
				if err != nil {
					return nil, err
				}
				out.fields = append(out.fields, jsonField{key: key, value: child})
			}
			closing, err := decoder.Token()
			if err != nil {
				return nil, fmt.Errorf("invalid JSON: %w", err)
			}
			if closing != json.Delim('}') {
				return nil, errors.New("invalid JSON: unclosed object")
			}
			return out, nil
		case '[':
			out := &jsonValue{kind: jsonArray}
			for decoder.More() {
				child, err := readJSONValue(decoder)
				if err != nil {
					return nil, err
				}
				out.items = append(out.items, child)
			}
			closing, err := decoder.Token()
			if err != nil {
				return nil, fmt.Errorf("invalid JSON: %w", err)
			}
			if closing != json.Delim(']') {
				return nil, errors.New("invalid JSON: unclosed array")
			}
			return out, nil
		default:
			return nil, fmt.Errorf("invalid JSON delimiter %q", value)
		}
	case string:
		return &jsonValue{kind: jsonString, text: value}, nil
	case json.Number:
		return &jsonValue{kind: jsonNumber, text: string(value)}, nil
	case bool:
		return &jsonValue{kind: jsonBool, truth: value}, nil
	case nil:
		return &jsonValue{kind: jsonNull}, nil
	default:
		return nil, fmt.Errorf("invalid JSON value of type %T", token)
	}
}

func writeJSONString(out *bytes.Buffer, text string) {
	out.WriteByte('"')
	for _, r := range text {
		switch r {
		case '"':
			out.WriteString(`\"`)
		case '\\':
			out.WriteString(`\\`)
		case '\b':
			out.WriteString(`\b`)
		case '\f':
			out.WriteString(`\f`)
		case '\n':
			out.WriteString(`\n`)
		case '\r':
			out.WriteString(`\r`)
		case '\t':
			out.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(out, `\u%04x`, r)
			} else {
				out.WriteRune(r)
			}
		}
	}
	out.WriteByte('"')
}

func writeJSONValue(out *bytes.Buffer, value *jsonValue) {
	switch value.kind {
	case jsonNull:
		out.WriteString("null")
	case jsonBool:
		if value.truth {
			out.WriteString("true")
		} else {
			out.WriteString("false")
		}
	case jsonNumber:
		out.WriteString(value.text)
	case jsonString:
		writeJSONString(out, value.text)
	case jsonArray:
		out.WriteByte('[')
		for i, item := range value.items {
			if i > 0 {
				out.WriteByte(',')
			}
			writeJSONValue(out, item)
		}
		out.WriteByte(']')
	case jsonObject:
		out.WriteByte('{')
		for i, field := range value.fields {
			if i > 0 {
				out.WriteByte(',')
			}
			writeJSONString(out, field.key)
			out.WriteByte(':')
			writeJSONValue(out, field.value)
		}
		out.WriteByte('}')
	}
}

func (value *jsonValue) encoded() []byte {
	var out bytes.Buffer
	writeJSONValue(&out, value)
	return out.Bytes()
}

// pointerTokens decodes an RFC 6901 pointer whose syntax has been checked.
func pointerTokens(pointer string) []string {
	if pointer == "/" {
		return []string{""}
	}
	raw := strings.Split(pointer[1:], "/")
	tokens := make([]string, len(raw))
	for i, part := range raw {
		var decoded bytes.Buffer
		for at := 0; at < len(part); at++ {
			if part[at] == '~' && at+1 < len(part) {
				if part[at+1] == '1' {
					decoded.WriteByte('/')
					at++
					continue
				}
				if part[at+1] == '0' {
					decoded.WriteByte('~')
					at++
					continue
				}
			}
			decoded.WriteByte(part[at])
		}
		tokens[i] = decoded.String()
	}
	return tokens
}

func arrayIndex(token string) (int, bool) {
	if token == "" {
		return 0, false
	}
	for i := 0; i < len(token); i++ {
		if token[i] < '0' || token[i] > '9' {
			return 0, false
		}
	}
	index, err := strconv.ParseUint(token, 10, 64)
	if err != nil || index > uint64(int(^uint(0)>>1)) {
		return 0, false
	}
	return int(index), true
}

func (value *jsonValue) pointer(pointer string) (*jsonValue, bool) {
	current := value
	for _, token := range pointerTokens(pointer) {
		switch current.kind {
		case jsonObject:
			found := false
			for _, field := range current.fields {
				if field.key == token {
					current = field.value
					found = true
					break
				}
			}
			if !found {
				return nil, false
			}
		case jsonArray:
			index, ok := arrayIndex(token)
			if !ok || index >= len(current.items) {
				return nil, false
			}
			current = current.items[index]
		default:
			return nil, false
		}
	}
	return current, true
}

func (value *jsonValue) replace(pointer string, replacement *jsonValue) bool {
	tokens := pointerTokens(pointer)
	current := value
	for i, token := range tokens {
		last := i == len(tokens)-1
		switch current.kind {
		case jsonObject:
			found := false
			for at := range current.fields {
				if current.fields[at].key != token {
					continue
				}
				if last {
					current.fields[at].value = replacement
					return true
				}
				current = current.fields[at].value
				found = true
				break
			}
			if !found {
				return false
			}
		case jsonArray:
			index, ok := arrayIndex(token)
			if !ok || index >= len(current.items) {
				return false
			}
			if last {
				current.items[index] = replacement
				return true
			}
			current = current.items[index]
		default:
			return false
		}
	}
	return false
}
