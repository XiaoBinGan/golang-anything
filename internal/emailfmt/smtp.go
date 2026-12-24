package emailfmt

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxSMTPDataBytes bounds the decoded DATA recorded by an SMTP sink. The
	// limit counts the normalized message bytes, including one trailing newline
	// for each DATA line.
	MaxSMTPDataBytes = 16 * 1024 * 1024

	maxSMTPCommandBytes = 64 * 1024
	smtpSettleTimeout   = 2 * time.Second
	smtpIOTimeout       = 5 * time.Second
)

var (
	// ErrSMTPDataTooLarge reports that dot-unstuffed DATA exceeds
	// MaxSMTPDataBytes before its terminating dot line.
	ErrSMTPDataTooLarge = errors.New("emailfmt: SMTP DATA exceeds maximum size")

	// ErrSMTPDataInvalidUTF8 reports that a DATA line is not valid UTF-8.
	ErrSMTPDataInvalidUTF8 = errors.New("emailfmt: SMTP DATA is not valid UTF-8")
)

// EnvKind constants name the SMTP values that an SMTPConfig can bind to
// caller-chosen environment variables.
const (
	EnvKindSMTPHost = "smtp-host"
	EnvKindSMTPPort = "smtp-port"
	EnvKindSMTPURL  = "smtp-url"
)

// EnvVar is one NAME=value pair exported by an SMTPSink.
type EnvVar struct {
	Name  string
	Value string
}

// SMTPConfig controls how an SMTPSink handles DATA and which extra environment
// variables it exports. A zero Raw value parses DATA with FormatEmail, matching
// the upstream "smtp" effect; Raw records the dot-unstuffed DATA verbatim,
// matching "smtp-raw".
type SMTPConfig struct {
	Raw bool
	// Env maps a caller-chosen variable name to EnvKindSMTPHost,
	// EnvKindSMTPPort, or EnvKindSMTPURL.
	Env map[string]string
}

// SMTPSink is a bounded, loopback-only SMTP test sink. It accepts mail over
// SMTP, records each completed message as a string, and never forwards it.
type SMTPSink struct {
	listener net.Listener
	port     int
	raw      bool
	env      map[string]string

	mu     sync.Mutex
	events []string
	active int
	closed bool
	conns  map[net.Conn]struct{}
	notify chan struct{}

	acceptWG  sync.WaitGroup
	handlerWG sync.WaitGroup
	closeOnce sync.Once
}

// StartSMTPSink starts a sink on an ephemeral loopback port. Call Close when
// the sink is no longer needed.
func StartSMTPSink(config SMTPConfig) (*SMTPSink, error) {
	bindings := make(map[string]string, len(config.Env))
	for name, kind := range config.Env {
		if name == "" {
			return nil, errors.New("emailfmt: SMTP environment variable name is empty")
		}
		switch kind {
		case EnvKindSMTPHost, EnvKindSMTPPort, EnvKindSMTPURL:
			bindings[name] = kind
		default:
			return nil, fmt.Errorf("emailfmt: SMTP environment variable %q has unsupported kind %q", name, kind)
		}
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("emailfmt: starting SMTP sink: %w", err)
	}
	sink := &SMTPSink{
		listener: listener,
		port:     listener.Addr().(*net.TCPAddr).Port,
		raw:      config.Raw,
		env:      bindings,
		conns:    make(map[net.Conn]struct{}),
		notify:   make(chan struct{}, 1),
	}
	sink.acceptWG.Add(1)
	go sink.accept()
	return sink, nil
}

// Port returns the sink's loopback TCP port.
func (s *SMTPSink) Port() int { return s.port }

// URL returns the sink's smtp:// loopback URL.
func (s *SMTPSink) URL() string {
	return "smtp://127.0.0.1:" + strconv.Itoa(s.port)
}

// Env returns the standard SMTP sink variables followed by configured bindings
// in variable-name order.
func (s *SMTPSink) Env() []EnvVar {
	out := make([]EnvVar, 0, 3+len(s.env))
	out = append(out,
		EnvVar{Name: "SMTP_HOST", Value: "127.0.0.1"},
		EnvVar{Name: "SMTP_PORT", Value: strconv.Itoa(s.port)},
		EnvVar{Name: "RUST_ANYTHING_SMTP_SINK", Value: s.URL()},
	)

	names := make([]string, 0, len(s.env))
	for name := range s.env {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		var value string
		switch s.env[name] {
		case EnvKindSMTPHost:
			value = "127.0.0.1"
		case EnvKindSMTPPort:
			value = strconv.Itoa(s.port)
		case EnvKindSMTPURL:
			value = s.URL()
		}
		out = append(out, EnvVar{Name: name, Value: value})
	}
	return out
}

