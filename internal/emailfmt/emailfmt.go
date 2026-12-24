// Package emailfmt ports the stable RFC 5322/MIME formatter from rust-anything's src/mime.rs.
package emailfmt

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

const maxDepth = 16

type header struct{ name, value string }

type part struct {
	text     bool
	media    string
	body     string
	filename string
	bytes    []byte
}

// FormatEmail normalizes a raw SMTP DATA payload into decoded headers and leaf parts.
func FormatEmail(raw string) string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	headers, body := splitHeadersBody(raw)
	var out strings.Builder

	for _, pair := range [][2]string{
		{"from", "From"}, {"sender", "Sender"}, {"to", "To"}, {"cc", "Cc"}, {"reply-to", "Reply-To"},
		{"subject", "Subject"}, {"in-reply-to", "In-Reply-To"}, {"references", "References"},
		{"list-unsubscribe", "List-Unsubscribe"}, {"list-id", "List-Id"}, {"x-priority", "X-Priority"},
		{"importance", "Importance"}, {"priority", "Priority"},
	} {
		var vals []string
		for _, h := range headers {
			if h.name == pair[0] {
				if v := decodeHeaderValue(h.value); v != "" {
					vals = append(vals, v)
				}
			}
		}
		if len(vals) > 0 {
			out.WriteString(pair[1])
			out.WriteString(": ")
			out.WriteString(strings.Join(vals, ", "))
			out.WriteByte('\n')
		}
	}

	var parts []part
	collect(headers, body, 0, &parts)
	for _, p := range parts {
		if p.text {
			out.WriteString("part ")
			out.WriteString(p.media)
			out.WriteByte('\n')
			if t := strings.TrimRight(p.body, "\n"); t != "" {
				out.WriteString(t)
				out.WriteByte('\n')
			}
		} else {
			sum := sha256.Sum256(p.bytes)
			fmt.Fprintf(&out, "attachment %s (%s, %d byte%s, sha256:%s)\n",
				p.filename, p.media, len(p.bytes), plural(len(p.bytes)), hex.EncodeToString(sum[:]))
		}
	}
	return out.String()
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func findHeader(hs []header, name string) (string, bool) {
	for _, h := range hs {
		if h.name == name {
			return h.value, true
		}
	}
	return "", false
}

// splitHeaderBody splits an already LF-normalized message or MIME part into
// the header block and the untouched body slice.
func splitHeaderBody(input string) (string, string) {
	switch {
	case strings.HasPrefix(input, "\n"):
		return "", input[1:]
	default:
		if i := strings.Index(input, "\n\n"); i >= 0 {
			return input[:i], input[i+2:]
		}
		if strings.Contains(firstLine(input), ":") {
			return input, ""
		}
		return "", input
	}
}

// splitHeaderBlock unfolds and lowercases header names. Continuation lines
// with no preceding field are ignored, as are lines without a colon.
func splitHeaderBlock(block string) []header {
	var hs []header
	for _, line := range strings.Split(block, "\n") {
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			if len(hs) > 0 {
				if hs[len(hs)-1].value != "" {
					hs[len(hs)-1].value += " "
				}
				hs[len(hs)-1].value += strings.TrimSpace(line)
			}
			continue
		}
		if name, val, ok := strings.Cut(line, ":"); ok {
			hs = append(hs, header{
				name:  strings.ToLower(strings.TrimSpace(name)),
				value: strings.TrimSpace(val),
			})
		}
	}
	return hs
}

