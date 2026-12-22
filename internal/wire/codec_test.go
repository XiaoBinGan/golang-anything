package wire

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
)

func TestBinaryLayoutAndPrimitiveRoundTrip(t *testing.T) {
	w := NewWriter()
	w.Tag(1)
	w.Count(258)
	w.I64(-2)
	w.F64(1.5)
	w.Bool(true)
	w.Bool(false)
	w.String("hé")
	w.String16("😀")
	w.Units([]uint16{0xd800})

	want := []byte{
		0x01,
		0x02, 0x01, 0x00, 0x00,
		0xfe, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0xf8, 0x3f,
		0x01, 0x00,
		0x01, 0x03, 0x00, 0x00, 0x00, 'h', 0xc3, 0xa9,
		0x01, 0x02, 0x00, 0x00, 0x00, 0x3d, 0xd8, 0x00, 0xde,
		0x04, 0x01, 0x00, 0x00, 0x00, 0x00, 0xd8,
	}
	if got := w.Bytes(); !bytes.Equal(got, want) {
		t.Fatalf("bytes = % x\nwant    % x", got, want)
	}

	r := NewReader(w.Bytes())
	if tag, err := r.Tag(); err != nil || tag != 1 {
		t.Fatalf("Tag = %d, %v", tag, err)
	}
	if n, err := r.Count(); err != nil || n != 258 {
		t.Fatalf("Count = %d, %v", n, err)
	}
	if n, err := r.I64(); err != nil || n != -2 {
		t.Fatalf("I64 = %d, %v", n, err)
	}
	if x, err := r.F64(); err != nil || x != 1.5 {
		t.Fatalf("F64 = %v, %v", x, err)
	}
	if b, err := r.Bool(); err != nil || !b {
		t.Fatalf("Bool true = %v, %v", b, err)
	}
	if b, err := r.Bool(); err != nil || b {
		t.Fatalf("Bool false = %v, %v", b, err)
	}
	if s, present, err := r.OptString(); err != nil || !present || s != "hé" {
		t.Fatalf("OptString = %q, %v, %v", s, present, err)
	}
	if s, err := r.String16(); err != nil || s != "😀" {
		t.Fatalf("String16 = %q, %v", s, err)
	}
	if units, err := r.Units(); err != nil || !reflect.DeepEqual(units, []uint16{0xd800}) {
		t.Fatalf("Units = %#v, %v", units, err)
	}
	if r.Remaining() != 0 || r.Position() != len(want) {
		t.Fatalf("reader left %d bytes at %d", r.Remaining(), r.Position())
	}
}

func TestZeroWriterAndReuse(t *testing.T) {
	var w Writer
	w.Tag(1)
	if w.Len() != 1 {
		t.Fatalf("zero-value Writer length = %d", w.Len())
	}
	w.Reset()
	w.String("x")
	if w.Len() != 6 {
		t.Fatalf("reset Writer length = %d", w.Len())
	}
	if got := w.Bytes(); !bytes.Equal(got, []byte{1, 1, 0, 0, 0, 'x'}) {
		t.Fatalf("bytes = % x", got)
	}
}

