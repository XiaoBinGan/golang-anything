package app

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	httpCaptureLimit = 16 * 1024 * 1024
	httpHeadLimit    = 1 << 20
)

var (
	errHTTPMessageTooLarge       = errors.New("HTTP message exceeds capture limit")
	errHTTPHeadTooLarge          = errors.New("HTTP header is too large")
	errUnsupportedTransferCoding = errors.New("unsupported HTTP transfer coding")
)

// httpHeader keeps wire spelling and order.
type httpHeader struct {
	Name  string
	Value string
}

// wireRequest is one parsed HTTP/1.x request. The original headers are retained for the skip
// checks; nominated headers and framing are removed only from what is forwarded or saved.
type wireRequest struct {
	Method  string
	Target  string
	Version string
	Headers []httpHeader
	Body    []byte
	HasBody bool
	// nominated holds the lower-case field names named by Connection.
	nominated map[string]bool
}

// wireResponse is one parsed upstream HTTP/1.x response, buffered in full.
type wireResponse struct {
	Code    int
	Reason  string
	Headers []httpHeader
	Body    []byte
}

// httpLimitReader caps bytes read from a connection per message. It reports overflow instead of
// turning a truncated body into a clean end of file.
type httpLimitReader struct {
	r         io.Reader
	remaining int64
}

func (l *httpLimitReader) Read(p []byte) (int, error) {
	if l.remaining <= 0 {
		return 0, errHTTPMessageTooLarge
	}
	if int64(len(p)) > l.remaining {
		p = p[:l.remaining]
	}
	n, err := l.r.Read(p)
	l.remaining -= int64(n)
	return n, err
}

// readLineCRLF reads one CRLF-terminated line without its terminator, bounded by max bytes
// including the terminator.
func readLineCRLF(br *bufio.Reader, max int) (string, error) {
	if max <= 0 {
		return "", errHTTPHeadTooLarge
	}
	var b strings.Builder
	for {
		frag, err := br.ReadSlice('\n')
		if b.Len()+len(frag) > max {
			return "", errHTTPHeadTooLarge
		}
		b.Write(frag)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			return "", err
		}
		break
	}
	line := b.String()
	if !strings.HasSuffix(line, "\r\n") {
		return "", errors.New("HTTP line must end in CRLF")
	}
	return line[:len(line)-2], nil
}

// readHeadLines reads a start line and header lines up to the empty line.
func readHeadLines(br *bufio.Reader, limit int) ([]string, error) {
	var lines []string
	total := 0
	for {
		line, err := readLineCRLF(br, limit-total)
		if err != nil {
			return nil, err
		}
		total += len(line) + 2
		if line == "" {
			if len(lines) == 0 {
				return nil, errors.New("empty HTTP message")
			}
			return lines, nil
		}
		lines = append(lines, line)
	}
}

func isHTTPToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9') {
			continue
		}
		switch c {
		case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
			continue
		}
		return false
	}
	return true
}

func parseHeaderLines(lines []string) ([]httpHeader, error) {
	headers := make([]httpHeader, 0, len(lines))
	for _, line := range lines {
		colon := strings.IndexByte(line, ':')
		if colon < 0 {
			return nil, fmt.Errorf("not an HTTP header: %q", line)
		}
		name := strings.TrimSpace(line[:colon])
		value := strings.TrimSpace(line[colon+1:])
		if !isHTTPToken(name) {
			return nil, fmt.Errorf("invalid HTTP header name %q", name)
		}
		if strings.ContainsAny(value, "\r\n") {
			return nil, fmt.Errorf("invalid HTTP header value for %q", name)
		}
		headers = append(headers, httpHeader{Name: name, Value: value})
	}
	return headers, nil
}

func headerValues(headers []httpHeader, name string) []string {
	var out []string
	for _, h := range headers {
		if strings.EqualFold(h.Name, name) {
			out = append(out, h.Value)
		}
	}
	return out
}

