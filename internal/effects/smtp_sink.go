package effects

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/XiaoBinGan/golang-anything/internal/emailfmt"
)

// Bounds for one SMTP connection. They keep the port from buffering an
// unbounded command, envelope or DATA payload while retaining generous room
// for ordinary mail fixtures.
const (
	MaxSMTPData       = MaxBody
	MaxSMTPLine       = MaxHead
	MaxSMTPRecipients = 1000
	MaxSMTPEnvelope   = 1 << 20
)

// errorString keeps these errors static values; the effects package gains no init task.
type errorString string

func (e errorString) Error() string { return string(e) }

var (
	errSMTPLineTooLong error = errorString("effects: SMTP line too long")
	errSMTPDataTooLong error = errorString("effects: SMTP DATA too long")
)

type smtpSink struct {
	port       uint16
	listener   net.Listener
	stop       chan struct{}
	acceptDone chan struct{}
	wg         sync.WaitGroup
}

func (s *Sinks) acceptSMTP(sink *smtpSink) {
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
			s.serveSMTP(conn, s.config.SMTPParts)
		}()
	}
}

// readSMTPLine reads one line, retaining the terminator as Rust's read_line
// does. A final line without a terminator is accepted at EOF. Bytes are never
// accumulated past limit, and invalid UTF-8 is rejected as upstream BufRead is.
func readSMTPLine(reader *bufio.Reader, limit int) (string, error) {
	var out []byte
	for {
		fragment, err := reader.ReadSlice('\n')
		if len(out)+len(fragment) > limit {
			return "", errSMTPLineTooLong
		}
		out = append(out, fragment...)
		if err == nil {
			break
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			if len(out) == 0 {
				return "", io.EOF
			}
			break
		}
		return "", err
	}
	if !utf8.Valid(out) {
		return "", errors.New("effects: SMTP line is not UTF-8")
	}
	return string(out), nil
}

// readSMTPData reads through the lone-dot terminator and returns the
// un-stuffed message. Leading doubled dots lose exactly one dot; a single
// leading dot on any other line is data. Every retained line ends in LF.
func readSMTPData(reader *bufio.Reader) (string, error) {
	var data strings.Builder
	for {
		line, err := readSMTPLine(reader, MaxSMTPLine)
		if err != nil {
			if errors.Is(err, errSMTPLineTooLong) {
				return "", errSMTPDataTooLong
			}
			return "", err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "." {
			return data.String(), nil
		}
		if strings.HasPrefix(line, "..") {
			line = line[1:]
		}
		if data.Len()+len(line)+1 > MaxSMTPData {
			return "", errSMTPDataTooLong
		}
		data.WriteString(line)
		data.WriteByte('\n')
	}
}

// rustTrimEnd matches str::trim_end's Unicode whitespace handling for SMTP
// command lines.
func rustTrimEnd(text string) string { return strings.TrimRightFunc(text, unicode.IsSpace) }

// asciiUpper matches str::to_ascii_uppercase, including for non-ASCII bytes.
func asciiUpper(text string) string {
	upper := []byte(text)
	for i, b := range upper {
		if b >= 'a' && b <= 'z' {
			upper[i] = b - ('a' - 'A')
		}
	}
	return string(upper)
}

func saySMTP(conn net.Conn, line string) bool {
	_ = conn.SetWriteDeadline(time.Now().Add(ioTimeout))
	_, err := io.WriteString(conn, line+"\r\n")
	return err == nil
}

// serveSMTP ports upstream serve_smtp_mode. parsed selects the decoded MIME
// view (smtp) instead of raw DATA (smtp-raw). Bounds are enforced before a
// line or message is retained; a rejected DATA message records no event.
func (s *Sinks) serveSMTP(conn net.Conn, parsed bool) {
	conn = timedConn{conn}
	reader := bufio.NewReader(conn)
	if !saySMTP(conn, "220 rust-anything ESMTP") {
		return
	}
	from := ""
	var to []string
	envelopeBytes := 0
	for {
		line, err := readSMTPLine(reader, MaxSMTPLine)
		if err != nil {
			if errors.Is(err, errSMTPLineTooLong) {
				_ = saySMTP(conn, "500 Line too long")
			}
			return
		}
		cmd := rustTrimEnd(line)
		upper := asciiUpper(cmd)
		ok := true
		switch {
		case strings.HasPrefix(upper, "EHLO"):
			ok = saySMTP(conn, "250-rust-anything") && saySMTP(conn, "250 AUTH PLAIN LOGIN")
		case strings.HasPrefix(upper, "HELO"):
			ok = saySMTP(conn, "250 rust-anything")
		case strings.HasPrefix(upper, "MAIL FROM:"):
			from = strings.TrimSpace(cmd[10:])
			ok = saySMTP(conn, "250 OK")
		case strings.HasPrefix(upper, "RCPT TO:"):
			recipient := strings.TrimSpace(cmd[8:])
			if len(to) >= MaxSMTPRecipients || envelopeBytes+len(recipient)+1 > MaxSMTPEnvelope {
				ok = saySMTP(conn, "452 Too many recipients")
			} else {
				to = append(to, recipient)
				envelopeBytes += len(recipient) + 1
				ok = saySMTP(conn, "250 OK")
			}
		case upper == "DATA":
			if !saySMTP(conn, "354 End data with <CR><LF>.<CR><LF>") {
				return
			}
			data, err := readSMTPData(reader)
			if err != nil {
				if errors.Is(err, errSMTPDataTooLong) {
					_ = saySMTP(conn, "552 Message size exceeds fixed maximum message size")
				}
				return
			}
			body := data
			if parsed {
				body = emailfmt.FormatEmail(data)
			}
			s.push(fmt.Sprintf("smtp from %s to %s\n%s", from, strings.Join(to, ", "), body))
			from = ""
			to = nil
			envelopeBytes = 0
			ok = saySMTP(conn, "250 OK queued")
		case strings.HasPrefix(upper, "AUTH"):
			ok = saySMTP(conn, "235 Authentication succeeded")
		case upper == "RSET":
			from = ""
			to = nil
			envelopeBytes = 0
			ok = saySMTP(conn, "250 OK")
		case upper == "QUIT":
			_ = saySMTP(conn, "221 Bye")
			return
		case strings.HasPrefix(upper, "STARTTLS"):
			ok = saySMTP(conn, "454 TLS not available")
		default:
			ok = saySMTP(conn, "250 OK")
		}
		if !ok {
			return
		}
	}
}