func TestNullableAndContainerHelpers(t *testing.T) {
	// Nullable scalars and options.
	{
		w := NewWriter()
		w.Tag(0)
		w.Tag(1)
		w.I64(42)
		r := NewReader(w.Bytes())
		if s, present, err := r.OptString(); err != nil || present || s != "" {
			t.Fatalf("null OptString = %q, %v, %v", s, present, err)
		}
		if _, err := NewReader([]byte{0}).String(); !errors.Is(err, ErrNullString) {
			t.Fatalf("String on null = %v, want ErrNullString", err)
		}
		value, present, err := ReadOpt(r, (*Reader).I64)
		if err != nil || !present || value != 42 {
			t.Fatalf("ReadOpt = %d, %v, %v", value, present, err)
		}
	}
	{
		r := NewReader([]byte{0})
		if _, err := ReadRequired(r, (*Reader).I64); !errors.Is(err, ErrNullValue) {
			t.Fatalf("ReadRequired(null) = %v, want ErrNullValue", err)
		}
	}
	{
		r := NewReader([]byte{1, 0, 0, 0})
		if _, err := ReadList(r, (*Reader).I64); !errors.Is(err, ErrShort) {
			t.Fatalf("truncated list = %v, want ErrShort", err)
		}
	}
	// Lists.
	{
		w := NewWriter()
		w.Tag(1)
		w.Count(2)
		w.I64(7)
		w.I64(-3)
		got, err := ReadList(NewReader(w.Bytes()), (*Reader).I64)
		if err != nil || !reflect.DeepEqual(got, []int64{7, -3}) {
			t.Fatalf("ReadList = %#v, %v", got, err)
		}
		empty, err := ReadList(NewReader([]byte{0}), (*Reader).I64)
		if err != nil || empty == nil || len(empty) != 0 {
			t.Fatalf("null ReadList = %#v, %v", empty, err)
		}
	}
	// Maps with UTF-8 keys.
	{
		w := NewWriter()
		w.Tag(1)
		w.Count(2)
		w.String("a")
		w.I64(1)
		w.String("b")
		w.I64(2)
		got, err := ReadMap(NewReader(w.Bytes()), (*Reader).I64)
		want := map[string]int64{"a": 1, "b": 2}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("ReadMap = %#v, %v", got, err)
		}
		empty, err := ReadMap(NewReader([]byte{0}), (*Reader).I64)
		if err != nil || empty == nil || len(empty) != 0 {
			t.Fatalf("null ReadMap = %#v, %v", empty, err)
		}
		bad := NewReader([]byte{1, 1, 0, 0, 0, 0})
		if _, err := ReadMap(bad, (*Reader).I64); !errors.Is(err, ErrNullString) {
			t.Fatalf("map with null key = %v, want ErrNullString", err)
		}
	}
	// JS optional values: 0 undefined, 2 null, and every other non-1 tag absent.
	{
		for _, tag := range []byte{0, 2, 3} {
			r := NewReader([]byte{tag, 9, 0, 0, 0, 0, 0, 0, 0})
			value, present, err := ReadOptJS(r, (*Reader).I64)
			if err != nil || present || value != 0 || r.Remaining() != 8 {
				t.Fatalf("ReadOptJS(tag=%d) = %d, %v, %v, remaining %d", tag, value, present, err, r.Remaining())
			}
		}
		r := NewReader([]byte{1, 9, 0, 0, 0, 0, 0, 0, 0})
		if value, present, err := ReadOptJS(r, (*Reader).I64); err != nil || !present || value != 9 {
			t.Fatalf("ReadOptJS(value) = %d, %v, %v", value, present, err)
		}
		if _, err := ReadRequiredJS(NewReader([]byte{2}), (*Reader).I64); !errors.Is(err, ErrExpectedValue) {
			t.Fatalf("ReadRequiredJS(null) = %v, want ErrExpectedValue", err)
		}
	}
	// UTF-16 keyed records.
	{
		w := NewWriter()
		w.Tag(1)
		w.Count(1)
		w.String16("😀")
		w.I64(3)
		got, err := ReadMap16(NewReader(w.Bytes()), (*Reader).I64)
		want := map[string]int64{"😀": 3}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("ReadMap16 = %#v, %v", got, err)
		}
		empty, err := ReadMap16(NewReader([]byte{0}), (*Reader).I64)
		if err != nil || empty == nil || len(empty) != 0 {
			t.Fatalf("null ReadMap16 = %#v, %v", empty, err)
		}
	}
}

