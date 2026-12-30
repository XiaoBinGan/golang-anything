package wire

import (
	"encoding/binary"
	"math"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Errors with the same text as the generated Rust wire runtime. Errors.Is works on the fixed ones.
var (
	ErrShort          error = wireError("TypeError: wire data ended early")
	ErrNullString     error = wireError("NullPointerException: null string")
	ErrNullValue      error = wireError("NullPointerException: null value")
	ErrExpectedString error = wireError("TypeError: expected a string")
	ErrExpectedValue  error = wireError("TypeError: expected a value, got undefined or null")
)

// wireError is a static error value, so the wire package needs no init task.
type wireError string

func (e wireError) Error() string { return string(e) }

const maxPrealloc = 1 << 16

// Reader reads the little-endian binary wire. Strings, lists, maps and structs begin with a
// presence byte (0 for null/nil). Lists, maps and JS strings carry a u32 count of items or UTF-16
// code units. JSONText selects the JS side of the wire: tags 8 (JSON text) and 9 (a Date's time
// value) are then accepted in ReadDyn; without it they fail as unknown tags, as they do for Go
// and Java crates upstream.
type Reader struct {
	bytes    []byte
	at       int
	JSONText bool
}

// NewReader returns a Reader over b.
func NewReader(b []byte) *Reader { return &Reader{bytes: b} }

// Position is the number of bytes consumed.
func (r *Reader) Position() int { return r.at }

// Remaining is the number of bytes left.
func (r *Reader) Remaining() int { return len(r.bytes) - r.at }

func (r *Reader) take(n int) ([]byte, error) {
	if n < 0 || n > len(r.bytes)-r.at {
		return nil, ErrShort
	}
	out := r.bytes[r.at : r.at+n]
	r.at += n
	return out, nil
}

// Tag reads one presence/tag byte.
func (r *Reader) Tag() (byte, error) {
	b, err := r.take(1)
	if err != nil {
		return 0, err
	}
	return b[0], nil
}

// Count reads a little-endian u32 count as an int.
func (r *Reader) Count() (int, error) {
	b, err := r.take(4)
	if err != nil {
		return 0, err
	}
	n := uint64(binary.LittleEndian.Uint32(b))
	if n > uint64(maxInt) {
		return 0, ErrShort
	}
	return int(n), nil
}

const maxInt = int(^uint(0) >> 1)

// I64 reads a little-endian signed 64-bit integer.
func (r *Reader) I64() (int64, error) {
	b, err := r.take(8)
	if err != nil {
		return 0, err
	}
	return int64(binary.LittleEndian.Uint64(b)), nil
}

// F64 reads a little-endian IEEE-754 float64.
func (r *Reader) F64() (float64, error) {
	b, err := r.take(8)
	if err != nil {
		return 0, err
	}
	return math.Float64frombits(binary.LittleEndian.Uint64(b)), nil
}

// Bool reads a byte as false for 0 and true for any other value.
func (r *Reader) Bool() (bool, error) {
	b, err := r.Tag()
	if err != nil {
		return false, err
	}
	return b != 0, nil
}

// OptString reads a nullable UTF-8 string: present is false for tag 0. Invalid UTF-8 is replaced
// with U+FFFD, as Rust's String::from_utf8_lossy does.
func (r *Reader) OptString() (s string, present bool, err error) {
	tag, err := r.Tag()
	if err != nil {
		return "", false, err
	}
	if tag == 0 {
		return "", false, nil
	}
	n, err := r.Count()
	if err != nil {
		return "", false, err
	}
	b, err := r.take(n)
	if err != nil {
		return "", false, err
	}
	return lossyUTF8(b), true, nil
}

// String reads a non-null UTF-8 string; a null string is ErrNullString.
func (r *Reader) String() (string, error) {
	s, present, err := r.OptString()
	if err != nil {
		return "", err
	}
	if !present {
		return "", ErrNullString
	}
	return s, nil
}

func (r *Reader) rawUnits() ([]uint16, error) {
	n, err := r.Count()
	if err != nil {
		return nil, err
	}
	if n > r.Remaining()/2 {
		return nil, ErrShort
	}
	b, err := r.take(n * 2)
	if err != nil {
		return nil, err
	}
	out := make([]uint16, n)
	for i := range out {
		out[i] = binary.LittleEndian.Uint16(b[i*2:])
	}
	return out, nil
}

// Units reads a JS string as raw UTF-16 code units. Tag 0 is ErrExpectedString; lone surrogates
// survive. Tags other than 0 are accepted for the value, as in the Rust reader.
func (r *Reader) Units() ([]uint16, error) {
	tag, err := r.Tag()
	if err != nil {
		return nil, err
	}
	if tag == 0 {
		return nil, ErrExpectedString
	}
	return r.rawUnits()
}

// String16 reads a JS string and returns it as UTF-8 with lone surrogates replaced by U+FFFD,
// matching napi's own conversion.
func (r *Reader) String16() (string, error) {
	units, err := r.Units()
	if err != nil {
		return "", err
	}
	return string(utf16.Decode(units)), nil
}

// ReadOpt reads a nullable value: tag 0 is absent and any other tag is followed by the value.
func ReadOpt[T any](r *Reader, item func(*Reader) (T, error)) (value T, present bool, err error) {
	tag, err := r.Tag()
	if err != nil {
		return value, false, err
	}
	if tag == 0 {
		return value, false, nil
	}
	value, err = item(r)
	return value, err == nil, err
}

// ReadRequired reads a nullable value and rejects its null form with ErrNullValue.
func ReadRequired[T any](r *Reader, item func(*Reader) (T, error)) (T, error) {
	value, present, err := ReadOpt(r, item)
	if err != nil {
		return value, err
	}
	if !present {
		return value, ErrNullValue
	}
	return value, nil
}

// ReadList reads a nullable list. Tag 0 reads as an empty, non-nil slice; any other tag is
// followed by a u32 count and that many items.
func ReadList[T any](r *Reader, item func(*Reader) (T, error)) ([]T, error) {
	tag, err := r.Tag()
	if err != nil {
		return nil, err
	}
	if tag == 0 {
		return make([]T, 0), nil
	}
	n, err := r.Count()
	if err != nil {
		return nil, err
	}
	out := make([]T, 0, min(n, maxPrealloc))
	for i := 0; i < n; i++ {
		value, err := item(r)
		if err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	return out, nil
}

// ReadMap reads a nullable string-keyed map. Tag 0 reads as an empty, non-nil map; any other tag
// has a u32 count of (non-null string key, value) pairs.
func ReadMap[T any](r *Reader, item func(*Reader) (T, error)) (map[string]T, error) {
	tag, err := r.Tag()
	if err != nil {
		return nil, err
	}
	if tag == 0 {
		return make(map[string]T), nil
	}
	n, err := r.Count()
	if err != nil {
		return nil, err
	}
	out := make(map[string]T, min(n, maxPrealloc))
	for i := 0; i < n; i++ {
		key, err := r.String()
		if err != nil {
			return nil, err
		}
		value, err := item(r)
		if err != nil {
			return nil, err
		}
		out[key] = value
	}
	return out, nil
}

// ReadOptJS reads a JS optional value: tag 0 is undefined, 2 is null, and 1 carries a value.
// Every other tag is also read as absent, matching Reader::opt_js upstream.
func ReadOptJS[T any](r *Reader, item func(*Reader) (T, error)) (value T, present bool, err error) {
	tag, err := r.Tag()
	if err != nil {
		return value, false, err
	}
	if tag != 1 {
		return value, false, nil
	}
	value, err = item(r)
	return value, err == nil, err
}

// ReadRequiredJS is ReadOptJS that rejects undefined and null with ErrExpectedValue.
func ReadRequiredJS[T any](r *Reader, item func(*Reader) (T, error)) (T, error) {
	value, present, err := ReadOptJS(r, item)
	if err != nil {
		return value, err
	}
	if !present {
		return value, ErrExpectedValue
	}
	return value, nil
}

// ReadMap16 reads a nullable string-keyed record whose keys use the JS wire's UTF-16 framing.
// Tag 0 reads as an empty, non-nil map and any other tag as a count, a String16 key, and a value.
func ReadMap16[T any](r *Reader, item func(*Reader) (T, error)) (map[string]T, error) {
	tag, err := r.Tag()
	if err != nil {
		return nil, err
	}
	if tag == 0 {
		return make(map[string]T), nil
	}
	n, err := r.Count()
	if err != nil {
		return nil, err
	}
	out := make(map[string]T, min(n, maxPrealloc))
	for i := 0; i < n; i++ {
		key, err := r.String16()
		if err != nil {
			return nil, err
		}
		value, err := item(r)
		if err != nil {
			return nil, err
		}
		out[key] = value
	}
	return out, nil
}

// lossyUTF8 converts invalid UTF-8 bytes to U+FFFD one invalid sequence at a time, following Rust's
// String::from_utf8_lossy rather than Go's strings.ToValidUTF8 (which coalesces a run of invalid
// bytes into one replacement).
func lossyUTF8(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var out strings.Builder
	out.Grow(len(b) + 4)
	for i := 0; i < len(b); {
		c := b[i]
		if c < utf8.RuneSelf {
			out.WriteByte(c)
			i++
			continue
		}
		width, lo, hi := utf8Width(c)
		if width == 0 {
			out.WriteRune(utf8.RuneError)
			i++
			continue
		}
		if i+1 >= len(b) {
			// An incomplete sequence at the end is one error, not one per byte.
			out.WriteRune(utf8.RuneError)
			break
		}
		if b[i+1] < lo || b[i+1] > hi {
			// The lead byte is the maximal invalid subpart; the next byte starts afresh.
			out.WriteRune(utf8.RuneError)
			i++
			continue
		}
		if width == 2 {
			out.Write(b[i : i+2])
			i += 2
			continue
		}
		// For 3- and 4-byte sequences, continuation bytes already seen belong to one maximal
		// invalid subpart if a later byte is not a continuation, or the end is reached early.
		j := i + 2
		for j < i+width && j < len(b) && b[j] >= 0x80 && b[j] <= 0xBF {
			j++
		}
		if j-i == width {
			out.Write(b[i : i+width])
			i += width
			continue
		}
		out.WriteRune(utf8.RuneError)
		if j >= len(b) {
			break
		}
		i = j
	}
	return out.String()
}

func utf8Width(c byte) (width int, secondLo, secondHi byte) {
	switch {
	case c >= 0xC2 && c <= 0xDF:
		return 2, 0x80, 0xBF
	case c == 0xE0:
		return 3, 0xA0, 0xBF
	case c >= 0xE1 && c <= 0xEC:
		return 3, 0x80, 0xBF
	case c == 0xED:
		return 3, 0x80, 0x9F
	case c >= 0xEE && c <= 0xEF:
		return 3, 0x80, 0xBF
	case c == 0xF0:
		return 4, 0x90, 0xBF
	case c >= 0xF1 && c <= 0xF3:
		return 4, 0x80, 0xBF
	case c == 0xF4:
		return 4, 0x80, 0x8F
	default:
		return 0, 0, 0
	}
}
