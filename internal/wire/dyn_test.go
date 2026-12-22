package wire

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestWriteDynBasicLayout(t *testing.T) {
	tests := []struct {
		name string
		in   any
		want []byte
	}{
		{
			"string",
			"😀",
			[]byte{5, 2, 0, 0, 0, 0x3d, 0xd8, 0x00, 0xde},
		},
		{
			"array",
			[]any{true, nil, false},
			[]byte{6, 3, 0, 0, 0, 3, 1, 2},
		},
		{
			"object keys sorted",
			map[string]any{"b": false, "a": true},
			[]byte{
				7, 2, 0, 0, 0,
				1, 0, 0, 0, 'a', 0, 3,
				1, 0, 0, 0, 'b', 0, 2,
			},
		},
		{
			"int",
			int64(2),
			[]byte{4, 0, 0, 0, 0, 0, 0, 0, 0x40},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := NewWriter()
			if err := WriteDyn(w, tc.in); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(w.Bytes(), tc.want) {
				t.Fatalf("bytes = % x\nwant    % x", w.Bytes(), tc.want)
			}
		})
	}
}

func TestDynRoundTrip(t *testing.T) {
	values := []any{
		nil,
		false,
		true,
		int64(42),
		float64(1.5),
		"plain",
		[]any{int64(1), "x", nil, map[string]any{"nested": true}},
		map[string]any{"a": int64(1), "b": []any{false, "x"}},
		map[string]any{"$undefined": true},
		UTF16{'A', 0xd800},
	}
	for _, in := range values {
		w := NewWriter()
		if err := WriteDyn(w, in); err != nil {
			t.Fatalf("WriteDyn(%#v): %v", in, err)
		}
		got, err := ReadDyn(NewReader(w.Bytes()))
		if err != nil {
			t.Fatalf("ReadDyn(%#v): %v", in, err)
		}
		want := in
		if _, ok := in.(UTF16); ok {
			want = map[string]any{"$utf16": []any{float64('A'), float64(0xd800)}}
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("round trip %#v = %#v, want %#v", in, got, want)
		}
	}
}