func TestShortReadsAndNullStrings(t *testing.T) {
	tests := []struct {
		name string
		read func(*Reader) error
		data []byte
	}{
		{"tag", func(r *Reader) error { _, err := r.Tag(); return err }, nil},
		{"count", func(r *Reader) error { _, err := r.Count(); return err }, []byte{1, 2, 3}},
		{"i64", func(r *Reader) error { _, err := r.I64(); return err }, []byte{1, 2, 3, 4, 5, 6, 7}},
		{"f64", func(r *Reader) error { _, err := r.F64(); return err }, []byte{1, 2, 3, 4, 5, 6, 7}},
		{"string body", func(r *Reader) error { _, err := r.String(); return err }, []byte{1, 5, 0, 0, 0, 1, 2}},
		{"units body", func(r *Reader) error { _, err := r.Units(); return err }, []byte{4, 2, 0, 0, 0, 1, 2}},
		{"huge units count", func(r *Reader) error { _, err := r.Units(); return err }, []byte{4, 0xff, 0xff, 0xff, 0xff}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.read(NewReader(tc.data)); !errors.Is(err, ErrShort) {
				t.Fatalf("error = %v, want ErrShort", err)
			}
		})
	}

	if _, err := NewReader([]byte{0}).Units(); !errors.Is(err, ErrExpectedString) {
		t.Fatalf("Units(null) = %v, want ErrExpectedString", err)
	}
	if b, err := NewReader([]byte{5}).Bool(); err != nil || !b {
		t.Fatalf("Bool(nonzero) = %v, %v", b, err)
	}
}

func TestStringLossyConversions(t *testing.T) {
	w := NewWriter()
	// Invalid UTF-8: an invalid lead, a valid ASCII byte, and a valid prefix whose last continuation
	// is missing or wrong. Each maximal invalid sequence is one replacement.
	w.Tag(1)
	w.Count(5)
	w.buf = append(w.buf, 0xff, 'a', 0xe2, 0x82, 'A')
	s, err := NewReader(w.Bytes()).String()
	if err != nil || s != "\uFFFDa\uFFFDA" {
		t.Fatalf("lossy UTF-8 = %q, %v", s, err)
	}

	// A truncated sequence at the end is one replacement, not two.
	w.Reset()
	w.Tag(1)
	w.Count(2)
	w.buf = append(w.buf, 0xe2, 0x82)
	s, err = NewReader(w.Bytes()).String()
	if err != nil || s != "\uFFFD" {
		t.Fatalf("truncated UTF-8 = %q, %v", s, err)
	}

	// String16 follows napi: a valid surrogate pair is a rune, a lone surrogate is U+FFFD.
	w.Reset()
	w.Units([]uint16{'A', 0xd83d, 0xde00, 0xd800, 'B'})
	s, err = NewReader(w.Bytes()).String16()
	if err != nil || s != "A😀\uFFFDB" {
		t.Fatalf("String16 = %q, %v", s, err)
	}
}

func TestSchemaValueRoundTrip(t *testing.T) {
	ty := TyStruct{Name: "Row", Fields: []TyField{
		{Name: "ID", Key: "id", Ty: TyI64{Native: "int64"}},
		{Name: "Names", Key: "names", Ty: TyList{Item: TyStr{}, Native: "[]string"}},
		{Name: "Maybe", Key: "maybe", Ty: TyOpt{Inner: TyF64{Native: "double"}}},
		{Name: "Flags", Key: "flags", Ty: TyMap{Value: TyBool{}, Native: "map[string]bool"}},
		{Name: "Pair", Key: "pair", Ty: TyTuple{Items: []Ty{TyStr{}, TyI64{Native: "int64"}}}},
	}}
	schema := SchemaFor(ty)
	in := map[string]any{
		"id":    int64(7),
		"names": []any{"a", "b"},
		"maybe": nil,
		"flags": map[string]any{"ok": true},
		"pair":  []any{"x", int64(2)},
	}
	w := NewWriter()
	if err := WriteValue(w, in, schema); err != nil {
		t.Fatalf("WriteValue: %v", err)
	}
	if got := w.Bytes()[0]; got != 1 {
		t.Fatalf("struct presence = %d, want 1", got)
	}
	got, err := ReadValue(NewReader(w.Bytes()), schema)
	if err != nil {
		t.Fatalf("ReadValue: %v", err)
	}
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("round trip = %#v\nwant       %#v", got, in)
	}

	// A missing optional struct field is written as null.
	w.Reset()
	if err := WriteValue(w, map[string]any{"id": int64(1)}, SchemaFor(TyStruct{Fields: []TyField{
		{Key: "id", Ty: TyI64{}},
		{Key: "maybe", Ty: TyOpt{Inner: TyStr{}}},
	}})); err != nil {
		t.Fatalf("WriteValue with missing optional field: %v", err)
	}
}