// Drain waits up to two seconds for active SMTP sessions to finish, then
// returns every recorded message and empties the sink's event buffer.
func (s *SMTPSink) Drain() []string {
	deadline := time.Now().Add(smtpSettleTimeout)
	for {
		s.mu.Lock()
		if s.active == 0 {
			events := s.events
			s.events = nil
			s.mu.Unlock()
			return events
		}
		s.mu.Unlock()

		left := time.Until(deadline)
		if left <= 0 {
			break
		}
		timer := time.NewTimer(left)
		select {
		case <-s.notify:
			timer.Stop()
		case <-timer.C:
		}
	}

	s.mu.Lock()
	events := s.events
	s.events = nil
	s.mu.Unlock()
	return events
}

// Close stops accepting sessions, closes active connections, and waits for all
// handlers to exit. It is safe to call more than once.
func (s *SMTPSink) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()

		_ = s.listener.Close()
		s.mu.Lock()
		for conn := range s.conns {
			_ = conn.Close()
		}
		s.mu.Unlock()

		// No handler can be added after the accept loop exits.
		s.acceptWG.Wait()
		s.handlerWG.Wait()
	})
	return nil
}

func (s *SMTPSink) accept() {
	defer s.acceptWG.Done()
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if ne, ok := err.(net.Error); ok && ne.Temporary() {
				time.Sleep(5 * time.Millisecond)
				continue
			}
			return
		}

		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = conn.Close()
			return
		}
		s.conns[conn] = struct{}{}
		s.active++
		s.handlerWG.Add(1)
		s.mu.Unlock()

		go s.serve(conn)
	}
}

func (s *SMTPSink) serve(conn net.Conn) {
	defer func() {
		_ = conn.Close()
		s.mu.Lock()
		delete(s.conns, conn)
		s.active--
		s.mu.Unlock()
		select {
		case s.notify <- struct{}{}:
		default:
		}
		s.handlerWG.Done()
	}()

	reader := bufio.NewReader(&smtpTimeoutReader{conn: conn, timeout: smtpIOTimeout})
	say := func(line string) bool {
		if err := conn.SetWriteDeadline(time.Now().Add(smtpIOTimeout)); err != nil {
			return false
		}
		_, err := io.WriteString(conn, line+"\r\n")
		return err == nil
	}
	if !say("220 rust-anything ESMTP") {
		return
	}

	var from string
	var to []string
	for {
		raw, ended, err := readSMTPLineUpTo(reader, maxSMTPCommandBytes)
		if err != nil {
			return
		}
		if len(raw) == 0 && !ended {
			return
		}
		if len(raw) == maxSMTPCommandBytes && !ended {
			_ = say("500 5.5.2 Command line too long")
			return
		}
		if !utf8.Valid(raw) {
			return
		}

		cmd := strings.TrimRightFunc(string(raw), unicode.IsSpace)
		verb, arguments := splitSMTPCommand(cmd)
		switch verb {
		case "EHLO":
			if arguments == "" {
				if !say("501 5.5.2 Syntax: EHLO or HELO hostname") {
					return
				}
				continue
			}
			if !say("250-rust-anything") || !say("250 AUTH PLAIN LOGIN") {
				return
			}
		case "HELO":
			if arguments == "" {
				if !say("501 5.5.2 Syntax: EHLO or HELO hostname") {
					return
				}
				continue
			}
			if !say("250 rust-anything") {
				return
			}
		case "MAIL":
			if !hasSMTPPrefix(arguments, "FROM:") {
				if !say("501 5.5.2 Syntax error in parameters or arguments") {
					return
				}
				continue
			}
			from = strings.TrimSpace(arguments[len("FROM:"):])
			if from == "" {
				if !say("501 5.5.2 Syntax error in parameters or arguments") {
					return
				}
				continue
			}
			if !say("250 OK") {
				return
			}
		case "RCPT":
			if !hasSMTPPrefix(arguments, "TO:") {
				if !say("501 5.5.2 Syntax error in parameters or arguments") {
					return
				}
				continue
			}
			recipient := strings.TrimSpace(arguments[len("TO:"):])
			if recipient == "" {
				if !say("501 5.5.2 Syntax error in parameters or arguments") {
					return
				}
				continue
			}
			to = append(to, recipient)
			if !say("250 OK") {
				return
			}
		case "DATA":
			if arguments != "" {
				if !say("501 5.5.2 DATA does not take arguments") {
					return
				}
				continue
			}
			if !say("354 End data with <CR><LF>.<CR><LF>") {
				return
			}
			data, complete, err := ReadSMTPData(reader)
			if err != nil {
				if errors.Is(err, ErrSMTPDataTooLarge) {
					_ = say("552 Message size exceeds fixed maximum message size")
				}
				return
			}
			if !complete {
				return
			}
			body := data
			if !s.raw {
				body = FormatEmail(data)
			}
			s.emit(fmt.Sprintf("smtp from %s to %s\n%s", from, strings.Join(to, ", "), body))
			from = ""
			to = nil
			if !say("250 OK queued") {
				return
			}
		case "AUTH":
			if arguments == "" {
				if !say("501 5.5.2 AUTH requires a mechanism") {
					return
				}
				continue
			}
			if !say("235 Authentication succeeded") {
				return
			}
		case "RSET":
			if arguments != "" {
				if !say("501 5.5.2 RSET does not take arguments") {
					return
				}
				continue
			}
			from = ""
			to = nil
			if !say("250 OK") {
				return
			}
		case "QUIT":
			if arguments != "" {
				if !say("501 5.5.2 QUIT does not take arguments") {
					return
				}
				continue
			}
			_ = say("221 Bye")
			return
		case "STARTTLS":
			if arguments != "" {
				if !say("501 5.5.2 STARTTLS does not take arguments") {
					return
				}
				continue
			}
			if !say("454 4.7.0 TLS not available") {
				return
			}
		default:
			if !say("500 5.5.1 Command unrecognized") {
				return
			}
		}
	}
}

