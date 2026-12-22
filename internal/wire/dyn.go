package wire

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// revivedMarkers are the one-key objects that go as JSON text (tag 8) when the writer speaks the
// JS side of the wire. They are the markers the JS JSON path revives.
var revivedMarkers = map[string]bool{
	"$bigint": true,
	"$date":   true,
	"$regexp": true,
	"$bytes":  true,
	"$buffer": true,
	"$map":    true,
	"$set":    true,
	"$object": true,
}

// ReadDyn reads one tagged JS value: 0 undefined, 1 null, 2 false, 3 true, 4 number, 5 string,
// 6 array, 7 object. With Reader.JSONText, 8 is JSON text sent by JS and 9 is a Date's time value.
// Numbers become int64/uint64 where their shortest decimal form is integral, markers for
// NaN/infinities/-0, and UTF-16 strings with lone surrogates become {"$utf16": [...]}.
func ReadDyn(r *Reader) (any, error) { return readDyn(r) }

func readDyn(r *Reader) (any, error) {
	tag, err := r.Tag()
	if err != nil {
		return nil, err
	}
	switch tag {
	case 0:
		return map[string]any{"$undefined": true}, nil
	case 1:
		return nil, nil
	case 2:
		return false, nil
	case 3:
		return true, nil
	case 4:
		x, err := r.F64()
		if err != nil {
			return nil, err
		}
		return jsNumber(x), nil
	case 5:
		units, err := r.rawUnits()
		if err != nil {
			return nil, err
		}
		return jsString(units), nil
	case 6:
		n, err := r.Count()
		if err != nil {
			return nil, err
		}
		out := make([]any, 0, min(n, maxPrealloc))
		for i := 0; i < n; i++ {
			value, err := readDyn(r)
			if err != nil {
				return nil, err
			}
			out = append(out, value)
		}
		return out, nil
	case 7:
		n, err := r.Count()
		if err != nil {
			return nil, err
		}
		out := make(map[string]any, min(n, maxPrealloc))
		for i := 0; i < n; i++ {
			units, err := r.rawUnits()
			if err != nil {
				return nil, err
			}
			key := string(utf16.Decode(units))
			value, err := readDyn(r)
			if err != nil {
				return nil, err
			}
			out[key] = value
		}
		return out, nil
	case 8:
		units, err := r.rawUnits()
		if err != nil {
			return nil, err
		}
		if !r.JSONText {
			return nil, fmt.Errorf("TypeError: unknown value tag %d", tag)
		}
		return parseJSONText(units)
	case 9:
		if !r.JSONText {
			return nil, fmt.Errorf("TypeError: unknown value tag %d", tag)
		}
		t, err := r.F64()
		if err != nil {
			return nil, err
		}
		text := "Invalid"
		if iso, ok := isoDate(t); ok {
			text = iso
		}
		return map[string]any{"$date": text}, nil
	default:
		return nil, fmt.Errorf("TypeError: unknown value tag %d", tag)
	}
}

func parseJSONText(units []uint16) (any, error) {
	if !validUTF16(units) {
		return nil, fmt.Errorf("TypeError: a value sent as JSON is not well-formed")
	}
	text := string(utf16.Decode(units))
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var raw any
	if err := dec.Decode(&raw); err != nil {
		if err == io.EOF {
			return nil, ErrShort
		}
		return nil, fmt.Errorf("TypeError: %v", err)
	}
	return normalizeJSON(raw)
}

func normalizeJSON(v any) (any, error) {
	switch x := v.(type) {
	case json.Number:
		s := x.String()
		if strings.ContainsAny(s, ".eE") {
			f, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return nil, fmt.Errorf("TypeError: %v", err)
			}
			return f, nil
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n, nil
		}
		if n, err := strconv.ParseUint(s, 10, 64); err == nil {
			return n, nil
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, fmt.Errorf("TypeError: %v", err)
		}
		return f, nil
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			value, err := normalizeJSON(item)
			if err != nil {
				return nil, err
			}
			out[i] = value
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(x))
		for key, item := range x {
			value, err := normalizeJSON(item)
			if err != nil {
				return nil, err
			}
			out[key] = value
		}
		return out, nil
	default:
		return v, nil
	}
}

