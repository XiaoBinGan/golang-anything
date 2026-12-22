package wire

import (
	"encoding/binary"
	"math"
	"unicode/utf16"
)

// Writer builds the little-endian binary wire. Its zero value is ready to use. JSONText selects
// the JS side of the wire for WriteDyn: tag 8 carries JSON text and a Date marker may go as tag
// 9. Without it, Go and Java write neither tag.
type Writer struct {
	buf      []byte
	JSONText bool
}

// NewWriter returns an empty Writer.
func NewWriter() *Writer { return &Writer{buf: make([]byte, 0, 64)} }

// Bytes returns a copy of the bytes written so far.
func (w *Writer) Bytes() []byte { return append([]byte(nil), w.buf...) }

// Len is the number of bytes written.
func (w *Writer) Len() int { return len(w.buf) }

// Reset empties the writer for reuse.
func (w *Writer) Reset() { w.buf = w.buf[:0] }

// Tag appends one tag or presence byte.
func (w *Writer) Tag(t byte) { w.buf = append(w.buf, t) }

// Count appends a u32 count. Values outside the u32 range saturate, as the Rust writer does.
func (w *Writer) Count(n int) {
	v := uint64(0)
	if n > 0 {
		v = uint64(n)
	}
	if v > math.MaxUint32 {
		v = math.MaxUint32
	}
	w.buf = binary.LittleEndian.AppendUint32(w.buf, uint32(v))
}

// I64 appends a little-endian int64.
func (w *Writer) I64(v int64) {
	w.buf = binary.LittleEndian.AppendUint64(w.buf, uint64(v))
}

// F64 appends a little-endian float64's raw bits.
func (w *Writer) F64(v float64) {
	w.buf = binary.LittleEndian.AppendUint64(w.buf, math.Float64bits(v))
}

// Bool appends 1 for true and 0 for false.
func (w *Writer) Bool(v bool) {
	if v {
		w.Tag(1)
	} else {
		w.Tag(0)
	}
}

// String appends a present UTF-8 string: tag 1, u32 byte length, bytes. For a nullable schema
// string, WriteValue writes tag 0 for nil. This method always writes a present string.
func (w *Writer) String(s string) {
	w.Tag(1)
	w.Count(len(s))
	w.buf = append(w.buf, s...)
}

// String16 appends a well-formed Rust string in the JS string framing: tag 1, u32 UTF-16 code
// unit count, little-endian code units.
func (w *Writer) String16(s string) {
	w.Tag(1)
	units := utf16.Encode([]rune(s))
	w.Count(len(units))
	for _, u := range units {
		w.buf = binary.LittleEndian.AppendUint16(w.buf, u)
	}
}

// Units appends raw JS UTF-16 code units, lone surrogates included: tag 4, u32 unit count, units.
func (w *Writer) Units(units []uint16) {
	w.Tag(4)
	w.Count(len(units))
	for _, u := range units {
		w.buf = binary.LittleEndian.AppendUint16(w.buf, u)
	}
}

// appendRawUnits appends only the u32 count and code units, without a tag. The JS dynamic wire
// uses this framing for tag 5 strings, object keys and JSON text sent from JS.
func (w *Writer) appendRawUnits(units []uint16) {
	w.Count(len(units))
	for _, u := range units {
		w.buf = binary.LittleEndian.AppendUint16(w.buf, u)
	}
}
