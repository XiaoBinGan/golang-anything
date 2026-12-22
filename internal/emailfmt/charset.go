package emailfmt

import (
	"encoding/hex"
	"fmt"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/htmlindex"
)

// windows1252High is what windows-1252 maps 0x80..=0x9F to, where Latin-1
// keeps C1 controls. The five undefined bytes (0x81, 0x8D, 0x8F, 0x90, 0x9D)
// stay unchanged, matching the upstream decoder.
var windows1252High = [32]rune{
	'€', '\u0081', '‚', 'ƒ', '„', '…', '†', '‡', 'ˆ', '‰', 'Š', '‹', 'Œ', '\u008d', 'Ž', '\u008f',
	'\u0090', '‘', '’', '“', '”', '•', '–', '—', '˜', '™', 'š', '›', 'œ', '\u009d', 'ž', 'Ÿ',
}

// undecoded renders bytes that could not be decoded as hex under the charset
// label that was declared, so different inputs never normalize to the same
// replacement-character text.
func undecoded(bytes []byte, charset string) string {
	return "[" + charset + " bytes: " + hex.EncodeToString(bytes) + "]"
}

// CharsetError reports a charset label that is unknown or bytes that are
// malformed under a known label. FormatEmail is lenient and renders these back
// as "[charset bytes: hex]"; DecodeCharset returns the error instead.
type CharsetError struct {
	Charset   string
	Malformed bool
}

func (e *CharsetError) Error() string {
	if e.Malformed {
		return fmt.Sprintf("emailfmt: malformed input for charset %q", e.Charset)
	}
	return fmt.Sprintf("emailfmt: unsupported charset %q", e.Charset)
}

func normalizeCharset(charset string) string {
	return strings.ToLower(strings.TrimSpace(charset))
}

// DecodeCharset decodes data under a MIME charset label. It returns a
// *CharsetError for unknown labels, the WHATWG replacement encoding, and
// malformed byte sequences.
func DecodeCharset(data []byte, charset string) (string, error) {
	return decodeCharsetStrict(data, normalizeCharset(charset))
}

// decodeCharset is the infallible form used by FormatEmail: failures keep the
// original bytes as hex so different texts never normalize to the same output.
func decodeCharset(bytes []byte, charset string) string {
	cs := normalizeCharset(charset)
	text, err := decodeCharsetStrict(bytes, cs)
	if err == nil {
		return text
	}
	label := cs
	switch cs {
	case "utf-8", "utf8", "us-ascii", "ascii":
		label = "utf-8"
	}
	return undecoded(bytes, label)
}

func decodeCharsetStrict(bytes []byte, cs string) (string, error) {
	switch cs {
	case "windows-1252", "cp1252":
		var out strings.Builder
		out.Grow(len(bytes))
		for _, b := range bytes {
			if b >= 0x80 && b <= 0x9f {
				out.WriteRune(windows1252High[b-0x80])
			} else {
				out.WriteRune(rune(b))
			}
		}
		return out.String(), nil
	case "iso-8859-1", "iso8859-1", "latin1", "latin-1":
		var out strings.Builder
		out.Grow(len(bytes))
		for _, b := range bytes {
			out.WriteRune(rune(b))
		}
		return out.String(), nil
	case "utf-8", "utf8", "us-ascii", "ascii":
		if utf8.Valid(bytes) {
			return string(bytes), nil
		}
		return "", &CharsetError{Charset: "utf-8", Malformed: true}
	}

	enc, err := htmlindex.Get(cs)
	if err != nil || enc == encoding.Replacement {
		return "", &CharsetError{Charset: cs}
	}
	if name, err := htmlindex.Name(enc); err == nil {
		switch name {
		case "utf-16le":
			if s, ok := decodeUTF16(bytes, false); ok {
				return s, nil
			}
			return "", &CharsetError{Charset: cs, Malformed: true}
		case "utf-16be":
			if s, ok := decodeUTF16(bytes, true); ok {
				return s, nil
			}
			return "", &CharsetError{Charset: cs, Malformed: true}
		}
	}
	decoded, err := enc.NewDecoder().Bytes(bytes)
	if err != nil {
		return "", &CharsetError{Charset: cs, Malformed: true}
	}
	text := string(decoded)
	// x/text decoders substitute U+FFFD for malformed input instead of
	// reporting an error; the upstream formatter keeps the original bytes in
	// that case.
	if strings.ContainsRune(text, utf8.RuneError) {
		return "", &CharsetError{Charset: cs, Malformed: true}
	}
	return text, nil
}

// decodeUTF16 implements RFC 2781 BOM handling for UTF-16 labels: either BOM
// overrides the label's default byte order, and malformed or odd-length input
// is reported as not decoded.
func decodeUTF16(bytes []byte, bigEndian bool) (string, bool) {
	rest := bytes
	if len(rest) >= 2 {
		switch {
		case rest[0] == 0xff && rest[1] == 0xfe:
			bigEndian = false
			rest = rest[2:]
		case rest[0] == 0xfe && rest[1] == 0xff:
			bigEndian = true
			rest = rest[2:]
		}
	}
	if len(rest)%2 != 0 {
		return "", false
	}
	units := make([]uint16, len(rest)/2)
	for i := range units {
		if bigEndian {
			units[i] = uint16(rest[2*i])<<8 | uint16(rest[2*i+1])
		} else {
			units[i] = uint16(rest[2*i]) | uint16(rest[2*i+1])<<8
		}
	}
	for i := 0; i < len(units); i++ {
		u := units[i]
		switch {
		case u >= 0xd800 && u <= 0xdbff:
			if i+1 >= len(units) || units[i+1] < 0xdc00 || units[i+1] > 0xdfff {
				return "", false
			}
			i++
		case u >= 0xdc00 && u <= 0xdfff:
			return "", false
		}
	}
	return string(utf16.Decode(units)), true
}