func TestDynNumbersAndMarkers(t *testing.T) {
	for _, tc := range []struct {
		in   float64
		want any
	}{
		{42, int64(42)},
		// jsNumber parses the shortest decimal digits of the float, so 2^63 becomes the
		// uint64 for 9223372036854776000 rather than a cast of the original bits.
		{math.Exp2(63), uint64(9223372036854776000)},
		{1.5, float64(1.5)},
		{math.NaN(), map[string]any{"$num": "NaN"}},
		{math.Inf(1), map[string]any{"$num": "Infinity"}},
		{math.Inf(-1), map[string]any{"$num": "-Infinity"}},
		{math.Copysign(0, -1), map[string]any{"$num": "-0"}},
	} {
		w := NewWriter()
		if err := WriteDyn(w, tc.in); err != nil {
			t.Fatal(err)
		}
		got, err := ReadDyn(NewReader(w.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		if tc.in != tc.in { // NaN
			m, ok := got.(map[string]any)
			if !ok || m["$num"] != "NaN" {
				t.Fatalf("NaN read as %#v", got)
			}
			continue
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%v read as %#v, want %#v", tc.in, got, tc.want)
		}
	}

	// A $utf16 marker from JS preserves lone surrogates; a bad unit falls back to U+FFFD.
	w := NewWriter()
	if err := WriteDyn(w, map[string]any{"$utf16": []any{"x", float64(0xd800), float64(70000)}}); err != nil {
		t.Fatal(err)
	}
	got, err := ReadDyn(NewReader(w.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"$utf16": []any{float64(0xfffd), float64(0xd800), float64(0xfffd)}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("$utf16 fallback = %#v, want %#v", got, want)
	}

	// $num markers are written as tag 4 bits.
	for _, name := range []string{"NaN", "Infinity", "-Infinity", "-0"} {
		w.Reset()
		if err := WriteDyn(w, map[string]any{"$num": name}); err != nil {
			t.Fatal(err)
		}
		if w.Bytes()[0] != 4 {
			t.Fatalf("%s tag = %d, want 4", name, w.Bytes()[0])
		}
	}
}

func jsJSONTextBytes(text string) []byte {
	w := NewWriter()
	w.Tag(8)
	w.appendRawUnits(utf16.Encode([]rune(text)))
	return w.Bytes()
}

func TestReadDynJSONTextFromJS(t *testing.T) {
	text := `[1,-2,18446744073709551615,1.5,true,null,"x",{"a":2}]`
	r := NewReader(jsJSONTextBytes(text))
	r.JSONText = true
	got, err := ReadDyn(r)
	if err != nil {
		t.Fatal(err)
	}
	want := []any{
		int64(1), int64(-2), ^uint64(0), float64(1.5), true, nil, "x",
		map[string]any{"a": int64(2)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("JSON text = %#v\nwant       %#v", got, want)
	}

	// JSON object markers stay plain objects at this layer; revival belongs to the JSON path.
	r = NewReader(jsJSONTextBytes(`{"$bigint":"7"}`))
	r.JSONText = true
	got, err = ReadDyn(r)
	if err != nil || !reflect.DeepEqual(got, map[string]any{"$bigint": "7"}) {
		t.Fatalf("bigint JSON = %#v, %v", got, err)
	}

	// The read side expects the JS framing: tag 8, then a bare unit count (no string tag).
	r = NewReader(jsJSONTextBytes(`{"a":1}`))
	r.JSONText = true
	if got, err = ReadDyn(r); err != nil || !reflect.DeepEqual(got, map[string]any{"a": int64(1)}) {
		t.Fatalf("object JSON = %#v, %v", got, err)
	}

	// The same bytes without JSONText fail as an unknown tag, after consuming the unit block.
	r = NewReader(jsJSONTextBytes(`null`))
	if _, err := ReadDyn(r); err == nil || !strings.Contains(err.Error(), "unknown value tag 8") {
		t.Fatalf("non-JS tag 8 error = %v", err)
	}

	// Empty, malformed and ill-formed UTF-16 payloads keep their upstream errors.
	r = NewReader([]byte{8, 0, 0, 0, 0})
	r.JSONText = true
	if _, err := ReadDyn(r); !errors.Is(err, ErrShort) {
		t.Fatalf("empty JSON text = %v, want ErrShort", err)
	}
	r = NewReader(jsJSONTextBytes(`{`))
	r.JSONText = true
	if _, err := ReadDyn(r); err == nil || !strings.HasPrefix(err.Error(), "TypeError:") {
		t.Fatalf("bad JSON error = %v", err)
	}
	w := NewWriter()
	w.Tag(8)
	w.Count(1)
	w.buf = binary.LittleEndian.AppendUint16(w.buf, 0xd800)
	r = NewReader(w.Bytes())
	r.JSONText = true
	if _, err := ReadDyn(r); err == nil || !strings.Contains(err.Error(), "not well-formed") {
		t.Fatalf("ill-formed JSON UTF-16 error = %v", err)
	}
}

func TestWriteDynJSONTextToJS(t *testing.T) {
	// The write side matches the Rust runtime: tag 8 is followed by a full String16 (whose own
	// tag is 1). JS's rDyn reads that through rStr. This is directional, like the upstream sides.
	w := NewWriter()
	w.JSONText = true
	if err := WriteDyn(w, map[string]any{"$bigint": "7"}); err != nil {
		t.Fatal(err)
	}
	b := w.Bytes()
	if b[0] != 8 || b[1] != 1 {
		t.Fatalf("tag 8 framing = % x, want 08 01", b[:2])
	}
	r := NewReader(b)
	if tag, _ := r.Tag(); tag != 8 {
		t.Fatalf("tag = %d", tag)
	}
	text, err := r.String16()
	if err != nil || text != `{"$bigint":"7"}` {
		t.Fatalf("String16 payload = %q, %v", text, err)
	}

	// A non-canonical $date cannot use tag 9 and goes as escaped JSON text too.
	w.Reset()
	if err := WriteDyn(w, map[string]any{"$date": "2020-01-01"}); err != nil {
		t.Fatal(err)
	}
	r = NewReader(w.Bytes())
	r.Tag()
	text, err = r.String16()
	if err != nil || text != `{"$date":"2020-01-01"}` {
		t.Fatalf("$date JSON payload = %q, %v", text, err)
	}

	// Without JSONText, revived-marker objects are ordinary tag-7 objects.
	w = NewWriter()
	if err := WriteDyn(w, map[string]any{"$bigint": "7"}); err != nil {
		t.Fatal(err)
	}
	if w.Bytes()[0] != 7 {
		t.Fatalf("non-JS bigint marker tag = %d, want 7", w.Bytes()[0])
	}
	got, err := ReadDyn(NewReader(w.Bytes()))
	if err != nil || !reflect.DeepEqual(got, map[string]any{"$bigint": "7"}) {
		t.Fatalf("non-JS bigint round trip = %#v, %v", got, err)
	}
}

func TestDynDateTag(t *testing.T) {
	for _, marker := range []string{
		"1970-01-01T00:00:00.000Z",
		"1969-12-31T23:59:59.999Z",
		"Invalid",
	} {
		w := NewWriter()
		w.JSONText = true
		if err := WriteDyn(w, map[string]any{"$date": marker}); err != nil {
			t.Fatal(err)
		}
		b := w.Bytes()
		if len(b) != 9 || b[0] != 9 {
			t.Fatalf("$date %q bytes = % x", marker, b)
		}
		r := NewReader(b)
		r.JSONText = true
		got, err := ReadDyn(r)
		if err != nil || !reflect.DeepEqual(got, map[string]any{"$date": marker}) {
			t.Fatalf("$date %q read back as %#v, %v", marker, got, err)
		}
	}

	// Without JSONText, even "Invalid" is a plain object (no tag 9 on the Go/Java wire).
	w := NewWriter()
	if err := WriteDyn(w, map[string]any{"$date": "Invalid"}); err != nil {
		t.Fatal(err)
	}
	if w.Bytes()[0] != 7 {
		t.Fatalf("non-JS $date tag = %d, want 7", w.Bytes()[0])
	}
	r := NewReader([]byte{9})
	if _, err := ReadDyn(r); err == nil || !strings.Contains(err.Error(), "unknown value tag 9") {
		t.Fatalf("non-JS tag 9 error = %v", err)
	}

	for _, tc := range []struct {
		at   float64
		want string
	}{
		{0, "1970-01-01T00:00:00.000Z"},
		{-1, "1969-12-31T23:59:59.999Z"},
		{253_402_300_800_000, "+010000-01-01T00:00:00.000Z"},
		{8_640_000_000_000_000, "+275760-09-13T00:00:00.000Z"},
		{-8_640_000_000_000_000, "-271821-04-20T00:00:00.000Z"},
	} {
		if got, ok := isoDate(tc.at); !ok || got != tc.want {
			t.Fatalf("isoDate(%v) = %q, %v; want %q", tc.at, got, ok, tc.want)
		}
	}
	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), 8.64e15 + 1} {
		if got, ok := isoDate(bad); ok {
			t.Fatalf("isoDate(%v) = %q, want invalid", bad, got)
		}
	}
	// Dates beyond year 9999 use the signed six-digit ISO year; dateTime must accept its own text.
	for _, at := range []float64{253_402_300_800_000, -62_198_841_600_001} {
		iso, ok := isoDate(at)
		if !ok {
			t.Fatalf("isoDate(%v) invalid", at)
		}
		got, ok := dateTime(map[string]any{"$date": iso})
		if !ok || got != at {
			t.Fatalf("dateTime(%q) = %v, %v; want %v", iso, got, ok, at)
		}
	}
	if _, ok := dateTime(map[string]any{"$date": "2020-02-30T00:00:00.000Z"}); ok {
		t.Fatal("dateTime accepted a date that does not exist")
	}
}

func TestWriteDynPlainKeepsMarkerShapedObjects(t *testing.T) {
	v := map[string]any{
		"$undefined": true,
		"nested":     map[string]any{"$num": "NaN"},
	}
	w := NewWriter()
	if err := WriteDynPlain(w, v); err != nil {
		t.Fatal(err)
	}
	if w.Bytes()[0] != 7 {
		t.Fatalf("plain object tag = %d, want 7", w.Bytes()[0])
	}
	got, err := ReadDyn(NewReader(w.Bytes()))
	if err != nil || !reflect.DeepEqual(got, v) {
		t.Fatalf("plain round trip = %#v, %v; want %#v", got, err, v)
	}
}

func TestDynShortReadsAndUnsupportedValues(t *testing.T) {
	for _, data := range [][]byte{
		nil,
		{4, 0, 0, 0, 0},
		{6, 1, 0, 0, 0},
		{5, 0xff, 0xff, 0xff, 0xff},
		{7, 1, 0, 0, 0, 1, 0, 0, 0},
	} {
		if _, err := ReadDyn(NewReader(data)); !errors.Is(err, ErrShort) {
			t.Fatalf("ReadDyn(% x) = %v, want ErrShort", data, err)
		}
	}
	if _, err := ReadDyn(NewReader([]byte{10})); err == nil || !strings.Contains(err.Error(), "unknown value tag 10") {
		t.Fatalf("unknown tag error = %v", err)
	}
	if err := WriteDyn(NewWriter(), struct{}{}); err == nil || !strings.Contains(err.Error(), "unsupported Go type") {
		t.Fatalf("unsupported WriteDyn error = %v", err)
	}
}
