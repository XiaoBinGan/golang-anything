package wire

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"unicode/utf16"
)

const mismatchPrefix = "TypeError: the port returned "

func mismatch(want string, v any) error {
	text, err := json.Marshal(v)
	if err != nil {
		text = []byte(fmt.Sprint(v))
	}
	return fmt.Errorf("%s%s where the original returns %s", mismatchPrefix, text, want)
}

func floatValue(x float64) any {
	switch {
	case math.IsNaN(x):
		return map[string]any{"$num": "NaN"}
	case math.IsInf(x, 1):
		return map[string]any{"$num": "Infinity"}
	case math.IsInf(x, -1):
		return map[string]any{"$num": "-Infinity"}
	case x == 0 && math.Signbit(x):
		return map[string]any{"$num": "-0"}
	default:
		return x
	}
}

func numberAsFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int8:
		return float64(x), true
	case int16:
		return float64(x), true
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint:
		return float64(x), true
	case uint8:
		return float64(x), true
	case uint16:
		return float64(x), true
	case uint32:
		return float64(x), true
	case uint64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

// valueFloat is the inverse of floatValue: a number, or an object whose "$num" member names one
// of the four non-JSON numbers.
func valueFloat(v any) (float64, bool) {
	if f, ok := numberAsFloat(v); ok {
		return f, true
	}
	m, ok := v.(map[string]any)
	if !ok {
		return 0, false
	}
	name, ok := m["$num"].(string)
	if !ok {
		return 0, false
	}
	switch name {
	case "NaN":
		return math.NaN(), true
	case "Infinity":
		return math.Inf(1), true
	case "-Infinity":
		return math.Inf(-1), true
	case "-0":
		return math.Copysign(0, -1), true
	default:
		return 0, false
	}
}

func floatAsInt64(f float64) (int64, bool) {
	if math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f {
		return 0, false
	}
	if f < -9223372036854775808.0 || f >= 9223372036854775808.0 {
		return 0, false
	}
	return int64(f), true
}

// asI64 accepts an integer or a finite, integral float in int64's range, as Value::as_i64 plus
// the float fallback in write_value upstream do.
func asI64(v any) (int64, bool) {
	switch x := v.(type) {
	case int:
		return int64(x), true
	case int8:
		return int64(x), true
	case int16:
		return int64(x), true
	case int32:
		return int64(x), true
	case int64:
		return x, true
	case uint:
		if uint64(x) <= math.MaxInt64 {
			return int64(x), true
		}
	case uint8:
		return int64(x), true
	case uint16:
		return int64(x), true
	case uint32:
		return int64(x), true
	case uint64:
		if x <= math.MaxInt64 {
			return int64(x), true
		}
	case float32:
		return floatAsInt64(float64(x))
	case float64:
		return floatAsInt64(x)
	case json.Number:
		if i, err := strconv.ParseInt(x.String(), 10, 64); err == nil {
			return i, true
		}
		if f, err := x.Float64(); err == nil {
			return floatAsInt64(f)
		}
	}
	return 0, false
}

func marker(v any, key string) (any, bool) {
	m, ok := v.(map[string]any)
	if !ok || len(m) != 1 {
		return nil, false
	}
	x, ok := m[key]
	return x, ok
}

func isUndefined(v any) bool {
	_, ok := marker(v, "$undefined")
	return ok
}

func validUTF16(units []uint16) bool {
	for i := 0; i < len(units); i++ {
		u := units[i]
		switch {
		case u >= 0xD800 && u <= 0xDBFF:
			if i+1 >= len(units) || units[i+1] < 0xDC00 || units[i+1] > 0xDFFF {
				return false
			}
			i++
		case u >= 0xDC00 && u <= 0xDFFF:
			return false
		}
	}
	return true
}

func jsonUnits(units []uint16) []any {
	out := make([]any, len(units))
	for i, u := range units {
		out[i] = float64(u)
	}
	return out
}

// jsString turns UTF-16 code units into a string, or into a {"$utf16": [...]} marker when a lone
// surrogate has no valid UTF-8 form.
func jsString(units []uint16) any {
	if validUTF16(units) {
		return string(utf16.Decode(units))
	}
	return map[string]any{"$utf16": jsonUnits(units)}
}