func firstHeader(headers []httpHeader, name string) (string, bool) {
	for _, h := range headers {
		if strings.EqualFold(h.Name, name) {
			return h.Value, true
		}
	}
	return "", false
}

func connectionNominated(headers []httpHeader) map[string]bool {
	nominated := map[string]bool{}
	for _, h := range headers {
		if !strings.EqualFold(h.Name, "connection") {
			continue
		}
		for _, part := range strings.Split(h.Value, ",") {
			name := strings.ToLower(strings.TrimSpace(part))
			if name != "" {
				nominated[name] = true
			}
		}
	}
	return nominated
}

// parseTransferCodings accepts the comma-separated transfer codings this capture supports at
// validation time. Parameters are rejected only for chunked, as in HTTP/1.1.
func parseTransferCodings(values []string) ([]string, error) {
	var codings []string
	for _, value := range values {
		for _, item := range strings.Split(value, ",") {
			item = strings.TrimSpace(item)
			if item == "" {
				return nil, errors.New("invalid Transfer-Encoding")
			}
			parts := strings.Split(item, ";")
			coding := strings.ToLower(strings.TrimSpace(parts[0]))
			if !isHTTPToken(coding) {
				return nil, errors.New("invalid Transfer-Encoding")
			}
			if coding == "chunked" && len(parts) > 1 {
				return nil, errors.New("chunked transfer coding cannot have parameters")
			}
			codings = append(codings, coding)
		}
	}
	return codings, nil
}

// parseContentLength validates one or more Content-Length fields (which may themselves be comma
// lists) and returns their common value.
func parseContentLength(values []string) (int64, bool, error) {
	if len(values) == 0 {
		return 0, false, nil
	}
	var common int64
	seen := false
	for _, value := range values {
		for _, item := range strings.Split(value, ",") {
			item = strings.TrimSpace(item)
			if item == "" {
				return 0, false, errors.New("invalid Content-Length")
			}
			for i := 0; i < len(item); i++ {
				if item[i] < '0' || item[i] > '9' {
					return 0, false, errors.New("invalid Content-Length")
				}
			}
			n, err := strconv.ParseUint(item, 10, 63)
			if err != nil {
				return 0, false, errors.New("invalid Content-Length")
			}
			if seen && int64(n) != common {
				return 0, false, errors.New("conflicting Content-Length headers")
			}
			common = int64(n)
			seen = true
		}
	}
	return common, true, nil
}

// normalizeRequestTarget accepts origin-form and absolute-form request targets.
func normalizeRequestTarget(method, target string) (string, error) {
	if strings.HasPrefix(target, "/") {
		return target, nil
	}
	if method == "OPTIONS" && target == "*" {
		return target, nil
	}
	if !strings.Contains(target, "://") {
		return "", fmt.Errorf("not an HTTP request target: %q", target)
	}
	u, err := url.Parse(target)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("not an HTTP request target: %q", target)
	}
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	if u.RawQuery != "" {
		path += "?" + u.RawQuery
	}
	return path, nil
}

func readChunked(br *bufio.Reader, limit int64) ([]byte, error) {
	var body []byte
	for {
		line, err := readLineCRLF(br, httpHeadLimit)
		if err != nil {
			return nil, err
		}
		sizeText, _, _ := strings.Cut(line, ";")
		sizeText = strings.TrimSpace(sizeText)
		if sizeText == "" {
			return nil, errors.New("bad chunk size")
		}
		for i := 0; i < len(sizeText); i++ {
			c := sizeText[i]
			if !(('0' <= c && c <= '9') || ('a' <= c && c <= 'f') || ('A' <= c && c <= 'F')) {
				return nil, errors.New("bad chunk size")
			}
		}
		size, err := strconv.ParseUint(sizeText, 16, 63)
		if err != nil {
			return nil, errors.New("bad chunk size")
		}
		if size == 0 {
			// Consume trailers. They are not part of the buffered body.
			for {
				trailer, err := readLineCRLF(br, httpHeadLimit)
				if err != nil {
					return nil, err
				}
				if trailer == "" {
					return body, nil
				}
			}
		}
		if int64(len(body))+int64(size) > limit {
			return nil, errHTTPMessageTooLarge
		}
		chunk := make([]byte, int(size))
		if _, err := io.ReadFull(br, chunk); err != nil {
			return nil, err
		}
		var crlf [2]byte
		if _, err := io.ReadFull(br, crlf[:]); err != nil {
			return nil, err
		}
		if crlf != [2]byte{'\r', '\n'} {
			return nil, errors.New("bad chunk terminator")
		}
		body = append(body, chunk...)
	}
}

