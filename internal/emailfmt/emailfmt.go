// Package emailfmt ports the stable RFC 5322/MIME formatter from rust-anything's src/mime.rs.
package emailfmt

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"strings"
	"unicode/utf16"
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
				if v := decodeHeader(h.value); v != "" {
					vals = append(vals, v)
				}
			}
		}
		if len(vals) > 0 {
			fmt.Fprintf(&out, "%s: %s\n", pair[1], strings.Join(vals, ", "))
		}
	}
	var parts []part
	collect(headers, body, 0, &parts)
	for _, p := range parts {
		if p.text {
			fmt.Fprintf(&out, "part %s\n", p.media)
			if t := strings.TrimRight(p.body, "\n"); t != "" {
				out.WriteString(t)
				out.WriteByte('\n')
			}
		} else {
			sum := sha256.Sum256(p.bytes)
			fmt.Fprintf(&out, "attachment %s (%s, %d byte%s, sha256:%s)\n", p.filename, p.media, len(p.bytes), plural(len(p.bytes)), hex.EncodeToString(sum[:]))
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

func decodeHeader(v string) string {
	if strings.Contains(v, "=?") {
		d := &mime.WordDecoder{}
		if s, err := d.DecodeHeader(v); err == nil {
			return s
		}
	}
	return strings.TrimSpace(v)
}

func findHeader(hs []header, name string) string {
	for _, h := range hs {
		if h.name == name {
			return h.value
		}
	}
	return ""
}

func splitHeadersBody(input string) ([]header, string) {
	var block, body string
	if strings.HasPrefix(input, "\n") {
		block, body = "", input[1:]
	} else if i := strings.Index(input, "\n\n"); i >= 0 {
		block, body = input[:i], input[i+2:]
	} else if strings.Contains(firstLine(input), ":") {
		block, body = input, ""
	} else {
		block, body = "", input
	}
	var hs []header
	for _, line := range strings.Split(block, "\n") {
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			if len(hs) > 0 {
				hs[len(hs)-1].value += " " + strings.TrimSpace(line)
			}
			continue
		}
		if name, val, ok := strings.Cut(line, ":"); ok {
			hs = append(hs, header{strings.ToLower(strings.TrimSpace(name)), strings.TrimSpace(val)})
		}
	}
	return hs, body
}
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func collect(hs []header, body string, depth int, out *[]part) {
	ctRaw := findHeader(hs, "content-type")
	if ctRaw == "" {
		ctRaw = "text/plain"
	}
	mediaType, params, err := mime.ParseMediaType(ctRaw)
	if err != nil || mediaType == "" {
		mediaType = "text/plain"
		params = map[string]string{}
	}
	mediaType = strings.ToLower(mediaType)
	if depth < maxDepth && strings.HasPrefix(mediaType, "multipart/") && params["boundary"] != "" {
		if children, ok := splitMultipart(body, params["boundary"]); ok {
			for _, child := range children {
				h, b := splitHeadersBody(child)
				collect(h, b, depth+1, out)
			}
			return
		}
		*out = append(*out, part{text: true, media: "text/plain", body: body})
		return
	}
	cte := strings.ToLower(strings.TrimSpace(findHeader(hs, "content-transfer-encoding")))
	var decoded []byte
	switch cte {
	case "base64":
		clean := strings.Map(func(r rune) rune {
			if r == '\n' || r == '\r' || r == ' ' || r == '\t' {
				return -1
			}
			return r
		}, body)
		if b, err := base64.StdEncoding.DecodeString(clean); err == nil {
			decoded = b
		} else {
			decoded = []byte(body)
		}
	case "quoted-printable":
		decoded, _ = ioReadAllQuoted(strings.NewReader(body))
	default:
		decoded = []byte(body)
	}
	disp, dparams, _ := mime.ParseMediaType(findHeader(hs, "content-disposition"))
	filename := dparams["filename"]
	if filename == "" {
		filename = params["name"]
	}
	attachment := disp == "attachment" || filename != "" || !strings.HasPrefix(mediaType, "text/")
	if attachment {
		if filename == "" {
			filename = "unnamed"
		}
		*out = append(*out, part{media: mediaType, filename: filename, bytes: decoded})
		return
	}
	charset := params["charset"]
	if charset == "" {
		charset = "utf-8"
	}
	text := decodeCharset(decoded, strings.ToLower(charset))
	text = strings.ReplaceAll(text, "\r\n", "\n")
	*out = append(*out, part{text: true, media: mediaType, body: text})
}

func ioReadAllQuoted(r *strings.Reader) ([]byte, error) { return readAllQuoted(r) }
func readAllQuoted(r *strings.Reader) ([]byte, error) {
	q := quotedprintable.NewReader(r)
	var out []byte
	buf := make([]byte, 4096)
	for {
		n, err := q.Read(buf)
		if n > 0 {
			out = append(out, buf[:n]...)
		}
		if err != nil {
			if err.Error() == "EOF" {
				return out, nil
			}
			return out, err
		}
	}
}

func decodeCharset(b []byte, charset string) string {
	switch strings.ReplaceAll(charset, "_", "-") {
	case "iso-8859-1", "latin1", "latin-1":
		out := make([]rune, len(b))
		for i, c := range b {
			out[i] = rune(c)
		}
		return string(out)
	case "utf-16", "utf-16le":
		u := make([]uint16, 0, len(b)/2)
		for i := 0; i+1 < len(b); i += 2 {
			u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
		}
		return string(utf16.Decode(u))
	case "utf-16be":
		u := make([]uint16, 0, len(b)/2)
		for i := 0; i+1 < len(b); i += 2 {
			u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
		}
		return string(utf16.Decode(u))
	}
	return string(b)
}

func splitMultipart(body, boundary string) ([]string, bool) {
	delim, close := "--"+boundary, "--"+boundary+"--"
	var parts []string
	start := -1
	pos := 0
	for pos <= len(body) {
		rest := body[pos:]
		var line string
		next := len(body) + 1
		if i := strings.IndexByte(rest, '\n'); i >= 0 {
			line = rest[:i]
			next = pos + i + 1
		} else {
			line = rest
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
				return parts, true
			}
			if next <= len(body) {
				start = next
			}
		}
		if next > len(body) {
			break
		}
		pos = next
	}
	return nil, false
}