// jsNumber turns a JS number into the JSON-shaped value serde_json would hold: an integer in the
// int64/uint64 ranges when the shortest decimal representation parses as one, a marker for NaN,
// the infinities or -0, and a float otherwise.
func jsNumber(x float64) any {
	if !math.IsNaN(x) && !math.IsInf(x, 0) && !(x == 0 && math.Signbit(x)) && math.Trunc(x) == x {
		digits := strconv.FormatFloat(x, 'f', -1, 64)
		if n, err := strconv.ParseInt(digits, 10, 64); err == nil {
			return n
		}
		if n, err := strconv.ParseUint(digits, 10, 64); err == nil {
			return n
		}
	}
	return floatValue(x)
}

func unitNumber(v any) (uint16, bool) {
	switch x := v.(type) {
	case uint16:
		return x, true
	case int:
		if x >= 0 && x <= math.MaxUint16 {
			return uint16(x), true
		}
	case int8:
		if x >= 0 {
			return uint16(x), true
		}
	case int16:
		if x >= 0 {
			return uint16(x), true
		}
	case int32:
		if x >= 0 && x <= math.MaxUint16 {
			return uint16(x), true
		}
	case int64:
		if x >= 0 && x <= math.MaxUint16 {
			return uint16(x), true
		}
	case uint:
		if x <= math.MaxUint16 {
			return uint16(x), true
		}
	case uint8:
		return uint16(x), true
	case uint32:
		if x <= math.MaxUint16 {
			return uint16(x), true
		}
	case uint64:
		if x <= math.MaxUint16 {
			return uint16(x), true
		}
	case float32:
		return floatUnit(float64(x))
	case float64:
		return floatUnit(x)
	case json.Number:
		if n, err := strconv.ParseUint(x.String(), 10, 16); err == nil {
			return uint16(n), true
		}
		if f, err := x.Float64(); err == nil {
			return floatUnit(f)
		}
	}
	return 0, false
}

func floatUnit(f float64) (uint16, bool) {
	if math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f || f < 0 || f > math.MaxUint16 {
		return 0, false
	}
	return uint16(f), true
}

// writeUnits16 writes a schema Str16 value: a Go string uses tag 1 and UTF-16 encoding, while a
// {"$utf16": [...]} marker (or a UTF16 slice) uses tag 4 and keeps its raw code units.
func writeUnits16(w *Writer, v any) bool {
	switch x := v.(type) {
	case string:
		w.String16(x)
		return true
	case UTF16:
		w.Units([]uint16(x))
		return true
	case []uint16:
		w.Units(x)
		return true
	}
	raw, ok := marker(v, "$utf16")
	if !ok {
		return false
	}
	var items []any
	switch x := raw.(type) {
	case []any:
		items = x
	case []uint16:
		w.Units(x)
		return true
	default:
		return false
	}
	units := make([]uint16, len(items))
	for i, item := range items {
		u, ok := unitNumber(item)
		if !ok {
			return false
		}
		units[i] = u
	}
	w.Units(units)
	return true
}

func asMap(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	return m, ok
}

