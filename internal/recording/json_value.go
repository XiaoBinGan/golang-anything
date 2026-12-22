package recording

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

// decodeJSONValue decodes one JSON value while keeping numbers as json.Number. Keeping the
// spelling matters for languages that distinguish 1 from 1.0, and for values beyond int64.
func decodeJSONValue(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, errors.New("more than one JSON value")
		}
		return nil, err
	}
	return value, nil
}

// unwrapJSON decodes a json.RawMessage and leaves every other value unchanged.
func unwrapJSON(value any) (any, bool) {
	if raw, ok := value.(json.RawMessage); ok {
		decoded, err := decodeJSONValue(raw)
		if err != nil {
			return nil, false
		}
		return decoded, true
	}
	return value, true
}

// objectField reads one key from an object value, including one still held as json.RawMessage.
// Missing keys and non-objects report false.
func objectField(value any, key string) (any, bool) {
	value, ok := unwrapJSON(value)
	if !ok {
		return nil, false
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, false
	}
	field, ok := object[key]
	return field, ok
}

type jsonNodeKind uint8

const (
	jsonNull jsonNodeKind = iota
	jsonBool
	jsonNumber
	jsonString
	jsonArray
	jsonObject
)

type jsonNode struct {
	kind       jsonNodeKind
	fields     []jsonField
	items      []*jsonNode
	scalar     any
	orderKnown bool
}

type jsonField struct {
	key   string
	value *jsonNode
}

func (n *jsonNode) putField(key string, value *jsonNode) {
	for i := range n.fields {
		if n.fields[i].key == key {
			n.fields[i].value = value
			return
		}
	}
	n.fields = append(n.fields, jsonField{key: key, value: value})
}

func (n *jsonNode) field(key string) *jsonNode {
	for i := range n.fields {
		if n.fields[i].key == key {
			return n.fields[i].value
		}
	}
	return nil
}

// parseJSONNode parses one JSON value into a tree that remembers object key order. Standard Go
// maps sort keys when marshalled, so they cannot answer whether two otherwise equal objects kept
// the same order.
func parseJSONNode(data []byte) (*jsonNode, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	node, err := readJSONNode(decoder)
	if err != nil {
		return nil, err
	}
	if token, err := decoder.Token(); err != io.EOF {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("trailing JSON token %v", token)
	}
	return node, nil
}

func readJSONNode(decoder *json.Decoder) (*jsonNode, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	switch value := token.(type) {
	case json.Delim:
		switch value {
		case '{':
			node := &jsonNode{kind: jsonObject, orderKnown: true}
			for decoder.More() {
				keyToken, err := decoder.Token()
				if err != nil {
					return nil, err
				}
				key, ok := keyToken.(string)
				if !ok {
					return nil, fmt.Errorf("object key is %T, not a string", keyToken)
				}
				child, err := readJSONNode(decoder)
				if err != nil {
					return nil, err
				}
				node.putField(key, child)
			}
			end, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			if delimiter, ok := end.(json.Delim); !ok || delimiter != '}' {
				return nil, fmt.Errorf("object ends with %v, not }", end)
			}
			return node, nil
		case '[':
			node := &jsonNode{kind: jsonArray}
			for decoder.More() {
				child, err := readJSONNode(decoder)
				if err != nil {
					return nil, err
				}
				node.items = append(node.items, child)
			}
			end, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			if delimiter, ok := end.(json.Delim); !ok || delimiter != ']' {
				return nil, fmt.Errorf("array ends with %v, not ]", end)
			}
			return node, nil
		default:
			return nil, fmt.Errorf("unexpected JSON delimiter %q", value)
		}
	case string:
		return &jsonNode{kind: jsonString, scalar: value}, nil
	case json.Number:
		return &jsonNode{kind: jsonNumber, scalar: value}, nil
	case bool:
		return &jsonNode{kind: jsonBool, scalar: value}, nil
	case nil:
		return &jsonNode{kind: jsonNull}, nil
	default:
		return nil, fmt.Errorf("unexpected JSON token %T", token)
	}
}

// orderedJSON converts a Go value to a JSON node. Values parsed from json.RawMessage keep object
// order. A plain map has already lost its original order, so only its descendants still held as
// json.RawMessage can be checked for order.
func orderedJSON(value any) (*jsonNode, error) {
	if raw, ok := value.(json.RawMessage); ok {
		return parseJSONNode(raw)
	}
	switch typed := value.(type) {
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		node := &jsonNode{kind: jsonObject}
		for _, key := range keys {
			child, err := orderedJSON(typed[key])
			if err != nil {
				return nil, err
			}
			node.fields = append(node.fields, jsonField{key: key, value: child})
		}
		return node, nil
	case []any:
		node := &jsonNode{kind: jsonArray}
		for _, item := range typed {
			child, err := orderedJSON(item)
			if err != nil {
				return nil, err
			}
			node.items = append(node.items, child)
		}
		return node, nil
	case nil:
		return &jsonNode{kind: jsonNull}, nil
	case string:
		return &jsonNode{kind: jsonString, scalar: typed}, nil
	case json.Number:
		return &jsonNode{kind: jsonNumber, scalar: typed}, nil
	case bool:
		return &jsonNode{kind: jsonBool, scalar: typed}, nil
	default:
		raw, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		decoded, err := decodeJSONValue(raw)
		if err != nil {
			return nil, err
		}
		return orderedJSON(decoded)
	}
}

