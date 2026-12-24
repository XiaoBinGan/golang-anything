package httpflow

import (
	"fmt"
	"strconv"
	"strings"
)

// ScalarKind is the JSON type a response binding carries.
type ScalarKind string

const (
	// ScalarString is a nonempty JSON string.
	ScalarString ScalarKind = "string"
	// ScalarInteger is a JSON integer that fits in int64 or uint64.
	ScalarInteger ScalarKind = "integer"
)

// Value is one bound response scalar. Text is the unquoted string or the
// canonical decimal integer.
type Value struct {
	kind ScalarKind
	text string
}

// Kind reports whether the bound value is a string or an integer.
func (v Value) Kind() ScalarKind { return v.kind }

// Text returns the value used in path substitution.
func (v Value) Text() string { return v.text }

// Bindings holds response values captured so far in one replay run. The zero
// value is ready to use.
type Bindings struct {
	values map[string]Value
}

// NewBindings returns an empty binding set.
func NewBindings() *Bindings {
	return &Bindings{values: make(map[string]Value)}
}

// Lookup returns a binding captured by an earlier response.
func (b *Bindings) Lookup(name string) (Value, bool) {
	if b == nil {
		return Value{}, false
	}
	value, ok := b.values[name]
	return value, ok
}

// RequestPath substitutes complete {{name}} segments in a local request path.
// The value is percent-encoded as one segment; queries and other path bytes
// are left exactly as recorded. Dot segments are refused.
func (b *Bindings) RequestPath(path string) (string, error) {
	refs, err := pathRefs(path)
	if err != nil {
		return "", err
	}
	if len(refs) == 0 {
		return path, nil
	}
	var out strings.Builder
	pos := 0
	for _, ref := range refs {
		var value Value
		var ok bool
		if b != nil {
			value, ok = b.values[ref.name]
		}
		if !ok {
			return "", fmt.Errorf("missing path binding %s", ref.name)
		}
		text := value.Text()
		if text == "." || text == ".." {
			return "", fmt.Errorf("binding %s cannot be a dot path segment", ref.name)
		}
		out.WriteString(path[pos:ref.start])
		out.WriteString(percentEncode(text))
		pos = ref.end
	}
	out.WriteString(path[pos:])
	return out.String(), nil
}

func percentEncode(text string) string {
	const hex = "0123456789ABCDEF"
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		b := text[i]
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') ||
			b == '-' || b == '.' || b == '_' || b == '~' {
			out.WriteByte(b)
			continue
		}
		out.WriteByte('%')
		out.WriteByte(hex[b>>4])
		out.WriteByte(hex[b&0x0f])
	}
	return out.String()
}

func scalarFromJSON(value *jsonValue) (Value, error) {
	switch value.kind {
	case jsonString:
		if value.text == "" {
			return Value{}, fmt.Errorf("a response binding must be a nonempty string or integer")
		}
		return Value{kind: ScalarString, text: value.text}, nil
	case jsonNumber:
		text := value.text
		if strings.ContainsAny(text, ".eE") {
			return Value{}, fmt.Errorf("a response binding must be a nonempty string or integer")
		}
		if strings.HasPrefix(text, "-") {
			n, err := strconv.ParseInt(text, 10, 64)
			if err != nil {
				return Value{}, fmt.Errorf("a response binding must be a nonempty string or integer")
			}
			return Value{kind: ScalarInteger, text: strconv.FormatInt(n, 10)}, nil
		}
		n, err := strconv.ParseUint(text, 10, 64)
		if err != nil {
			return Value{}, fmt.Errorf("a response binding must be a nonempty string or integer")
		}
		return Value{kind: ScalarInteger, text: strconv.FormatUint(n, 10)}, nil
	default:
		return Value{}, fmt.Errorf("a response binding must be a nonempty string or integer")
	}
}

func (value *jsonValue) scalar() (Value, error) {
	return scalarFromJSON(value)
}

func bindingMarker(name string, kind ScalarKind) *jsonValue {
	return &jsonValue{
		kind: jsonObject,
		fields: []jsonField{
			{key: "$flow_binding", value: &jsonValue{kind: jsonString, text: name}},
			{key: "type", value: &jsonValue{kind: jsonString, text: string(kind)}},
		},
	}
}

// Response checks the expected status, captures scalar JSON values, validates
// response_refs against the untouched response, and replaces those referenced
// values with {"$flow_binding":name,"type":kind}. Bindings are committed only
// after the entire step succeeds, so a bad response cannot seed a later request.
func (b *Bindings) Response(flow Flow, status int, body []byte) ([]byte, error) {
	if status != int(flow.ExpectStatus) {
		return nil, fmt.Errorf("expected flow status %d, got %d", flow.ExpectStatus, status)
	}
	if len(flow.Capture) == 0 && len(flow.ResponseRefs) == 0 {
		return body, nil
	}
	next := make(map[string]Value, len(flow.Capture))
	if b != nil {
		for name, value := range b.values {
			next[name] = value
		}
	}
	references, err := flow.References()
	if err != nil {
		return nil, err
	}
	for _, pointer := range sortedKeys(references) {
		if err := checkPointer(pointer); err != nil {
			return nil, err
		}
	}
	document, err := parseJSON(body)
	if err != nil {
		return nil, fmt.Errorf("flow response must be valid JSON with unique keys: %w", err)
	}
	for _, name := range sortedKeys(flow.Capture) {
		pointer := flow.Capture[name]
		if err := checkPointer(pointer); err != nil {
			return nil, err
		}
		captured, ok := document.pointer(pointer)
		if !ok {
			return nil, fmt.Errorf("capture %s: missing response pointer %s", name, pointer)
		}
		value, err := scalarFromJSON(captured)
		if err != nil {
			return nil, fmt.Errorf("capture %s: %w", name, err)
		}
		if _, duplicate := next[name]; duplicate {
			return nil, fmt.Errorf("duplicate capture %s", name)
		}
		next[name] = value
	}
	for _, pointer := range sortedKeys(references) {
		name := references[pointer]
		actual, ok := document.pointer(pointer)
		if !ok {
			return nil, fmt.Errorf("missing response reference %s", pointer)
		}
		expected, ok := next[name]
		if !ok {
			return nil, fmt.Errorf("missing response binding %s", name)
		}
		value, err := actual.scalar()
		if err != nil || value.kind != expected.kind || value.text != expected.text {
			return nil, fmt.Errorf("response reference %s does not match binding %s", pointer, name)
		}
	}
	for _, pointer := range sortedKeys(references) {
		name := references[pointer]
		target, ok := document.pointer(pointer)
		if !ok {
			return nil, fmt.Errorf("response reference was replaced by an overlapping pointer")
		}
		kind, err := target.scalar()
		if err != nil {
			return nil, err
		}
		if !document.replace(pointer, bindingMarker(name, kind.kind)) {
			return nil, fmt.Errorf("response reference was replaced by an overlapping pointer")
		}
	}
	rewritten := document.encoded()
	if b == nil {
		b = &Bindings{}
	}
	b.values = next
	return rewritten, nil
}
