package effects

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/XiaoBinGan/golang-anything/internal/replayjson"
)

// HttpResponseRule is one canned HTTP response for the effect sink.
type HttpResponseRule struct {
	// Method is a case-sensitive HTTP method token, or "*" for any method.
	Method string
	// Path is a pattern starting with "/" and supporting "*" wildcards.
	Path        string
	Status      uint16
	ContentType *string
	Body        string
	BodyBase64  bool
}

type httpResponseRuleWire struct {
	Method      string  `json:"method"`
	Path        string  `json:"path"`
	Status      uint16  `json:"status"`
	ContentType *string `json:"content_type,omitempty"`
	Body        string  `json:"body,omitempty"`
	BodyBase64  bool    `json:"body_base64,omitempty"`
}

// Equal compares every saved field of two response rules.
func (r HttpResponseRule) Equal(other HttpResponseRule) bool {
	if r.Method != other.Method || r.Path != other.Path || r.Status != other.Status || r.Body != other.Body || r.BodyBase64 != other.BodyBase64 {
		return false
	}
	if r.ContentType == nil || other.ContentType == nil {
		return r.ContentType == nil && other.ContentType == nil
	}
	return *r.ContentType == *other.ContentType
}

func (r HttpResponseRule) MarshalJSON() ([]byte, error) {
	return replayjson.Marshal(httpResponseRuleWire{
		Method: r.Method, Path: r.Path, Status: r.Status,
		ContentType: r.ContentType, Body: r.Body, BodyBase64: r.BodyBase64,
	})
}

// UnmarshalJSON requires method, path and status, and defaults the optional
// body fields like serde does.
func (r *HttpResponseRule) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := replayjson.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw == nil {
		return fmt.Errorf("effect response must be a JSON object")
	}
	for _, key := range []string{"method", "path", "status"} {
		value, ok := raw[key]
		if !ok {
			return fmt.Errorf("missing field `%s`", key)
		}
		if isJSONNull(value) {
			return fmt.Errorf("field `%s` must not be null", key)
		}
	}
	var next HttpResponseRule
	if err := json.Unmarshal(raw["method"], &next.Method); err != nil {
		return fmt.Errorf("effect response method: %w", err)
	}
	if err := json.Unmarshal(raw["path"], &next.Path); err != nil {
		return fmt.Errorf("effect response path: %w", err)
	}
	if err := json.Unmarshal(raw["status"], &next.Status); err != nil {
		return fmt.Errorf("effect response status: %w", err)
	}
	if value, ok := raw["content_type"]; ok && !isJSONNull(value) {
		var contentType string
		if err := json.Unmarshal(value, &contentType); err != nil {
			return fmt.Errorf("effect response content_type: %w", err)
		}
		next.ContentType = &contentType
	}
	if value, ok := raw["body"]; ok {
		if isJSONNull(value) {
			return fmt.Errorf("field `body` must not be null")
		}
		if err := json.Unmarshal(value, &next.Body); err != nil {
			return fmt.Errorf("effect response body: %w", err)
		}
	}
	if value, ok := raw["body_base64"]; ok {
		if isJSONNull(value) {
			return fmt.Errorf("field `body_base64` must not be null")
		}
		if err := json.Unmarshal(value, &next.BodyBase64); err != nil {
			return fmt.Errorf("effect response body_base64: %w", err)
		}
	}
	*r = next
	return nil
}

func isHTTPToken(text string) bool {
	if text == "" {
		return false
	}
	for i := 0; i < len(text); i++ {
		b := text[i]
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || strings.ContainsRune("!#$%&'*+-.^_`|~", rune(b)) {
			continue
		}
		return false
	}
	return true
}

func firstSpaceIndex(text string) int {
	for index, r := range text {
		if unicode.IsSpace(r) {
			return index
		}
	}
	return -1
}

func trimStartSpace(text string) string {
	return strings.TrimLeftFunc(text, unicode.IsSpace)
}

func asciiLower(text string) string {
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		b := text[i]
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		out.WriteByte(b)
	}
	return out.String()
}

