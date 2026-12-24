package effects

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

// Bounds shared with the upstream HTTP effect sink.
const (
	MaxBody = 16 * 1024 * 1024
	MaxHead = 256 * 1024
)

// ioTimeout is a per-read idle bound, not a deadline for the whole connection:
// an upload that keeps making progress may outlive it, as upstream's socket read
// timeout does. It is a variable only so in-package tests can exercise expiry
// without sleeping for five seconds.
var (
	ioTimeout = 5 * time.Second
	settle    = 2 * time.Second
)

// timedConn refreshes the read deadline before every underlying socket read.
// bufio may have buffered bytes already; those need no network wait, and the
// next actual read starts a fresh upstream-style idle interval.
type timedConn struct {
	net.Conn
}

func (c timedConn) Read(p []byte) (int, error) {
	_ = c.SetReadDeadline(time.Now().Add(ioTimeout))
	return c.Conn.Read(p)
}

func (c timedConn) Write(p []byte) (int, error) {
	_ = c.SetWriteDeadline(time.Now().Add(ioTimeout))
	return c.Conn.Write(p)
}

// EnvVar is one environment variable the sinks ask the case to inherit.
type EnvVar struct {
	Name  string
	Value string
}

type httpSink struct {
	port       uint16
	listener   net.Listener
	stop       chan struct{}
	acceptDone chan struct{}
	wg         sync.WaitGroup
}

// Sinks are the running effect servers. Recorded events accumulate until they
// are drained.
type Sinks struct {
	config EffectsConfig
	http   *httpSink
	smtp   *smtpSink

	mu     sync.Mutex
	events []string
	active atomic.Int64

	closeOnce sync.Once
}

// Start binds each configured sink on a loopback ephemeral port. HTTP rules
// are validated before either listener is bound, and a failed bind closes any
// listener already opened for this Sinks value.
func Start(config *EffectsConfig) (*Sinks, error) {
	if config == nil {
		config = &EffectsConfig{}
	}
	if config.HTTP {
		for _, rule := range config.HTTPResponses {
			if rule.Status < 200 || rule.Status > 599 {
				return nil, fmt.Errorf("saved effect response `%s %s` has invalid HTTP status %d (expected 200-599)", rule.Method, rule.Path, rule.Status)
			}
		}
	}
	sinks := &Sinks{config: config.clone()}
	if config.HTTP {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, fmt.Errorf("starting an effect sink: %w", err)
		}
		port := uint16(listener.Addr().(*net.TCPAddr).Port)
		sinks.http = &httpSink{port: port, listener: listener, stop: make(chan struct{}), acceptDone: make(chan struct{})}
	}
	if config.SMTP {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			if sinks.http != nil {
				_ = sinks.http.listener.Close()
			}
			return nil, fmt.Errorf("starting an effect sink: %w", err)
		}
		port := uint16(listener.Addr().(*net.TCPAddr).Port)
		sinks.smtp = &smtpSink{port: port, listener: listener, stop: make(chan struct{}), acceptDone: make(chan struct{})}
	}
	if sinks.http != nil {
		go sinks.acceptHTTP(sinks.http)
	}
	if sinks.smtp != nil {
		go sinks.acceptSMTP(sinks.smtp)
	}
	return sinks, nil
}

func (s *Sinks) acceptHTTP(sink *httpSink) {
	defer close(sink.acceptDone)
	for {
		conn, err := sink.listener.Accept()
		if err != nil {
			select {
			case <-sink.stop:
				return
			default:
				time.Sleep(5 * time.Millisecond)
				continue
			}
		}
		sink.wg.Add(1)
		go func() {
			defer sink.wg.Done()
			s.active.Add(1)
			defer s.active.Add(-1)
			defer conn.Close()
			if tcp, ok := conn.(*net.TCPConn); ok {
				_ = tcp.SetNoDelay(true)
			}
			s.serveHTTP(conn, sink.port)
		}()
	}
}

