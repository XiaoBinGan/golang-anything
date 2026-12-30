package emailfmt

import (
	"encoding/hex"
	"fmt"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/encoding/unicode"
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

	enc := charsetEncoding(cs)
	if enc == nil || enc == encoding.Replacement {
		return "", &CharsetError{Charset: cs}
	}
	switch enc {
	case unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM):
		if s, ok := decodeUTF16(bytes, false); ok {
			return s, nil
		}
		return "", &CharsetError{Charset: cs, Malformed: true}
	case unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM):
		if s, ok := decodeUTF16(bytes, true); ok {
			return s, nil
		}
		return "", &CharsetError{Charset: cs, Malformed: true}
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

// charsetEncoding is the WHATWG encoding index emailfmt accepts. It replaces
// htmlindex, whose table pulls in x/text/language and its matchers at startup;
// the switch is static data, so the same labels cost nothing to link.
func charsetEncoding(name string) encoding.Encoding {
	switch name {
	case "unicode-1-1-utf-8", "unicode11utf8", "unicode20utf8", "utf-8",
		"utf8", "x-unicode20utf8":
		return unicode.UTF8
	case "866", "cp866", "csibm866", "ibm866":
		return charmap.CodePage866
	case "csisolatin2", "iso-8859-2", "iso-ir-101", "iso8859-2",
		"iso88592", "iso_8859-2", "iso_8859-2:1987", "l2",
		"latin2":
		return charmap.ISO8859_2
	case "csisolatin3", "iso-8859-3", "iso-ir-109", "iso8859-3",
		"iso88593", "iso_8859-3", "iso_8859-3:1988", "l3",
		"latin3":
		return charmap.ISO8859_3
	case "csisolatin4", "iso-8859-4", "iso-ir-110", "iso8859-4",
		"iso88594", "iso_8859-4", "iso_8859-4:1988", "l4",
		"latin4":
		return charmap.ISO8859_4
	case "csisolatincyrillic", "cyrillic", "iso-8859-5", "iso-ir-144",
		"iso8859-5", "iso88595", "iso_8859-5", "iso_8859-5:1988":
		return charmap.ISO8859_5
	case "arabic", "asmo-708", "csiso88596e", "csiso88596i",
		"csisolatinarabic", "ecma-114", "iso-8859-6", "iso-8859-6-e",
		"iso-8859-6-i", "iso-ir-127", "iso8859-6", "iso88596",
		"iso_8859-6", "iso_8859-6:1987":
		return charmap.ISO8859_6
	case "csisolatingreek", "ecma-118", "elot_928", "greek",
		"greek8", "iso-8859-7", "iso-ir-126", "iso8859-7",
		"iso88597", "iso_8859-7", "iso_8859-7:1987", "sun_eu_greek":
		return charmap.ISO8859_7
	case "csiso88598e", "csisolatinhebrew", "hebrew", "iso-8859-8",
		"iso-8859-8-e", "iso-ir-138", "iso8859-8", "iso88598",
		"iso_8859-8", "iso_8859-8:1988", "visual":
		return charmap.ISO8859_8
	case "csiso88598i", "iso-8859-8-i", "logical":
		return charmap.ISO8859_8I
	case "csisolatin6", "iso-8859-10", "iso-ir-157", "iso8859-10",
		"iso885910", "l6", "latin6":
		return charmap.ISO8859_10
	case "iso-8859-13", "iso8859-13", "iso885913":
		return charmap.ISO8859_13
	case "iso-8859-14", "iso8859-14", "iso885914":
		return charmap.ISO8859_14
	case "csisolatin9", "iso-8859-15", "iso8859-15", "iso885915",
		"iso_8859-15", "l9":
		return charmap.ISO8859_15
	case "iso-8859-16":
		return charmap.ISO8859_16
	case "cskoi8r", "koi", "koi8", "koi8-r",
		"koi8_r":
		return charmap.KOI8R
	case "koi8-ru", "koi8-u":
		return charmap.KOI8U
	case "csmacintosh", "mac", "macintosh", "x-mac-roman":
		return charmap.Macintosh
	case "dos-874", "iso-8859-11", "iso8859-11", "iso885911",
		"tis-620", "windows-874":
		return charmap.Windows874
	case "cp1250", "windows-1250", "x-cp1250":
		return charmap.Windows1250
	case "cp1251", "windows-1251", "x-cp1251":
		return charmap.Windows1251
	case "ansi_x3.4-1968", "ascii", "cp1252", "cp819",
		"csisolatin1", "ibm819", "iso-8859-1", "iso-ir-100",
		"iso8859-1", "iso88591", "iso_8859-1", "iso_8859-1:1987",
		"l1", "latin1", "us-ascii", "windows-1252",
		"x-cp1252":
		return charmap.Windows1252
	case "cp1253", "windows-1253", "x-cp1253":
		return charmap.Windows1253
	case "cp1254", "csisolatin5", "iso-8859-9", "iso-ir-148",
		"iso8859-9", "iso88599", "iso_8859-9", "iso_8859-9:1989",
		"l5", "latin5", "windows-1254", "x-cp1254":
		return charmap.Windows1254
	case "cp1255", "windows-1255", "x-cp1255":
		return charmap.Windows1255
	case "cp1256", "windows-1256", "x-cp1256":
		return charmap.Windows1256
	case "cp1257", "windows-1257", "x-cp1257":
		return charmap.Windows1257
	case "cp1258", "windows-1258", "x-cp1258":
		return charmap.Windows1258
	case "x-mac-cyrillic", "x-mac-ukrainian":
		return charmap.MacintoshCyrillic
	case "chinese", "csgb2312", "csiso58gb231280", "gb2312",
		"gb_2312", "gb_2312-80", "gbk", "iso-ir-58",
		"x-gbk":
		return simplifiedchinese.GBK
	case "gb18030":
		return simplifiedchinese.GB18030
	case "big5", "big5-hkscs", "cn-big5", "csbig5",
		"x-x-big5":
		return traditionalchinese.Big5
	case "cseucpkdfmtjapanese", "euc-jp", "x-euc-jp":
		return japanese.EUCJP
	case "csiso2022jp", "iso-2022-jp":
		return japanese.ISO2022JP
	case "csshiftjis", "ms932", "ms_kanji", "shift-jis",
		"shift_jis", "sjis", "windows-31j", "x-sjis":
		return japanese.ShiftJIS
	case "cseuckr", "csksc56011987", "euc-kr", "iso-ir-149",
		"korean", "ks_c_5601-1987", "ks_c_5601-1989", "ksc5601",
		"ksc_5601", "windows-949":
		return korean.EUCKR
	case "csiso2022kr", "hz-gb-2312", "iso-2022-cn", "iso-2022-cn-ext",
		"iso-2022-kr", "replacement":
		return encoding.Replacement
	case "unicodefffe", "utf-16be":
		return unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM)
	case "csunicode", "iso-10646-ucs-2", "ucs-2", "unicode",
		"unicodefeff", "utf-16", "utf-16le":
		return unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM)
	case "x-user-defined":
		return charmap.XUserDefined
	}
	return nil
}