// ParseHTTPResponseRule parses `[METHOD ]/path=STATUS [BODY|@FILE]`, loading
// an @FILE relative to repo. Absolute file paths are accepted unchanged.
func ParseHTTPResponseRule(spec, repo string) (HttpResponseRule, error) {
	trimmed := trimStartSpace(spec)
	first, afterFirst := trimmed, ""
	if index := firstSpaceIndex(trimmed); index >= 0 {
		first = trimmed[:index]
		afterFirst = trimStartSpace(trimmed[index:])
	}
	var method, pathAndStatus, rest string
	if strings.HasPrefix(first, "/") {
		method, pathAndStatus, rest = "*", first, afterFirst
	} else {
		method = first
		pathAndStatus, rest = afterFirst, ""
		if index := firstSpaceIndex(afterFirst); index >= 0 {
			pathAndStatus = afterFirst[:index]
			rest = trimStartSpace(afterFirst[index:])
		}
	}
	if method != "*" && !isHTTPToken(method) {
		return HttpResponseRule{}, fmt.Errorf("--effect-response `%s`: invalid HTTP method `%s`", spec, method)
	}
	equals := strings.LastIndex(pathAndStatus, "=")
	if equals < 0 {
		return HttpResponseRule{}, fmt.Errorf("--effect-response `%s`: give `METHOD /path=STATUS [BODY|@FILE]`", spec)
	}
	path, statusText := pathAndStatus[:equals], pathAndStatus[equals+1:]
	if !strings.HasPrefix(path, "/") {
		return HttpResponseRule{}, fmt.Errorf("--effect-response `%s`: path `%s` must start with `/`", spec, path)
	}
	// Rust's u16 parse accepts a leading `+`; JSON saved statuses cannot carry it, but the
	// command-line form can, so the parse must accept the same spellings as upstream.
	status, err := strconv.ParseInt(statusText, 10, 32)
	if err != nil || status < 200 || status > 599 {
		return HttpResponseRule{}, fmt.Errorf("--effect-response `%s`: invalid HTTP status `%s` (expected 200-599)", spec, statusText)
	}
	rule := HttpResponseRule{Method: method, Path: path, Status: uint16(status)}
	switch {
	case rest == "":
	case strings.HasPrefix(rest, "@"):
		rel := strings.TrimFunc(rest[1:], unicode.IsSpace)
		if rel == "" {
			return HttpResponseRule{}, fmt.Errorf("--effect-response `%s`: missing file path after `@`", spec)
		}
		filePath := rel
		if !filepath.IsAbs(rel) {
			filePath = filepath.Join(repo, rel)
		}
		raw, err := os.ReadFile(filePath)
		if err != nil {
			return HttpResponseRule{}, fmt.Errorf("--effect-response `%s`: cannot read `%s`: %w", spec, filePath, err)
		}
		ext := ruleFileExtension(filePath)
		if utf8.Valid(raw) {
			text := string(raw)
			ct := inferContentType(ext, text)
			rule.Body = text
			rule.ContentType = &ct
		} else {
			ct := "application/octet-stream"
			switch ext {
			case "json":
				ct = "application/json"
			case "xml":
				ct = "application/xml"
			case "html", "htm":
				ct = "text/html; charset=utf-8"
			}
			rule.Body = base64.StdEncoding.EncodeToString(raw)
			rule.BodyBase64 = true
			rule.ContentType = &ct
		}
	default:
		ct := inferContentType("", rest)
		rule.Body = rest
		rule.ContentType = &ct
	}
	return rule, nil
}