// Env returns the environment additions for the running sinks, in upstream's
// order: HTTP sink variables, SMTP sink variables, then configured variables
// in sorted name order.
func (s *Sinks) Env() []EnvVar {
	out := []EnvVar{}
	if s.http != nil {
		url := fmt.Sprintf("http://127.0.0.1:%d", s.http.port)
		for _, name := range []string{
			"RUST_ANYTHING_HTTP_SINK", "HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy",
		} {
			out = append(out, EnvVar{Name: name, Value: url})
		}
		for _, name := range []string{"NO_PROXY", "no_proxy"} {
			out = append(out, EnvVar{Name: name, Value: ""})
		}
	}
	if s.smtp != nil {
		port := strconv.Itoa(int(s.smtp.port))
		out = append(out,
			EnvVar{Name: "SMTP_HOST", Value: "127.0.0.1"},
			EnvVar{Name: "SMTP_PORT", Value: port},
			EnvVar{Name: "RUST_ANYTHING_SMTP_SINK", Value: "smtp://127.0.0.1:" + port},
		)
	}
	for _, name := range sortedEnvNames(s.config.Env) {
		kind := s.config.Env[name]
		value := ""
		switch kind {
		case "http-url":
			if s.http == nil {
				continue
			}
			value = fmt.Sprintf("http://127.0.0.1:%d", s.http.port)
		case "smtp-host":
			if s.smtp == nil {
				continue
			}
			value = "127.0.0.1"
		case "smtp-port":
			if s.smtp == nil {
				continue
			}
			value = strconv.Itoa(int(s.smtp.port))
		case "smtp-url":
			if s.smtp == nil {
				continue
			}
			value = fmt.Sprintf("smtp://127.0.0.1:%d", s.smtp.port)
		default:
			continue
		}
		out = append(out, EnvVar{Name: name, Value: value})
	}
	return out
}

// Port reports the bound HTTP sink port, or zero when the HTTP sink is off.
// It remains HTTP-only so existing callers keep their meaning; use SMTPPort
// for the mail sink.
func (s *Sinks) Port() uint16 {
	if s.http == nil {
		return 0
	}
	return s.http.port
}

// SMTPPort reports the bound SMTP sink port, or zero when the SMTP sink is off.
func (s *Sinks) SMTPPort() uint16 {
	if s.smtp == nil {
		return 0
	}
	return s.smtp.port
}

func (s *Sinks) push(event string) {
	s.mu.Lock()
	s.events = append(s.events, event)
	s.mu.Unlock()
}

// Drain waits up to the upstream settle bound for active connections, then
// returns and clears every recorded event. It does not run --db-dump.
func (s *Sinks) Drain() string {
	deadline := time.Now().Add(settle)
	for s.active.Load() > 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	text := strings.Join(s.events, "")
	s.events = nil
	return text
}

// Close stops accepting connections and waits for the accept loop and active
// handlers to finish. It is safe to call more than once.
func (s *Sinks) Close() {
	s.closeOnce.Do(func() {
		if s.http != nil {
			close(s.http.stop)
			_ = s.http.listener.Close()
			<-s.http.acceptDone
			s.http.wg.Wait()
		}
		if s.smtp != nil {
			close(s.smtp.stop)
			_ = s.smtp.listener.Close()
			<-s.smtp.acceptDone
			s.smtp.wg.Wait()
		}
	})
}

type headStatus int

const (
	headEnd headStatus = iota
	headText
	headTooLong
)

func readHeadLine(reader *bufio.Reader, budget *int) ([]byte, headStatus) {
	var buf []byte
	for {
		b, err := reader.ReadByte()
		if err != nil {
			// Only a genuine EOF may end a final unterminated line. A socket
			// timeout with buffered bytes must not turn a partial request line
			// into a request that was never fully sent.
			if len(buf) == 0 || err != io.EOF {
				return nil, headEnd
			}
			break
		}
		buf = append(buf, b)
		if b == '\n' {
			break
		}
		if len(buf) > *budget {
			return nil, headTooLong
		}
	}
	if len(buf) > *budget {
		return nil, headTooLong
	}
	*budget -= len(buf)
	return buf, headText
}

func readHeadText(reader *bufio.Reader, budget *int) (string, headStatus) {
	raw, status := readHeadLine(reader, budget)
	if status != headText {
		return "", status
	}
	if !utf8.Valid(raw) {
		return "", headEnd
	}
	return string(raw), headText
}