func (s *SMTPSink) emit(event string) {
	s.mu.Lock()
	s.events = append(s.events, event)
	s.mu.Unlock()
}

type smtpTimeoutReader struct {
	conn    net.Conn
	timeout time.Duration
}

func (r *smtpTimeoutReader) Read(p []byte) (int, error) {
	if err := r.conn.SetReadDeadline(time.Now().Add(r.timeout)); err != nil {
		return 0, err
	}
	return r.conn.Read(p)
}

func splitSMTPCommand(cmd string) (verb, arguments string) {
	verb, arguments, ok := strings.Cut(cmd, " ")
	if !ok {
		return asciiUpper(cmd), ""
	}
	return asciiUpper(verb), strings.TrimSpace(arguments)
}

func hasSMTPPrefix(s, prefix string) bool {
	return len(s) >= len(prefix) && asciiEqualFold(s[:len(prefix)], prefix)
}

func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		if asciiUpperByte(a[i]) != asciiUpperByte(b[i]) {
			return false
		}
	}
	return true
}

func asciiUpper(s string) string {
	var out strings.Builder
	out.Grow(len(s))
	for i := 0; i < len(s); i++ {
		out.WriteByte(asciiUpperByte(s[i]))
	}
	return out.String()
}

func asciiUpperByte(b byte) byte {
	if b >= 'a' && b <= 'z' {
		return b - ('a' - 'A')
	}
	return b
}

// readSMTPLineUpTo consumes at most limit bytes from br, stopping after a
// newline or when the limit is reached. Any read-ahead remains buffered in br.
func readSMTPLineUpTo(br *bufio.Reader, limit int) (line []byte, ended bool, err error) {
	capacity := limit
	if capacity > 4096 {
		capacity = 4096
	}
	line = make([]byte, 0, capacity)
	for len(line) < limit {
		if br.Buffered() == 0 {
			if _, err := br.Peek(1); err != nil {
				if errors.Is(err, io.EOF) {
					return line, false, nil
				}
				return nil, false, err
			}
		}
		buffered := br.Buffered()
		if room := limit - len(line); buffered > room {
			buffered = room
		}
		chunk, err := br.Peek(buffered)
		if err != nil {
			return nil, false, err
		}
		take := buffered
		newline := false
		if i := bytes.IndexByte(chunk, '\n'); i >= 0 {
			take = i + 1
			newline = true
		}
		line = append(line, chunk[:take]...)
		if _, err := br.Discard(take); err != nil {
			return nil, false, err
		}
		if newline {
			return line, true, nil
		}
	}
	return line, false, nil
}

// ReadSMTPData reads one SMTP DATA body from br, removing one leading dot from
// dot-stuffed lines. It returns the normalized body, whether the terminating
// dot line was present, and an error for oversized or invalid input. The body
// is bounded by MaxSMTPDataBytes; reads for a line are bounded by the remaining
// allowance plus four bytes for dot-stuffing and its line ending.
func ReadSMTPData(br *bufio.Reader) (data string, complete bool, err error) {
	if br == nil {
		return "", false, errors.New("emailfmt: nil SMTP DATA reader")
	}

	var out strings.Builder
	for {
		remaining := MaxSMTPDataBytes - out.Len()
		line, ended, err := readSMTPLineUpTo(br, remaining+4)
		if err != nil {
			return "", false, err
		}
		if len(line) == 0 && !ended {
			return "", false, nil
		}
		if len(line) > remaining+3 {
			return "", false, ErrSMTPDataTooLarge
		}
		if !utf8.Valid(line) {
			return "", false, ErrSMTPDataInvalidUTF8
		}

		text := string(bytes.TrimRight(line, "\r\n"))
		if text == "." {
			return out.String(), true, nil
		}
		if strings.HasPrefix(text, "..") {
			text = text[1:]
		}
		if len(text)+1 > remaining {
			return "", false, ErrSMTPDataTooLarge
		}
		out.WriteString(text)
		out.WriteByte('\n')
	}
}