func jsonText(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		// The generated Rust writer uses serde_json::to_string(v).unwrap_or_default().
		return ""
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// WriteDyn writes any JSON-shaped Go value as a tagged JS value. When w.JSONText is set, objects
// shaped like a revived marker go as JSON text and a canonical $date marker goes as tag 9.
// The tag-8 payload deliberately uses Writer.String16 (which begins with tag 1), matching
// write_dyn in the Rust runtime, which is the direction that sends values to JS.
func WriteDyn(w *Writer, v any) error { return writeDyn(w, v) }

func writeDyn(w *Writer, v any) error {
	switch x := v.(type) {
	case nil:
		w.Tag(1)
		return nil
	case bool:
		if x {
			w.Tag(3)
		} else {
			w.Tag(2)
		}
		return nil
	case string:
		w.Tag(5)
		w.appendRawUnits(utf16.Encode([]rune(x)))
		return nil
	case UTF16:
		w.Tag(5)
		w.appendRawUnits([]uint16(x))
		return nil
	case []any:
		w.Tag(6)
		w.Count(len(x))
		for _, item := range x {
			if err := writeDyn(w, item); err != nil {
				return err
			}
		}
		return nil
	case map[string]any:
		if isUndefined(x) {
			w.Tag(0)
			return nil
		}
		if num, ok := marker(x, "$num"); ok {
			if f, ok := valueFloat(map[string]any{"$num": num}); ok {
				w.Tag(4)
				w.F64(f)
				return nil
			}
		}
		if raw, ok := marker(x, "$utf16"); ok {
			if items, ok := raw.([]any); ok {
				units := make([]uint16, len(items))
				for i, item := range items {
					if u, ok := unitNumber(item); ok {
						units[i] = u
					} else {
						units[i] = 0xFFFD
					}
				}
				w.Tag(5)
				w.appendRawUnits(units)
				return nil
			}
		}
		if w.JSONText {
			if t, ok := dateTime(x); ok {
				w.Tag(9)
				w.F64(t)
				return nil
			}
			if len(x) == 1 {
				for key := range x {
					if revivedMarkers[key] {
						w.Tag(8)
						w.String16(jsonText(x))
						return nil
					}
				}
			}
		}
		w.Tag(7)
		w.Count(len(x))
		keys := make([]string, 0, len(x))
		for key := range x {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			w.appendRawUnits(utf16.Encode([]rune(key)))
			if err := writeDyn(w, x[key]); err != nil {
				return err
			}
		}
		return nil
	default:
		if f, ok := numberAsFloat(v); ok {
			w.Tag(4)
			w.F64(f)
			return nil
		}
		return fmt.Errorf("TypeError: write_dyn: unsupported Go type %T", v)
	}
}

// WriteDynPlain writes v as a typed result's JS value: arrays and objects stay plain tagged values
// (tag 6/7) even when an object is shaped like a marker, while scalars go through WriteDyn. It
// matches write_dyn_plain in the Rust runtime.
func WriteDynPlain(w *Writer, v any) error {
	switch x := v.(type) {
	case []any:
		w.Tag(6)
		w.Count(len(x))
		for _, item := range x {
			if err := WriteDynPlain(w, item); err != nil {
				return err
			}
		}
		return nil
	case map[string]any:
		w.Tag(7)
		w.Count(len(x))
		keys := make([]string, 0, len(x))
		for key := range x {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			w.appendRawUnits(utf16.Encode([]rune(key)))
			if err := WriteDynPlain(w, x[key]); err != nil {
				return err
			}
		}
		return nil
	default:
		return writeDyn(w, v)
	}
}

// digitsAt parses n ASCII digits of b starting at start.
func digitsAt(b []byte, start, n int) (int64, bool) {
	if start < 0 || n < 0 || start+n > len(b) {
		return 0, false
	}
	var out int64
	for _, c := range b[start : start+n] {
		if c < '0' || c > '9' {
			return 0, false
		}
		out = out*10 + int64(c-'0')
	}
	return out, true
}

// dateTime returns the time value of a $date marker that goes as tag 9: NaN for "Invalid", or the
// time value whose toISOString is exactly the marker's text.
func dateTime(v any) (float64, bool) {
	raw, ok := marker(v, "$date")
	if !ok {
		return 0, false
	}
	text, ok := raw.(string)
	if !ok {
		return 0, false
	}
	if text == "Invalid" {
		return math.NaN(), true
	}
	b := []byte(text)
	var year int64
	var rest []byte
	switch {
	case len(b) > 0 && b[0] == '+':
		year, ok = digitsAt(b, 1, 6)
		if !ok {
			return 0, false
		}
		rest = b[7:]
	case len(b) > 0 && b[0] == '-':
		year, ok = digitsAt(b, 1, 6)
		if !ok {
			return 0, false
		}
		year = -year
		rest = b[7:]
	default:
		year, ok = digitsAt(b, 0, 4)
		if !ok {
			return 0, false
		}
		rest = b[4:]
	}
	month, ok1 := digitsAt(rest, 1, 2)
	day, ok2 := digitsAt(rest, 4, 2)
	hour, ok3 := digitsAt(rest, 7, 2)
	minute, ok4 := digitsAt(rest, 10, 2)
	second, ok5 := digitsAt(rest, 13, 2)
	millis, ok6 := digitsAt(rest, 16, 3)
	if !(ok1 && ok2 && ok3 && ok4 && ok5 && ok6) {
		return 0, false
	}
	days := daysFromCivil(year, month, day)
	ms := days*86_400_000 + hour*3_600_000 + minute*60_000 + second*1000 + millis
	t := float64(ms)
	iso, ok := isoDate(t)
	return t, ok && iso == text
}

func euclid(a, b int64) (int64, int64) {
	q := a / b
	r := a % b
	if r < 0 {
		r += b
		q--
	}
	return q, r
}

// daysFromCivil is the number of days since 1970-01-01 of a proleptic Gregorian date.
func daysFromCivil(year, month, day int64) int64 {
	if month <= 2 {
		year--
	}
	era := year / 400
	if year < 0 && year%400 != 0 {
		era--
	}
	yoe := year - era*400
	adjusted := month + 9
	if month > 2 {
		adjusted = month - 3
	}
	doy := (153*adjusted+2)/5 + day - 1
	doe := yoe*365 + yoe/4 - yoe/100 + doy
	return era*146_097 + doe - 719_468
}

// civilFromDays is the proleptic Gregorian date of a day since 1970-01-01.
func civilFromDays(days int64) (int64, int64, int64) {
	z := days + 719_468
	era, doe := euclid(z, 146_097)
	yoe := (doe - doe/1460 + doe/36_524 - doe/146_096) / 365
	doy := doe - (365*yoe + yoe/4 - yoe/100)
	mp := (5*doy + 2) / 153
	day := doy - (153*mp+2)/5 + 1
	month := mp + 3
	if mp >= 10 {
		month = mp - 9
	}
	year := yoe + era*400
	if month <= 2 {
		year++
	}
	return year, month, day
}

// isoDate formats a time value like Date.prototype.toISOString; ok is false where JS throws for an
// invalid date. The time value is clipped as new Date(t) clips it.
func isoDate(t float64) (string, bool) {
	if math.IsNaN(t) || math.Abs(t) > 8.64e15 {
		return "", false
	}
	ms := int64(math.Trunc(t))
	days, inDay := euclid(ms, 86_400_000)
	year, month, day := civilFromDays(days)
	var yearText string
	switch {
	case year >= 0 && year <= 9999:
		yearText = fmt.Sprintf("%04d", year)
	case year < 0:
		yearText = fmt.Sprintf("-%06d", -year)
	default:
		yearText = fmt.Sprintf("+%06d", year)
	}
	return fmt.Sprintf("%s-%02d-%02dT%02d:%02d:%02d.%03dZ",
		yearText, month, day,
		inDay/3_600_000, inDay/60_000%60, inDay/1000%60, inDay%1000), true
}