// readWireRequest reads one request and buffers its decoded body. It writes 100 Continue to w
// when the client asked for it, after validating framing.
func readWireRequest(br *bufio.Reader, w io.Writer) (*wireRequest, error) {
	lines, err := readHeadLines(br, httpHeadLimit)
	if err != nil {
		return nil, err
	}
	parts := strings.Fields(lines[0])
	if len(parts) != 3 {
		return nil, fmt.Errorf("not an HTTP request: %q", lines[0])
	}
	method, rawTarget, version := parts[0], parts[1], parts[2]
	if !isHTTPToken(method) {
		return nil, fmt.Errorf("not an HTTP request: %q", lines[0])
	}
	if !strings.HasPrefix(version, "HTTP/1.") {
		return nil, fmt.Errorf("not an HTTP request: %q", lines[0])
	}
	target, err := normalizeRequestTarget(method, rawTarget)
	if err != nil {
		return nil, err
	}
	headers, err := parseHeaderLines(lines[1:])
	if err != nil {
		return nil, err
	}
	hosts := headerValues(headers, "host")
	if len(hosts) > 1 {
		return nil, errors.New("multiple Host headers")
	}

	clValues := headerValues(headers, "content-length")
	cl, hasCL, err := parseContentLength(clValues)
	if err != nil {
		return nil, err
	}
	if hasCL && cl > httpCaptureLimit {
		return nil, errHTTPMessageTooLarge
	}
	teValues := headerValues(headers, "transfer-encoding")
	codings, err := parseTransferCodings(teValues)
	if err != nil {
		return nil, err
	}
	chunked := false
	if len(codings) > 0 {
		if version == "HTTP/1.0" {
			return nil, errors.New("Transfer-Encoding is not valid for HTTP/1.0")
		}
		if hasCL {
			return nil, errors.New("Transfer-Encoding with Content-Length")
		}
		if codings[len(codings)-1] != "chunked" {
			return nil, errors.New("request Transfer-Encoding must end in chunked")
		}
		count := 0
		for _, coding := range codings {
			if coding == "chunked" {
				count++
			}
		}
		if count != 1 {
			return nil, errors.New("chunked transfer coding must appear exactly once")
		}
		if len(codings) > 1 {
			return nil, errUnsupportedTransferCoding
		}
		chunked = true
	}

	if expect, ok := firstHeader(headers, "expect"); ok && strings.EqualFold(strings.TrimSpace(expect), "100-continue") {
		if _, err := io.WriteString(w, "HTTP/1.1 100 Continue\r\n\r\n"); err != nil {
			return nil, err
		}
	}

	req := &wireRequest{
		Method:    method,
		Target:    target,
		Version:   version,
		Headers:   headers,
		nominated: connectionNominated(headers),
	}
	switch {
	case chunked:
		body, err := readChunked(br, httpCaptureLimit-int64(httpHeadLimit))
		if err != nil {
			return nil, err
		}
		req.Body = body
		req.HasBody = true
	case hasCL:
		body := make([]byte, int(cl))
		if _, err := io.ReadFull(br, body); err != nil {
			return nil, err
		}
		req.Body = body
		req.HasBody = true
	}
	return req, nil
}

