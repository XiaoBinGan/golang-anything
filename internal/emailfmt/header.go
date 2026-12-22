package emailfmt

import (
	"strings"
	"unicode/utf8"
)

// wordDelims holds next-occurrence tables for the bytes that shape an RFC
// 2047 encoded-word. Caching them keeps a header full of unclosed "=?" starts
// linear instead of rescanning the rest of the value for every candidate.
type wordDelims struct {
	n     int
	q     []int // next '?'
	close []int // next "?="
	space []int // next ASCII whitespace byte
}

func newWordDelims(s string) *wordDelims {
	n := len(s)
	d := &wordDelims{
		n:     n,
		q:     make([]int, n+1),
		close: make([]int, n+1),
		space: make([]int, n+1),
	}
	d.q[n], d.close[n], d.space[n] = n, n, n
	for i := n - 1; i >= 0; i-- {
		b := s[i]
		if b == '?' {
			d.q[i] = i
		} else {
			d.q[i] = d.q[i+1]
		}
		if b == '?' && i+1 < n && s[i+1] == '=' {
			d.close[i] = i
		} else {
			d.close[i] = d.close[i+1]
		}
		if asciiSpace(b) {
			d.space[i] = i
		} else {
			d.space[i] = d.space[i+1]
		}
	}
	return d
}

func asciiSpace(b byte) bool {
	switch b {
	case ' ', '\t', '\n', '\v', '\f', '\r':
		return true
	}
	return false
}

// word parses the encoded-word at value[start:], returning its charset, the
// decoded payload bytes and the offset just past the closing "?=".
func (d *wordDelims) word(value string, start int) (string, []byte, int, bool) {
	if start < 0 || start+2 > len(value) || value[start:start+2] != "=?" {
		return "", nil, 0, false
	}
	cs := start + 2
	q1 := d.q[cs]
	if q1 >= d.n {
		return "", nil, 0, false
	}
	charset := value[cs:q1]
	if charset == "" || d.space[cs] < q1 {
		return "", nil, 0, false
	}
	q2 := d.q[q1+1]
	if q2 >= d.n {
		return "", nil, 0, false
	}
	end := d.close[q2+1]
	if end >= d.n {
		return "", nil, 0, false
	}
	if d.space[q2+1] < end {
		return "", nil, 0, false
	}
	encoding := value[q1+1 : q2]
	payload := value[q2+1 : end]
	var decoded []byte
	switch {
	case strings.EqualFold(encoding, "B"):
		decoded = decodeBase64(payload)
	case strings.EqualFold(encoding, "Q"):
		decoded = decodeQWord([]byte(payload))
	default:
		return "", nil, 0, false
	}
	return charset, decoded, end + 2, true
}

func isISO2022JP(charset string) bool {
	cs := strings.ToLower(strings.TrimSpace(charset))
	return cs == "iso-2022-jp" || cs == "csiso2022jp"
}

// decodeHeaderValue decodes RFC 2047 encoded-words inside a header value.
// Malformed words are left literal. Linear whitespace between two adjacent
// valid encoded-words is ignored, while whitespace between a word and plain
// text is preserved.
func decodeHeaderValue(input string) string {
	trimmed := strings.TrimSpace(input)
	if !strings.Contains(trimmed, "=?") {
		return trimmed
	}
	d := newWordDelims(trimmed)
	var out strings.Builder
	rest := trimmed

	var pending []byte
	pendingCharset := ""
	havePending := false

	flush := func() {
		if len(pending) > 0 {
			cs := pendingCharset
			if !havePending {
				cs = "utf-8"
			}
			out.WriteString(decodeCharset(pending, cs))
			pending = pending[:0]
		}
		pendingCharset, havePending = "", false
	}

	for len(rest) > 0 {
		at := len(trimmed) - len(rest)
		if charset, decoded, after, ok := d.word(trimmed, at); ok {
			// RFC 2047 encoded-words are independent. ISO-2022-JP is stateful,
			// so decode each word separately; UTF-8 stays joined so a
			// character split across two words still decodes.
			if isISO2022JP(charset) {
				flush()
				out.WriteString(decodeCharset(decoded, charset))
			} else {
				if !havePending || !strings.EqualFold(pendingCharset, charset) {
					flush()
					pendingCharset, havePending = charset, true
				}
				pending = append(pending, decoded...)
			}
			rest = trimmed[after:]
			// RFC 2047 §6.2: linear whitespace between two adjacent
			// encoded-words is ignored.
			ws := 0
			for ws < len(rest) && (rest[ws] == ' ' || rest[ws] == '\t') {
				ws++
			}
			if ws > 0 {
				next := len(trimmed) - len(rest) + ws
				if next <= len(trimmed) {
					if _, _, _, ok := d.word(trimmed, next); ok {
						rest = rest[ws:]
					}
				}
			}
			continue
		}

		flush()
		// Advance past a whole rune: slicing a multibyte character at byte 1
		// would split it.
		_, size := utf8.DecodeRuneInString(rest)
		if size == 0 {
			break
		}
		if pos := strings.Index(rest[size:], "=?"); pos >= 0 {
			out.WriteString(rest[:pos+size])
			rest = rest[pos+size:]
		} else {
			out.WriteString(rest)
			break
		}
	}
	flush()
	return out.String()
}