// splitHeadersBody splits an already LF-normalized message or MIME part into
// unfolded, lowercased headers and the untouched body slice.
func splitHeadersBody(input string) ([]header, string) {
	block, body := splitHeaderBody(input)
	return splitHeaderBlock(block), body
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func collect(hs []header, body string, depth int, out *[]part) {
	ctRaw, ok := findHeader(hs, "content-type")
	if !ok {
		ctRaw = "text/plain"
	}
	mediaType, ctParams := parseHeaderParams(ctRaw)
	if mediaType == "" {
		mediaType = "text/plain"
	}

	if depth < maxDepth && strings.HasPrefix(mediaType, "multipart/") {
		if boundary := ctParams["boundary"]; boundary != "" {
			children, ok := splitMultipart(body, boundary)
			if ok {
				for _, child := range children {
					h, b := splitHeadersBody(child)
					collect(h, b, depth+1, out)
				}
			} else {
				*out = append(*out, part{text: true, media: "text/plain", body: body})
			}
			return
		}
	}

	cteRaw, _ := findHeader(hs, "content-transfer-encoding")
	cte := strings.ToLower(strings.TrimSpace(cteRaw))
	var decoded []byte
	switch cte {
	case "base64":
		decoded = decodeBase64(body)
	case "quoted-printable":
		decoded = decodeQuotedPrintable([]byte(body))
	default:
		decoded = []byte(body)
	}

	dispType, dispParams := "", map[string]string{}
	if raw, ok := findHeader(hs, "content-disposition"); ok {
		dispType, dispParams = parseHeaderParams(raw)
	}
	filename, haveFilename := "", false
	if v, ok := dispParams["filename"]; ok {
		filename, haveFilename = v, true
	} else if v, ok := ctParams["name"]; ok {
		filename, haveFilename = v, true
	}
	attachment := dispType == "attachment" || haveFilename || !strings.HasPrefix(mediaType, "text/")
	if attachment {
		if !haveFilename {
			filename = "unnamed"
		}
		*out = append(*out, part{media: mediaType, filename: filename, bytes: decoded})
		return
	}
	charset := "utf-8"
	if v, ok := ctParams["charset"]; ok {
		charset = v
	}
	text := strings.ReplaceAll(decodeCharset(decoded, charset), "\r\n", "\n")
	*out = append(*out, part{text: true, media: mediaType, body: text})
}

// splitMultipart splits a body on "--boundary" / "--boundary--" delimiter
// lines (RFC 2046 §5.1.1). A missing closing delimiter still keeps the final
// part, but a body that never opens a part is reported as malformed.
func splitMultipart(body, boundary string) ([]string, bool) {
	delim, close := "--"+boundary, "--"+boundary+"--"
	var parts []string
	start := -1
	for pos := 0; pos <= len(body); {
		rest := body[pos:]
		line := rest
		next := len(body) + 1
		if i := strings.IndexByte(rest, '\n'); i >= 0 {
			line = rest[:i]
			next = pos + i + 1
		}
		trimmed := strings.TrimRight(line, " \t")
		if trimmed == delim || trimmed == close {
			if start >= 0 {
				end := pos - 1
				if end < start {
					end = start
				}
				parts = append(parts, body[start:end])
			}
			if trimmed == close {
				return parts, start >= 0
			}
			start = next
			if start > len(body) {
				start = len(body)
			}
		}
		if next > len(body) {
			break
		}
		pos = next
	}
	if start >= 0 && start < len(body) {
		parts = append(parts, body[start:])
	}
	return parts, start >= 0
}

// parseHeaderParams parses a structured MIME header value such as
// `text/plain; charset="utf-8"; name*=UTF-8”a%20b.txt`. It handles quoted
// semicolons, RFC 2231 extended/continued values, duplicate-parameter
// conflicts, and encoded-words in ordinary parameters.
func parseHeaderParams(raw string) (string, map[string]string) {
	segments := splitSemicolons(raw)
	main := ""
	if len(segments) > 0 {
		main = strings.ToLower(strings.TrimSpace(segments[0]))
	}

	plain := make(map[string]string)
	extSingle := make(map[string]string)
	cont := make(map[string]map[int]contPiece)
	invalid := make(map[string]bool)
	invalidExtSingle := make(map[string]bool)

	for _, seg := range segments[1:] {
		k, v, ok := strings.Cut(seg, "=")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		val := unquoteParam(strings.TrimSpace(v))
		if base, ok := strings.CutSuffix(key, "*"); ok {
			if name, idx, ok := splitContinuation(base); ok {
				pieces := cont[name]
				if pieces == nil {
					pieces = make(map[int]contPiece)
					cont[name] = pieces
				}
				if _, dup := pieces[idx]; dup {
					invalid[name] = true
				}
				pieces[idx] = contPiece{ext: true, value: val}
			} else {
				if _, dup := extSingle[base]; dup {
					invalidExtSingle[base] = true
				}
				extSingle[base] = decodeRFC2231(val)
			}
		} else if name, idx, ok := splitContinuation(key); ok {
			pieces := cont[name]
			if pieces == nil {
				pieces = make(map[int]contPiece)
				cont[name] = pieces
			}
			if _, dup := pieces[idx]; dup {
				invalid[name] = true
			}
			pieces[idx] = contPiece{ext: false, value: val}
		} else {
			plain[key] = decodeHeaderValue(val)
		}
	}

	params := plain
	for name, pieces := range cont {
		if invalid[name] || !coversFromZero(pieces) {
			continue
		}
		var combined []byte
		charset := ""
		haveCharset := false
		for idx := 0; idx < len(pieces); idx++ {
			piece := pieces[idx]
			if !piece.ext {
				combined = append(combined, piece.value...)
				continue
			}
			encoded := piece.value
			if idx == 0 {
				if label, rest, ok := strings.Cut(piece.value, "'"); ok {
					if _, value, ok := strings.Cut(rest, "'"); ok {
						charset, haveCharset = label, true
						encoded = value
					}
				}
			}
			if !haveCharset {
				charset, haveCharset = "utf-8", true
			}
			combined = append(combined, percentDecode(encoded)...)
		}
		if haveCharset {
			params[name] = decodeCharset(combined, charset)
		} else {
			params[name] = decodeHeaderValue(strings.ToValidUTF8(string(combined), "\uFFFD"))
		}
	}
	for k, v := range extSingle {
		if !invalidExtSingle[k] {
			params[k] = v
		}
	}
	return main, params
}

type contPiece struct {
	ext   bool
	value string
}

func coversFromZero(pieces map[int]contPiece) bool {
	if len(pieces) == 0 {
		return false
	}
	for i := 0; i < len(pieces); i++ {
		if _, ok := pieces[i]; !ok {
			return false
		}
	}
	return true
}

func splitContinuation(key string) (string, int, bool) {
	i := strings.LastIndexByte(key, '*')
	if i < 0 {
		return "", 0, false
	}
	name, num := key[:i], key[i+1:]
	if name == "" || num == "" || num[0] == '-' {
		return "", 0, false
	}
	idx, err := strconv.Atoi(num)
	if err != nil || idx < 0 {
		return "", 0, false
	}
	return name, idx, true
}

// splitSemicolons splits on semicolons outside quoted strings.
func splitSemicolons(s string) []string {
	var out []string
	start := 0
	inQuotes, escape := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if escape {
			escape = false
			continue
		}
		switch c {
		case '\\':
			if inQuotes {
				escape = true
			}
		case '"':
			inQuotes = !inQuotes
		case ';':
			if !inQuotes {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}

// unquoteParam removes surrounding double quotes and resolves quoted-pair
// backslash escapes. Anything not fully quoted is returned unchanged.
func unquoteParam(s string) string {
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return s
	}
	inner := s[1 : len(s)-1]
	var out strings.Builder
	for i := 0; i < len(inner); {
		if inner[i] == '\\' && i+1 < len(inner) {
			i++
		}
		_, size := utf8.DecodeRuneInString(inner[i:])
		out.WriteString(inner[i : i+size])
		i += size
	}
	return out.String()
}

// decodeRFC2231 decodes `charset'lang'percent-encoded` (falling back to plain
// percent-decoding as UTF-8 when the charset/lang prefix is absent).
func decodeRFC2231(s string) string {
	if charset, rest, ok := strings.Cut(s, "'"); ok {
		if _, encoded, ok := strings.Cut(rest, "'"); ok {
			return decodeCharset(percentDecode(encoded), charset)
		}
	}
	return decodeCharset(percentDecode(s), "utf-8")
}

func percentDecode(s string) []byte {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if hi, ok := hexVal(s[i+1]); ok {
				if lo, ok := hexVal(s[i+2]); ok {
					out = append(out, hi<<4|lo)
					i += 2
					continue
				}
			}
		}
		out = append(out, s[i])
	}
	return out
}