func asArray(v any) ([]any, bool) {
	a, ok := v.([]any)
	return a, ok
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// dynSchema returns the dynamic schema; a function keeps the package init-task free.
func dynSchema() *Schema { return &Schema{Kind: SchemaKindDyn} }

// ReadValue reads a value of schema as a JSON-shaped Go value. I64 is int64, ordinary F64/Num
// values are numbers (with integral JS numbers becoming int64 or uint64), null is nil, strings are
// string, and JS NaN/infinities/-0 and lone surrogates become the same "$num" and "$utf16" markers
// the generated Rust runtime uses.
func ReadValue(r *Reader, schema *Schema) (any, error) {
	if schema == nil {
		schema = dynSchema()
	}
	switch schema.Kind {
	case SchemaKindI64:
		return r.I64()
	case SchemaKindF64:
		x, err := r.F64()
		if err != nil {
			return nil, err
		}
		return floatValue(x), nil
	case SchemaKindBool:
		return r.Bool()
	case SchemaKindStr:
		s, present, err := r.OptString()
		if err != nil {
			return nil, err
		}
		if !present {
			return nil, nil
		}
		return s, nil
	case SchemaKindOpt:
		tag, err := r.Tag()
		if err != nil {
			return nil, err
		}
		if tag == 0 {
			return nil, nil
		}
		return ReadValue(r, schema.Elem)
	case SchemaKindList:
		tag, err := r.Tag()
		if err != nil {
			return nil, err
		}
		if tag == 0 {
			return nil, nil
		}
		n, err := r.Count()
		if err != nil {
			return nil, err
		}
		out := make([]any, 0, min(n, maxPrealloc))
		for i := 0; i < n; i++ {
			value, err := ReadValue(r, schema.Elem)
			if err != nil {
				return nil, err
			}
			out = append(out, value)
		}
		return out, nil
	case SchemaKindMap:
		tag, err := r.Tag()
		if err != nil {
			return nil, err
		}
		if tag == 0 {
			return nil, nil
		}
		n, err := r.Count()
		if err != nil {
			return nil, err
		}
		out := make(map[string]any, min(n, maxPrealloc))
		for i := 0; i < n; i++ {
			key, err := r.String()
			if err != nil {
				return nil, err
			}
			value, err := ReadValue(r, schema.Elem)
			if err != nil {
				return nil, err
			}
			out[key] = value
		}
		return out, nil
	case SchemaKindStruct:
		tag, err := r.Tag()
		if err != nil {
			return nil, err
		}
		if tag == 0 {
			return nil, nil
		}
		out := make(map[string]any, len(schema.Fields))
		for _, field := range schema.Fields {
			value, err := ReadValue(r, field.Schema)
			if err != nil {
				return nil, err
			}
			out[field.Key] = value
		}
		return out, nil
	case SchemaKindTuple:
		out := make([]any, 0, len(schema.Items))
		for _, item := range schema.Items {
			value, err := ReadValue(r, item)
			if err != nil {
				return nil, err
			}
			out = append(out, value)
		}
		return out, nil
	case SchemaKindNum:
		x, err := r.F64()
		if err != nil {
			return nil, err
		}
		return jsNumber(x), nil
	case SchemaKindStr16:
		units, err := r.Units()
		if err != nil {
			return nil, err
		}
		return jsString(units), nil
	case SchemaKindOptJs:
		tag, err := r.Tag()
		if err != nil {
			return nil, err
		}
		switch tag {
		case 1:
			return ReadValue(r, schema.Elem)
		case 2:
			return nil, nil
		default:
			return map[string]any{"$undefined": true}, nil
		}
	case SchemaKindObj:
		n, err := r.Tag()
		if err != nil {
			return nil, err
		}
		out := make(map[string]any, int(n))
		for i := 0; i < int(n); i++ {
			index, err := r.Tag()
			if err != nil {
				return nil, err
			}
			if index < 255 && int(index) < len(schema.Fields) {
				field := schema.Fields[index]
				value, err := ReadValue(r, field.Schema)
				if err != nil {
					return nil, err
				}
				out[field.Key] = value
				continue
			}
			key, err := r.String16()
			if err != nil {
				return nil, err
			}
			value, err := readDyn(r)
			if err != nil {
				return nil, err
			}
			out[key] = value
		}
		return out, nil
	case SchemaKindMap16:
		tag, err := r.Tag()
		if err != nil {
			return nil, err
		}
		if tag == 0 {
			return nil, nil
		}
		n, err := r.Count()
		if err != nil {
			return nil, err
		}
		out := make(map[string]any, min(n, maxPrealloc))
		for i := 0; i < n; i++ {
			key, err := r.String16()
			if err != nil {
				return nil, err
			}
			value, err := ReadValue(r, schema.Elem)
			if err != nil {
				return nil, err
			}
			out[key] = value
		}
		return out, nil
	case SchemaKindDyn:
		return readDyn(r)
	default:
		return nil, fmt.Errorf("TypeError: unknown schema kind %d", schema.Kind)
	}
}

// WriteValue writes a JSON-shaped Go value as schema. It rejects values that do not fit the
// original return type with an error beginning "TypeError: the port returned ", matching the
// generated runtime so a JS bridge can fall back to JSON.
func WriteValue(w *Writer, v any, schema *Schema) error {
	if schema == nil {
		schema = dynSchema()
	}
	switch schema.Kind {
	case SchemaKindI64:
		n, ok := asI64(v)
		if !ok {
			return mismatch("an integer", v)
		}
		w.I64(n)
	case SchemaKindF64:
		x, ok := valueFloat(v)
		if !ok {
			return mismatch("a float", v)
		}
		w.F64(x)
	case SchemaKindBool:
		b, ok := v.(bool)
		if !ok {
			return mismatch("a bool", v)
		}
		w.Bool(b)
	case SchemaKindStr:
		switch x := v.(type) {
		case nil:
			w.Tag(0)
		case string:
			w.String(x)
		default:
			return mismatch("a string", v)
		}
	case SchemaKindOpt:
		if v == nil {
			w.Tag(0)
			return nil
		}
		w.Tag(1)
		return WriteValue(w, v, schema.Elem)
	case SchemaKindList:
		if v == nil {
			w.Tag(0)
			return nil
		}
		items, ok := asArray(v)
		if !ok {
			return mismatch("a list", v)
		}
		w.Tag(1)
		w.Count(len(items))
		for _, item := range items {
			if err := WriteValue(w, item, schema.Elem); err != nil {
				return err
			}
		}
	case SchemaKindMap:
		if v == nil {
			w.Tag(0)
			return nil
		}
		m, ok := asMap(v)
		if !ok {
			return mismatch("a map", v)
		}
		w.Tag(1)
		w.Count(len(m))
		for _, key := range sortedKeys(m) {
			w.String(key)
			if err := WriteValue(w, m[key], schema.Elem); err != nil {
				return err
			}
		}
	case SchemaKindStruct:
		if v == nil {
			w.Tag(0)
			return nil
		}
		m, ok := asMap(v)
		if !ok {
			return mismatch("a struct", v)
		}
		w.Tag(1)
		for _, field := range schema.Fields {
			if err := WriteValue(w, m[field.Key], field.Schema); err != nil {
				return err
			}
		}
	case SchemaKindTuple:
		items, ok := asArray(v)
		if !ok || len(items) != len(schema.Items) {
			return mismatch("several results", v)
		}
		for i, item := range items {
			if err := WriteValue(w, item, schema.Items[i]); err != nil {
				return err
			}
		}
	case SchemaKindNum:
		x, ok := valueFloat(v)
		if !ok {
			return mismatch("a number", v)
		}
		w.F64(x)
	case SchemaKindStr16:
		if !writeUnits16(w, v) {
			return mismatch("a string", v)
		}
	case SchemaKindOptJs:
		if isUndefined(v) {
			w.Tag(0)
			return nil
		}
		if v == nil {
			w.Tag(2)
			return nil
		}
		w.Tag(1)
		return WriteValue(w, v, schema.Elem)
	case SchemaKindObj:
		m, ok := asMap(v)
		if !ok {
			return mismatch("an object", v)
		}
		if len(m) > math.MaxUint8 {
			return mismatch("an object of at most 255 keys", v)
		}
		w.Tag(byte(len(m)))
		for _, key := range sortedKeys(m) {
			index := -1
			for i, field := range schema.Fields {
				if field.Key == key {
					index = i
					break
				}
			}
			if index >= 0 && index < 255 {
				w.Tag(byte(index))
				if err := WriteValue(w, m[key], schema.Fields[index].Schema); err != nil {
					return err
				}
				continue
			}
			w.Tag(255)
			w.String16(key)
			if err := writeDyn(w, m[key]); err != nil {
				return err
			}
		}
	case SchemaKindMap16:
		if v == nil {
			w.Tag(0)
			return nil
		}
		m, ok := asMap(v)
		if !ok {
			return mismatch("a record", v)
		}
		w.Tag(1)
		w.Count(len(m))
		for _, key := range sortedKeys(m) {
			w.String16(key)
			if err := WriteValue(w, m[key], schema.Elem); err != nil {
				return err
			}
		}
	case SchemaKindDyn:
		return writeDyn(w, v)
	default:
		return fmt.Errorf("TypeError: unknown schema kind %d", schema.Kind)
	}
	return nil
}