func TestSchemaMapWritesKeysSorted(t *testing.T) {
	w := NewWriter()
	schema := SchemaFor(TyMap{Value: TyBool{}})
	if err := WriteValue(w, map[string]any{"b": false, "a": true}, schema); err != nil {
		t.Fatal(err)
	}
	want := []byte{
		1, 2, 0, 0, 0,
		1, 1, 0, 0, 0, 'a', 1,
		1, 1, 0, 0, 0, 'b', 0,
	}
	if got := w.Bytes(); !bytes.Equal(got, want) {
		t.Fatalf("bytes = % x\nwant    % x", got, want)
	}
}

func TestNullableSchemaValuesAreNull(t *testing.T) {
	for _, tc := range []struct {
		name   string
		ty     Ty
		schema *Schema
	}{
		{"str", TyStr{}, SchemaFor(TyStr{})},
		{"list", TyList{Item: TyI64{}}, SchemaFor(TyList{Item: TyI64{}})},
		{"map", TyMap{Value: TyI64{}}, SchemaFor(TyMap{Value: TyI64{}})},
		{"struct", TyStruct{Fields: []TyField{{Key: "x", Ty: TyI64{}}}}, SchemaFor(TyStruct{Fields: []TyField{{Key: "x", Ty: TyI64{}}}})},
		{"opt", TyOpt{Inner: TyI64{}}, SchemaFor(TyOpt{Inner: TyI64{}})},
		{"map16", TyMap16{Value: TyI64{}}, SchemaFor(TyMap16{Value: TyI64{}})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := NewWriter()
			if err := WriteValue(w, nil, tc.schema); err != nil {
				t.Fatalf("WriteValue(nil): %v", err)
			}
			if got := w.Bytes(); !bytes.Equal(got, []byte{0}) {
				t.Fatalf("bytes = % x, want 00", got)
			}
			got, err := ReadValue(NewReader(w.Bytes()), tc.schema)
			if err != nil || got != nil {
				t.Fatalf("ReadValue = %#v, %v; want nil", got, err)
			}
		})
	}
}

func TestSchemaNumbersAndMarkers(t *testing.T) {
	f64 := SchemaFor(TyF64{Native: "double"})
	checks := []struct {
		name  string
		value float64
		want  func(float64) bool
		isNaN bool
		mark  bool
	}{
		{"NaN", math.NaN(), math.IsNaN, true, true},
		{"+Inf", math.Inf(1), func(f float64) bool { return math.IsInf(f, 1) }, false, true},
		{"-Inf", math.Inf(-1), func(f float64) bool { return math.IsInf(f, -1) }, false, true},
		{"-0", math.Copysign(0, -1), func(f float64) bool { return f == 0 && math.Signbit(f) }, false, true},
		{"ordinary", 1.5, func(f float64) bool { return f == 1.5 }, false, false},
	}
	for _, tc := range checks {
		t.Run(tc.name, func(t *testing.T) {
			w := NewWriter()
			if err := WriteValue(w, tc.value, f64); err != nil {
				t.Fatal(err)
			}
			got, err := ReadValue(NewReader(w.Bytes()), f64)
			if err != nil {
				t.Fatal(err)
			}
			if tc.mark {
				m, ok := got.(map[string]any)
				if !ok || len(m) != 1 || m["$num"] == nil {
					t.Fatalf("marker value = %#v", got)
				}
				x, ok := valueFloat(m)
				if !ok || !tc.want(x) {
					t.Fatalf("marker %#v did not decode as expected", m)
				}
				return
			}
			x, ok := got.(float64)
			if !ok || !tc.want(x) {
				t.Fatalf("value = %#v, want %v", got, tc.value)
			}
		})
	}

	// WriteValue accepts the $num markers as input for float schemas.
	w := NewWriter()
	if err := WriteValue(w, map[string]any{"$num": "-0"}, f64); err != nil {
		t.Fatal(err)
	}
	x, err := NewReader(w.Bytes()).F64()
	if err != nil || x != 0 || !math.Signbit(x) {
		t.Fatalf("$num -0 wrote %v, %v (signbit %v)", x, err, math.Signbit(x))
	}

	// JS numbers: integral values below 1e21 become int64/uint64; others stay float64.
	num := SchemaFor(TyNum{})
	for _, tc := range []struct {
		in   float64
		want any
	}{
		{42, int64(42)},
		{-7, int64(-7)},
		{1.5, float64(1.5)},
		// Rust Display prints the shortest digits that round-trip, and js_number parses
		// those digits rather than casting the float: 2^63 reads as ...776000, not ...775808.
		{math.Exp2(63), uint64(9223372036854776000)},
		{math.Copysign(0, -1), map[string]any{"$num": "-0"}},
	} {
		w.Reset()
		if err := WriteValue(w, tc.in, num); err != nil {
			t.Fatal(err)
		}
		got, err := ReadValue(NewReader(w.Bytes()), num)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("Num(%v) = %#v, %v; want %#v", tc.in, got, err, tc.want)
		}
	}
}