// forwardHeaders are the request fields upstream accepts after parsing: framing fields and
// connection-nominated fields are regenerated or dropped.
func (req *wireRequest) forwardHeaders() []httpHeader {
	var out []httpHeader
	for _, h := range req.Headers {
		lower := strings.ToLower(h.Name)
		if lower == "connection" || lower == "keep-alive" || lower == "content-length" ||
			lower == "transfer-encoding" || lower == "expect" || req.nominated[lower] {
			continue
		}
		out = append(out, h)
	}
	return out
}

// encodedRequest serializes the request sent to the upstream. It keeps the client's Host and
// closes the connection after one exchange, matching the upstream capture contract.
func (req *wireRequest) encodedRequest(upstream string) ([]byte, error) {
	host, ok := firstHeader(req.Headers, "host")
	if !ok || host == "" {
		host = upstream
	}
	for _, s := range []string{req.Method, req.Target, host} {
		if strings.ContainsAny(s, "\r\n") {
			return nil, errors.New("invalid CR/LF in HTTP request line or Host header")
		}
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n", req.Method, req.Target, host)
	// Repeated field lines become one comma-joined field (semicolon-joined for
	// Cookie), retaining the first spelling and sorting by lower-case name, as
	// upstream's request parser does before forwarding.
	for _, h := range combineHeaders(req.forwardHeaders(), nil) {
		lower := strings.ToLower(h.Name)
		if lower == "host" || lower == "connection" || lower == "content-length" || lower == "transfer-encoding" {
			continue
		}
		if strings.ContainsAny(h.Name, "\r\n") || strings.ContainsAny(h.Value, "\r\n") {
			return nil, fmt.Errorf("invalid CR/LF in HTTP header %q", h.Name)
		}
		fmt.Fprintf(&b, "%s: %s\r\n", h.Name, h.Value)
	}
	if req.HasBody || req.Method == "POST" || req.Method == "PUT" || req.Method == "PATCH" {
		fmt.Fprintf(&b, "Content-Length: %d\r\n", len(req.Body))
	}
	b.WriteString("\r\n")
	b.Write(req.Body)
	return b.Bytes(), nil
}

func readWireResponse(br *bufio.Reader, headOnly bool) (*wireResponse, error) {
	for {
		lines, err := readHeadLines(br, httpHeadLimit)
		if err != nil {
			return nil, err
		}
		fields := strings.Fields(lines[0])
		if len(fields) < 2 || !strings.HasPrefix(fields[0], "HTTP/") {
			return nil, fmt.Errorf("not an HTTP response: %q", lines[0])
		}
		code, err := strconv.ParseUint(fields[1], 10, 16)
		if err != nil {
			return nil, fmt.Errorf("not an HTTP response: %q", lines[0])
		}
		reason := ""
		if idx := strings.Index(lines[0], fields[1]); idx >= 0 {
			reason = strings.TrimSpace(lines[0][idx+len(fields[1]):])
		}
		headers, err := parseHeaderLines(lines[1:])
		if err != nil {
			return nil, err
		}
		if code != 101 && code >= 100 && code < 200 {
			// Interim response: the real one follows.
			continue
		}
		resp := &wireResponse{Code: int(code), Reason: reason, Headers: headers}
		bodyless := headOnly || code == 204 || code == 304 || (code >= 100 && code < 200)
		if bodyless {
			resp.Body = []byte{}
			return resp, nil
		}
		teValues := headerValues(headers, "transfer-encoding")
		codings, err := parseTransferCodings(teValues)
		if err != nil {
			return nil, err
		}
		chunked := len(codings) == 1 && codings[0] == "chunked"
		if len(codings) > 0 && !chunked {
			return nil, errUnsupportedTransferCoding
		}
		if chunked {
			body, err := readChunked(br, httpCaptureLimit-int64(httpHeadLimit))
			if err != nil {
				return nil, err
			}
			resp.Body = body
			return resp, nil
		}
		cl, hasCL, err := parseContentLength(headerValues(headers, "content-length"))
		if err != nil {
			return nil, err
		}
		if hasCL {
			if cl > httpCaptureLimit-int64(httpHeadLimit) {
				return nil, errHTTPMessageTooLarge
			}
			body := make([]byte, int(cl))
			if _, err := io.ReadFull(br, body); err != nil {
				return nil, err
			}
			resp.Body = body
			return resp, nil
		}
		var body []byte
		buf := make([]byte, 32*1024)
		for {
			n, readErr := br.Read(buf)
			if n > 0 {
				if len(body)+n > httpCaptureLimit {
					return nil, errHTTPMessageTooLarge
				}
				body = append(body, buf[:n]...)
			}
			if readErr != nil {
				if readErr == io.EOF {
					break
				}
				return nil, readErr
			}
		}
		resp.Body = body
		return resp, nil
	}
}

// exchangeUpstream sends one buffered request and reads one complete response.
func exchangeUpstream(upstream string, req *wireRequest, timeout time.Duration) (*wireResponse, error) {
	resp, _, err := exchangeUpstreamMessage(upstream, req, timeout, false)
	return resp, err
}

// exchangeUpstreamRaw is the capture path: it also returns the response bytes
// exactly as read, so the client answer can be relayed without rewriting
// chunked framing or headers.
func exchangeUpstreamRaw(upstream string, req *wireRequest, timeout time.Duration) (*wireResponse, []byte, error) {
	return exchangeUpstreamMessage(upstream, req, timeout, true)
}

func exchangeUpstreamMessage(upstream string, req *wireRequest, timeout time.Duration, keepRaw bool) (*wireResponse, []byte, error) {
	raw, err := req.encodedRequest(upstream)
	if err != nil {
		return nil, nil, err
	}
	conn, err := net.DialTimeout("tcp", upstream, timeout)
	if err != nil {
		return nil, nil, err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return nil, nil, err
	}
	if _, err := conn.Write(raw); err != nil {
		return nil, nil, err
	}
	var observed bytes.Buffer
	var source io.Reader = conn
	if keepRaw {
		source = io.TeeReader(conn, &observed)
	}
	lim := &httpLimitReader{r: source, remaining: httpCaptureLimit}
	br := bufio.NewReaderSize(lim, 32*1024)
	resp, err := readWireResponse(br, req.Method == "HEAD")
	if err != nil {
		return nil, nil, err
	}
	return resp, observed.Bytes(), nil
}

// encodedResponse relays the buffered answer to the client. Hop-by-hop framing is rewritten so a
// captured (including chunked or connection-closing) upstream answer becomes one closed message.
func encodedResponse(resp *wireResponse, requestMethod string) []byte {
	bodyless := requestMethod == "HEAD" || resp.Code == 204 || resp.Code == 304 ||
		(resp.Code >= 100 && resp.Code < 200)
	var b bytes.Buffer
	fmt.Fprintf(&b, "HTTP/1.1 %d %s\r\n", resp.Code, resp.Reason)
	for _, h := range resp.Headers {
		lower := strings.ToLower(h.Name)
		if lower == "connection" || lower == "keep-alive" || lower == "proxy-connection" {
			continue
		}
		if !bodyless && (lower == "content-length" || lower == "transfer-encoding") {
			continue
		}
		fmt.Fprintf(&b, "%s: %s\r\n", h.Name, h.Value)
	}
	if !bodyless {
		fmt.Fprintf(&b, "Content-Length: %d\r\n", len(resp.Body))
	}
	b.WriteString("Connection: close\r\n\r\n")
	if !bodyless {
		b.Write(resp.Body)
	}
	return b.Bytes()
}

func writeHTTPErrorResponse(w io.Writer, err error) {
	status := "400 Bad Request"
	if errors.Is(err, errUnsupportedTransferCoding) {
		status = "501 Not Implemented"
	}
	_, _ = io.WriteString(w, "HTTP/1.1 "+status+"\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
}