func (s *Sinks) serveHTTP(conn net.Conn, localPort uint16) {
	conn = timedConn{conn}
	reader := bufio.NewReader(conn)
	headBudget := MaxHead
	line, status := readHeadText(reader, &headBudget)
	if status == headEnd {
		return
	}
	if status == headTooLong {
		s.writeRaw(conn, "HTTP/1.1 431 Request Header Fields Too Large\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return
	}
	parts := strings.Fields(line)
	method, target := "", ""
	if len(parts) > 0 {
		method = parts[0]
	}
	if len(parts) > 1 {
		target = parts[1]
	}
	headers := [][2]string{}
	for {
		header, status := readHeadText(reader, &headBudget)
		if status == headEnd {
			break
		}
		if status == headTooLong {
			s.writeRaw(conn, "HTTP/1.1 431 Request Header Fields Too Large\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
			return
		}
		header = strings.TrimRightFunc(header, unicode.IsSpace)
		if header == "" {
			break
		}
		if colon := strings.IndexByte(header, ':'); colon >= 0 {
			headers = append(headers, [2]string{strings.ToLower(strings.TrimSpace(header[:colon])), strings.TrimSpace(header[colon+1:])})
		}
	}
	header := func(name string) (string, bool) {
		for _, pair := range headers {
			if pair[0] == name {
				return pair[1], true
			}
		}
		return "", false
	}
	if strings.EqualFold(method, "CONNECT") {
		s.push(fmt.Sprintf("https CONNECT %s\n", target))
		s.writeRaw(conn, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return
	}
	body := []byte{}
	complete := true
	trailerBudget := MaxHead
	if transferEncoding, ok := header("transfer-encoding"); ok && strings.EqualFold(transferEncoding, "chunked") {
		for {
			sizeBudget := MaxHead
			sizeLine, status := readHeadText(reader, &sizeBudget)
			if status != headText {
				complete = false
				break
			}
			n, valid := parseChunkSize(sizeLine)
			if !valid {
				complete = false
				break
			}
			if n == 0 {
				for {
					raw, status := readHeadLine(reader, &trailerBudget)
					if status != headText {
						complete = false
						break
					}
					if bytes.Equal(raw, []byte("\r\n")) || bytes.Equal(raw, []byte("\n")) {
						break
					}
				}
				break
			}
			withCRLF := n + 2
			if n > uint64(MaxBody) || uint64(len(body))+n > MaxBody {
				complete = false
				break
			}
			chunk := make([]byte, withCRLF)
			if _, err := io.ReadFull(reader, chunk); err != nil {
				complete = false
				break
			}
			if !bytes.Equal(chunk[n:], []byte("\r\n")) {
				complete = false
				break
			}
			body = append(body, chunk[:n]...)
		}
	} else if length, ok := header("content-length"); ok {
		n, valid := parseContentLength(length)
		if !valid {
			complete = false
		} else if n > MaxBody {
			s.writeRaw(conn, "HTTP/1.1 413 Payload Too Large\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
			return
		} else {
			body = make([]byte, n)
			read, err := io.ReadFull(reader, body)
			if err != nil || read != n {
				complete = false
			}
		}
	}
	if !complete {
		s.writeRaw(conn, "HTTP/1.1 400 Bad Request\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return
	}
	var matched *HttpResponseRule
	for i := range s.config.HTTPResponses {
		if s.config.HTTPResponses[i].Matches(method, target) {
			matched = &s.config.HTTPResponses[i]
			break
		}
	}
	var url string
	if _, ok := stripHTTPScheme(target); ok {
		url = target
	} else {
		host, _ := header("host")
		url = "http://" + host + target
	}
	url = strings.ReplaceAll(url, fmt.Sprintf("127.0.0.1:%d", localPort), "sink")
	url = strings.ReplaceAll(url, fmt.Sprintf("localhost:%d", localPort), "sink")
	var event strings.Builder
	fmt.Fprintf(&event, "http %s %s\n", method, url)
	if contentType, ok := header("content-type"); ok {
		fmt.Fprintf(&event, "content-type: %s\n", contentType)
	}
	if len(body) > 0 {
		event.WriteString("\n")
		text := bodyText(body)
		event.WriteString(text)
		if !strings.HasSuffix(text, "\n") {
			event.WriteString("\n")
		}
	}
	s.push(event.String())
	if matched != nil {
		s.writeRaw(conn, string(matched.ResponseBytes(method)))
	} else if method == "HEAD" {
		s.writeRaw(conn, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nConnection: close\r\n\r\n")
	} else {
		s.writeRaw(conn, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}")
	}
}

func (s *Sinks) writeRaw(conn net.Conn, text string) {
	_ = conn.SetWriteDeadline(time.Now().Add(ioTimeout))
	_, _ = io.WriteString(conn, text)
}

func parseChunkSize(line string) (uint64, bool) {
	if !strings.HasSuffix(line, "\r\n") {
		return 0, false
	}
	line = strings.TrimSuffix(line, "\r\n")
	if semicolon := strings.IndexByte(line, ';'); semicolon >= 0 {
		line = strings.TrimRight(line[:semicolon], " \t")
	}
	if line == "" {
		return 0, false
	}
	for i := 0; i < len(line); i++ {
		b := line[i]
		if !((b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')) {
			return 0, false
		}
	}
	n, err := strconv.ParseUint(line, 16, 64)
	if err != nil || n > uint64(^uint(0)>>1) {
		return 0, false
	}
	return n, true
}

func parseContentLength(text string) (int, bool) {
	if text == "" {
		return 0, false
	}
	for i := 0; i < len(text); i++ {
		if text[i] < '0' || text[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseUint(text, 10, 64)
	if err != nil || n > uint64(^uint(0)>>1) {
		return 0, false
	}
	return int(n), true
}

func bodyText(body []byte) string {
	if utf8.Valid(body) {
		return string(body)
	}
	unit := "bytes"
	if len(body) == 1 {
		unit = "byte"
	}
	return fmt.Sprintf("(%d %s)", len(body), unit)
}