func TestSchemaStr16Markers(t *testing.T) {
	schema := SchemaFor(TyStr16{})
	value := map[string]any{"$utf16": []any{float64(0xd800), float64('A')}}
	w := NewWriter()
	if err := WriteValue(w, value, schema); err != nil {
		t.Fatal(err)
	}
	want := []byte{4, 2, 0, 0, 0, 0x00, 0xd8, 'A', 0x00}
	if got := w.Bytes(); !bytes.Equal(got, want) {
		t.Fatalf("bytes = % x\nwant    % x", got, want)
	}
	got, err := ReadValue(NewReader(w.Bytes()), schema)
	if err != nil || !reflect.DeepEqual(got, value) {
		t.Fatalf("ReadValue = %#v, %v; want %#v", got, err, value)
	}

	// A well-formed pair written through a marker becomes an ordinary string on read.
	w.Reset()
	pair := []uint16{0xd83d, 0xde00}
	if err := WriteValue(w, map[string]any{"$utf16": []any{float64(pair[0]), float64(pair[1])}}, schema); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadValue(NewReader(w.Bytes()), schema); err != nil || got != "😀" {
		t.Fatalf("pair = %#v, %v", got, err)
	}

	// A Go string is written as tag 1 with UTF-16 encoding, not as raw code units.
	w.Reset()
	if err := WriteValue(w, "😀", schema); err != nil {
		t.Fatal(err)
	}
	want = []byte{1, 2, 0, 0, 0, 0x3d, 0xd8, 0x00, 0xde}
	if got := w.Bytes(); !bytes.Equal(got, want) {
		t.Fatalf("string bytes = % x\nwant           % x", got, want)
	}
	for _, bad := range []any{
		map[string]any{"$utf16": []any{float64(65536)}},
		map[string]any{"$utf16": []any{"x"}},
		map[string]any{"$utf16": "no"},
		12,
	} {
		w.Reset()
		if err := WriteValue(w, bad, schema); err == nil || !strings.HasPrefix(err.Error(), mismatchPrefix) || !strings.Contains(err.Error(), "a string") {
			t.Fatalf("WriteValue(%#v) = %v, want string mismatch", bad, err)
		}
	}
}

