// Package rustutf8 reproduces Rust's lossy UTF-8 conversion where Go's
// strings.ToValidUTF8 groups adjacent invalid bytes differently.
package rustutf8

import (
	"strings"
	"unicode/utf8"
)

// Lossy matches String::from_utf8_lossy: an invalid sequence becomes one
// U+FFFD, including the valid continuation bytes consumed before the byte that
// broke it. An incomplete but otherwise valid sequence at end of input also
// becomes one U+FFFD for all of its remaining bytes.
func Lossy(raw []byte) string {
	if utf8.Valid(raw) {
		return string(raw)
	}
	var out strings.Builder
	out.Grow(len(raw))
	for len(raw) > 0 {
		r, size := utf8.DecodeRune(raw)
		if r == utf8.RuneError && size == 1 {
			out.WriteRune(utf8.RuneError)
			raw = raw[invalidLen(raw):]
			continue
		}
		out.Write(raw[:size])
		raw = raw[size:]
	}
	return out.String()
}

// invalidLen returns how many bytes the first invalid sequence consumes. A
// non-continuation byte that invalidates the sequence is left for the next
// iteration, so it can begin a valid character (for example ASCII after a
// truncated lead sequence).
func invalidLen(raw []byte) int {
	lead := raw[0]
	width := 0
	switch {
	case lead >= 0xC2 && lead <= 0xDF:
		width = 2
	case lead >= 0xE0 && lead <= 0xEF:
		width = 3
	case lead >= 0xF0 && lead <= 0xF4:
		width = 4
	default:
		return 1
	}
	consumed := 1
	for at := 1; at < width; at++ {
		if at >= len(raw) {
			return consumed
		}
		low, high := byte(0x80), byte(0xBF)
		if at == 1 {
			switch lead {
			case 0xE0:
				low = 0xA0 // no overlong three-byte form
			case 0xED:
				high = 0x9F // no UTF-16 surrogate
			case 0xF0:
				low = 0x90 // no overlong four-byte form
			case 0xF4:
				high = 0x8F // nothing above U+10FFFF
			}
		}
		if raw[at] < low || raw[at] > high {
			return consumed
		}
		consumed++
	}
	return consumed
}