// ruleFileExtension is Rust Path::extension in lower case: a file name that starts with a
// dot and has no other dot has no extension, while a trailing dot yields the empty extension.
func ruleFileExtension(path string) string {
	base := path
	if slash := strings.LastIndexAny(base, `/\`); slash >= 0 {
		base = base[slash+1:]
	}
	dot := strings.LastIndexByte(base, '.')
	if dot <= 0 {
		return ""
	}
	return asciiLower(base[dot+1:])
}

func stripHTTPScheme(target string) (string, bool) {
	if len(target) >= 7 && strings.EqualFold(target[:7], "http://") {
		return target[7:], true
	}
	if len(target) >= 8 && strings.EqualFold(target[:8], "https://") {
		return target[8:], true
	}
	return "", false
}

func requestPath(target string) string {
	if rest, ok := stripHTTPScheme(target); ok {
		slash := strings.IndexByte(rest, '/')
		question := strings.IndexByte(rest, '?')
		switch {
		case slash >= 0 && (question < 0 || slash < question):
			return rest[slash:]
		case question >= 0:
			return "/" + rest[question:]
		default:
			return "/"
		}
	}
	if strings.HasPrefix(target, "?") {
		return "/" + target
	}
	return target
}

func globMatch(pattern, text string) bool {
	pi, ti := 0, 0
	star, matchTi := -1, 0
	for ti < len(text) {
		if pi < len(pattern) && pattern[pi] == '*' {
			star = pi
			matchTi = ti
			pi++
		} else if pi < len(pattern) && pattern[pi] == text[ti] {
			pi++
			ti++
		} else if star >= 0 {
			pi = star + 1
			matchTi++
			ti = matchTi
		} else {
			return false
		}
	}
	for pi < len(pattern) && pattern[pi] == '*' {
		pi++
	}
	return pi == len(pattern)
}

func inferContentType(ext, text string) string {
	switch ext {
	case "json":
		return "application/json"
	case "xml":
		return "application/xml"
	case "html", "htm":
		return "text/html; charset=utf-8"
	case "txt":
		return "text/plain; charset=utf-8"
	}
	trimmed := strings.TrimLeftFunc(text, unicode.IsSpace)
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		return "application/json"
	}
	return "text/plain; charset=utf-8"
}

func statusReason(status uint16) string {
	switch status {
	case 200:
		return "OK"
	case 201:
		return "Created"
	case 202:
		return "Accepted"
	case 204:
		return "No Content"
	case 301:
		return "Moved Permanently"
	case 302:
		return "Found"
	case 304:
		return "Not Modified"
	case 400:
		return "Bad Request"
	case 401:
		return "Unauthorized"
	case 403:
		return "Forbidden"
	case 404:
		return "Not Found"
	case 405:
		return "Method Not Allowed"
	case 409:
		return "Conflict"
	case 410:
		return "Gone"
	case 422:
		return "Unprocessable Entity"
	case 429:
		return "Too Many Requests"
	case 500:
		return "Internal Server Error"
	case 502:
		return "Bad Gateway"
	case 503:
		return "Service Unavailable"
	case 504:
		return "Gateway Timeout"
	}
	return "Status"
}

// Matches reports whether the rule serves method and target. The path part of
// an absolute-form target is matched, and a query in the pattern must match.
func (r HttpResponseRule) Matches(method, target string) bool {
	if r.Method != "*" && r.Method != method {
		return false
	}
	path := requestPath(target)
	candidate := path
	if !strings.Contains(r.Path, "?") {
		if index := strings.IndexByte(path, '?'); index >= 0 {
			candidate = path[:index]
		}
	}
	return globMatch(r.Path, candidate)
}

func decodeBase64Lenient(input []byte) []byte {
	out := make([]byte, 0, len(input)*3/4)
	var buf uint32
	var bits uint8
	for _, b := range input {
		var value uint32
		switch {
		case b >= 'A' && b <= 'Z':
			value = uint32(b - 'A')
		case b >= 'a' && b <= 'z':
			value = uint32(b-'a') + 26
		case b >= '0' && b <= '9':
			value = uint32(b-'0') + 52
		case b == '+':
			value = 62
		case b == '/':
			value = 63
		case b == '=':
			return out
		default:
			continue
		}
		buf = (buf << 6) | value
		bits += 6
		if bits >= 8 {
			bits -= 8
			out = append(out, byte(buf>>bits))
		}
	}
	return out
}

// ResponseBytes renders the raw HTTP/1.1 response for a request method. 204,
// 205 and 304 and HEAD responses carry no body or Content-Length.
func (r HttpResponseRule) ResponseBytes(requestMethod string) []byte {
	var body []byte
	if r.BodyBase64 {
		body = decodeBase64Lenient([]byte(r.Body))
	} else {
		body = []byte(r.Body)
	}
	var head strings.Builder
	fmt.Fprintf(&head, "HTTP/1.1 %d %s\r\n", r.Status, statusReason(r.Status))
	noBodyStatus := r.Status == 204 || r.Status == 205 || r.Status == 304
	isHead := requestMethod == "HEAD"
	if !noBodyStatus && r.ContentType != nil {
		fmt.Fprintf(&head, "Content-Type: %s\r\n", *r.ContentType)
	}
	if noBodyStatus || isHead {
		head.WriteString("Connection: close\r\n\r\n")
		return []byte(head.String())
	}
	fmt.Fprintf(&head, "Content-Length: %d\r\nConnection: close\r\n\r\n", len(body))
	out := []byte(head.String())
	return append(out, body...)
}