func hexVal(b byte) (byte, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	case b >= 'A' && b <= 'F':
		return b - 'A' + 10, true
	}
	return 0, false
}

// qWordDecode decodes the Q payload of an RFC 2047 encoded-word.
func decodeQWord(input []byte) []byte {
	out := make([]byte, 0, len(input))
	for i := 0; i < len(input); {
		switch input[i] {
		case '_':
			out = append(out, ' ')
			i++
		case '=':
			if i+2 < len(input) {
				hi, okHi := hexVal(input[i+1])
				lo, okLo := hexVal(input[i+2])
				if okHi && okLo {
					out = append(out, hi<<4|lo)
					i += 3
					continue
				}
			}
			out = append(out, '=')
			i++
		default:
			out = append(out, input[i])
			i++
		}
	}
	return out
}

// decodeQuotedPrintable implements RFC 2045 decoding with soft line breaks
// (including transport-padding spaces/tabs) and leaves malformed escapes
// literal instead of failing the whole body.
func decodeQuotedPrintable(input []byte) []byte {
	out := make([]byte, 0, len(input))
	for i := 0; i < len(input); {
		if input[i] == '=' {
			j := i + 1
			for j < len(input) && (input[j] == ' ' || input[j] == '\t') {
				j++
			}
			if j+1 < len(input) && input[j] == '\r' && input[j+1] == '\n' {
				i = j + 2
				continue
			}
			if j < len(input) && input[j] == '\n' {
				i = j + 1
				continue
			}
			if i+2 < len(input) {
				hi, okHi := hexVal(input[i+1])
				lo, okLo := hexVal(input[i+2])
				if okHi && okLo {
					out = append(out, hi<<4|lo)
					i += 3
					continue
				}
			}
		}
		out = append(out, input[i])
		i++
	}
	return out
}

// decodeBase64 implements the MIME lenient decoder used upstream: bytes
// outside the base64 alphabet are skipped and the first '=' ends input.
func decodeBase64(input string) []byte {
	out := make([]byte, 0, len(input)*3/4)
	var buf uint32
	var bits uint
	for i := 0; i < len(input); i++ {
		b := input[i]
		if b == '=' {
			break
		}
		var val byte
		switch {
		case b >= 'A' && b <= 'Z':
			val = b - 'A'
		case b >= 'a' && b <= 'z':
			val = b - 'a' + 26
		case b >= '0' && b <= '9':
			val = b - '0' + 52
		case b == '+':
			val = 62
		case b == '/':
			val = 63
		default:
			continue
		}
		buf = buf<<6 | uint32(val)
		bits += 6
		if bits >= 8 {
			bits -= 8
			out = append(out, byte(buf>>bits))
			buf &= 1<<bits - 1
		}
	}
	return out
}