func TestSchemaTupleAndErrors(t *testing.T) {
	w := NewWriter()
	schema := SchemaFor(TyTuple{Items: []Ty{TyStr{}, TyI64{}}})
	if err := WriteValue(w, []any{"x", int64(2)}, schema); err != nil {
		t.Fatal(err)
	}
	got, err := ReadValue(NewReader(w.Bytes()), schema)
	if err != nil || !reflect.DeepEqual(got, []any{"x", int64(2)}) {
		t.Fatalf("tuple = %#v, %v", got, err)
	}

	tests := []struct {
		name string
		val  any
		ty   Ty
		want string
	}{
		{"i64", "x", TyI64{}, "an integer"},
		{"i64 fractional", 1.5, TyI64{}, "an integer"},
		{"f64", "x", TyF64{}, "a float"},
		{"bool", 1, TyBool{}, "a bool"},
		{"str", 1, TyStr{}, "a string"},
		{"list", map[string]any{}, TyList{Item: TyI64{}}, "a list"},
		{"map", []any{}, TyMap{Value: TyI64{}}, "a map"},
		{"struct", []any{}, TyStruct{}, "a struct"},
		{"tuple wrong shape", []any{"x"}, TyTuple{Items: []Ty{TyStr{}, TyI64{}}}, "several results"},
		{"num", nil, TyNum{}, "a number"},
		{"map16", []any{}, TyMap16{Value: TyI64{}}, "a record"},
		{"obj", []any{}, TyObj{}, "an object"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := WriteValue(NewWriter(), tc.val, SchemaFor(tc.ty))
			if err == nil {
				t.Fatal("WriteValue succeeded; want mismatch")
			}
			if !strings.HasPrefix(err.Error(), mismatchPrefix) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want prefix %q and %q", err, mismatchPrefix, tc.want)
			}
		})
	}

	big := make(map[string]any, 256)
	for i := 0; i < 256; i++ {
		big[string(rune(i))] = int64(i)
	}
	if err := WriteValue(NewWriter(), big, SchemaFor(TyObj{})); err == nil || !strings.Contains(err.Error(), "at most 255 keys") {
		t.Fatalf("256-key Obj error = %v", err)
	}
}

func TestSchemaObjKnownAndUnknownKeys(t *testing.T) {
	schema := SchemaFor(TyObj{Fields: []TyObjField{
		{Key: "a", Ty: TyI64{}},
		{Key: "b", Ty: TyStr{}},
	}})
	in := map[string]any{
		"a":     int64(1),
		"b":     "x",
		"extra": []any{true, nil},
	}
	w := NewWriter()
	if err := WriteValue(w, in, schema); err != nil {
		t.Fatal(err)
	}
	b := w.Bytes()
	// count, a = tag 0 + i64, b = tag 1 + UTF-8 string, extra = tag 255 + String16 key.
	if b[0] != 3 {
		t.Fatalf("object count = %d", b[0])
	}
	if b[1] != 0 {
		t.Fatalf("field a tag = %d, want 0", b[1])
	}
	if b[10] != 1 {
		t.Fatalf("field b tag = %d, want 1", b[10])
	}
	if b[17] != 255 {
		t.Fatalf("unknown field tag = %d, want 255", b[17])
	}
	if b[18] != 1 || binary.LittleEndian.Uint32(b[19:23]) != 5 {
		t.Fatalf("unknown field key framing = % x", b[18:27])
	}
	got, err := ReadValue(NewReader(b), schema)
	if err != nil || !reflect.DeepEqual(got, in) {
		t.Fatalf("ReadValue = %#v, %v; want %#v", got, err, in)
	}
}

func TestSchemaOptJsUndefinedNullAndValue(t *testing.T) {
	schema := SchemaFor(TyOptJs{Inner: TyI64{}, Nullable: true, Undefinable: true})
	for _, tc := range []struct {
		name string
		in   any
		tag  byte
		want any
	}{
		{"undefined", map[string]any{"$undefined": true}, 0, map[string]any{"$undefined": true}},
		{"null", nil, 2, nil},
		{"value", int64(5), 1, int64(5)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := NewWriter()
			if err := WriteValue(w, tc.in, schema); err != nil {
				t.Fatal(err)
			}
			if w.Bytes()[0] != tc.tag {
				t.Fatalf("tag = %d, want %d", w.Bytes()[0], tc.tag)
			}
			got, err := ReadValue(NewReader(w.Bytes()), schema)
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ReadValue = %#v, %v; want %#v", got, err, tc.want)
			}
		})
	}
}