func (n *jsonNode) equal(other *jsonNode) bool {
	if n.kind != other.kind {
		return false
	}
	switch n.kind {
	case jsonObject:
		if len(n.fields) != len(other.fields) {
			return false
		}
		for _, field := range n.fields {
			opposite := other.field(field.key)
			if opposite == nil || !field.value.equal(opposite) {
				return false
			}
		}
		return true
	case jsonArray:
		if len(n.items) != len(other.items) {
			return false
		}
		for i := range n.items {
			if !n.items[i].equal(other.items[i]) {
				return false
			}
		}
		return true
	case jsonNumber:
		return jsonNumbersEqual(n.scalar.(json.Number), other.scalar.(json.Number))
	case jsonNull:
		return true
	default:
		return n.scalar == other.scalar
	}
}

// sameObjectOrder compares only the object key sequences that both sides still know. Semantic
// equality is checked first by equal, so this can recurse by key rather than position.
func (n *jsonNode) sameObjectOrder(other *jsonNode) bool {
	if n.kind != other.kind {
		return false
	}
	switch n.kind {
	case jsonObject:
		if n.orderKnown && other.orderKnown {
			if len(n.fields) != len(other.fields) {
				return false
			}
			for i := range n.fields {
				if n.fields[i].key != other.fields[i].key ||
					!n.fields[i].value.sameObjectOrder(other.fields[i].value) {
					return false
				}
			}
			return true
		}
		for _, field := range n.fields {
			opposite := other.field(field.key)
			if opposite == nil || !field.value.sameObjectOrder(opposite) {
				return false
			}
		}
		return true
	case jsonArray:
		if len(n.items) != len(other.items) {
			return false
		}
		for i := range n.items {
			if !n.items[i].sameObjectOrder(other.items[i]) {
				return false
			}
		}
		return true
	default:
		return true
	}
}

// parsedJSONNumber mirrors serde_json's Number representation without arbitrary_precision:
// non-negative integers that fit u64 and negative integers that fit i64 are integers, while
// decimals, exponents, negative zero, and out-of-range integers are floats. Equality distinguishes
// those variants, as serde_json's PartialEq does.
type parsedJSONNumber struct {
	kind     byte
	unsigned uint64
	signed   int64
	fraction float64
}

func parseJSONNumber(number json.Number) parsedJSONNumber {
	text := number.String()
	negative := strings.HasPrefix(text, "-")
	unsignedText := strings.TrimPrefix(text, "-")
	if !strings.ContainsAny(unsignedText, ".eE") {
		if magnitude, err := strconv.ParseUint(unsignedText, 10, 64); err == nil {
			if !negative {
				return parsedJSONNumber{kind: 'u', unsigned: magnitude}
			}
			if magnitude == 0 {
				return parsedJSONNumber{kind: 'f', fraction: -0.0}
			}
			if magnitude <= 1<<63 {
				if magnitude == 1<<63 {
					return parsedJSONNumber{kind: 'i', signed: -1 << 63}
				}
				return parsedJSONNumber{kind: 'i', signed: -int64(magnitude)}
			}
		}
	}
	fraction, _ := strconv.ParseFloat(text, 64)
	return parsedJSONNumber{kind: 'f', fraction: fraction}
}

func jsonNumbersEqual(left, right json.Number) bool {
	leftNumber := parseJSONNumber(left)
	rightNumber := parseJSONNumber(right)
	if leftNumber.kind != rightNumber.kind {
		return false
	}
	switch leftNumber.kind {
	case 'u':
		return leftNumber.unsigned == rightNumber.unsigned
	case 'i':
		return leftNumber.signed == rightNumber.signed
	default:
		return leftNumber.fraction == rightNumber.fraction
	}
}

func sameJSONValue(left, right any) bool {
	leftNode, err := orderedJSON(left)
	if err != nil {
		return false
	}
	rightNode, err := orderedJSON(right)
	if err != nil {
		return false
	}
	return leftNode.equal(rightNode)
}

// sameListedValue requires both semantic equality and, where the source JSON still carries it,
// the same object key order. A listed input and result name exactly what was reviewed.
func sameListedValue(listed, observed any) bool {
	listedNode, err := orderedJSON(listed)
	if err != nil {
		return false
	}
	observedNode, err := orderedJSON(observed)
	if err != nil {
		return false
	}
	return listedNode.equal(observedNode) && listedNode.sameObjectOrder(observedNode)
}

func cloneJSONValue(value any) any {
	switch typed := value.(type) {
	case json.RawMessage:
		return json.RawMessage(append([]byte(nil), typed...))
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			out[key] = cloneJSONValue(item)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = cloneJSONValue(item)
		}
		return out
	default:
		return value
	}
}
