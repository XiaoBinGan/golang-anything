package emailfmt

import (
	"bufio"
	"errors"
	"io"
	"net"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func startTestSMTPSink(t *testing.T, config SMTPConfig) *SMTPSink {
	t.Helper()
	sink, err := StartSMTPSink(config)
	if err != nil {
		t.Fatalf("StartSMTPSink: %v", err)
	}
	t.Cleanup(func() {
		if err := sink.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return sink
}

func dialTestSMTPSink(t *testing.T, sink *SMTPSink) (net.Conn, *bufio.Reader) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(sink.Port()), 2*time.Second)
	if err != nil {
		t.Fatalf("dial SMTP sink: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatalf("set connection deadline: %v", err)
	}
	return conn, bufio.NewReader(conn)
}

func readTestSMTPLine(t *testing.T, reader *bufio.Reader) string {
	t.Helper()
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("read SMTP response: %v", err)
	}
	return strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
}

func expectTestSMTPLine(t *testing.T, reader *bufio.Reader, want string) {
	t.Helper()
	if got := readTestSMTPLine(t, reader); got != want {
		t.Fatalf("SMTP response = %q, want %q", got, want)
	}
}

func sendTestSMTPCommand(t *testing.T, conn net.Conn, reader *bufio.Reader, command, want string) {
	t.Helper()
	if _, err := io.WriteString(conn, command+"\r\n"); err != nil {
		t.Fatalf("write %q: %v", command, err)
	}
	expectTestSMTPLine(t, reader, want)
}

func TestSMTPSinkParsesMessagesAndDrains(t *testing.T) {
	sink := startTestSMTPSink(t, SMTPConfig{})
	conn, reader := dialTestSMTPSink(t, sink)
	expectTestSMTPLine(t, reader, "220 rust-anything ESMTP")

	if _, err := io.WriteString(conn, "EHLO me\r\n"); err != nil {
		t.Fatalf("write EHLO: %v", err)
	}
	expectTestSMTPLine(t, reader, "250-rust-anything")
	expectTestSMTPLine(t, reader, "250 AUTH PLAIN LOGIN")

	sendTestSMTPCommand(t, conn, reader, "MAIL FROM:<a@x.test>", "250 OK")
	sendTestSMTPCommand(t, conn, reader, "RCPT TO:<b@y.test>", "250 OK")
	sendTestSMTPCommand(t, conn, reader, "RCPT TO:<c@y.test>", "250 OK")
	sendTestSMTPCommand(t, conn, reader, "DATA", "354 End data with <CR><LF>.<CR><LF>")
	if _, err := io.WriteString(conn, "Subject: hi\r\n\r\n..dot\r\n.\r\n"); err != nil {
		t.Fatalf("write DATA: %v", err)
	}
	expectTestSMTPLine(t, reader, "250 OK queued")
	sendTestSMTPCommand(t, conn, reader, "QUIT", "221 Bye")

	events := sink.Drain()
	want := "smtp from <a@x.test> to <b@y.test>, <c@y.test>\nSubject: hi\npart text/plain\n.dot\n"
	if !reflect.DeepEqual(events, []string{want}) {
		t.Fatalf("Drain() = %#v, want [%q]", events, want)
	}
	if events := sink.Drain(); len(events) != 0 {
		t.Fatalf("second Drain() = %#v, want empty", events)
	}
}

func TestSMTPSinkRawModePreservesData(t *testing.T) {
	sink := startTestSMTPSink(t, SMTPConfig{Raw: true})
	conn, reader := dialTestSMTPSink(t, sink)
	expectTestSMTPLine(t, reader, "220 rust-anything ESMTP")

	sendTestSMTPCommand(t, conn, reader, "MAIL FROM:<a@x.test>", "250 OK")
	sendTestSMTPCommand(t, conn, reader, "RCPT TO:<b@y.test>", "250 OK")
	sendTestSMTPCommand(t, conn, reader, "DATA", "354 End data with <CR><LF>.<CR><LF>")
	if _, err := io.WriteString(conn, "X-Custom: keep\r\nSubject: hi\r\n\r\n..dot\r\n.\r\n"); err != nil {
		t.Fatalf("write DATA: %v", err)
	}
	expectTestSMTPLine(t, reader, "250 OK queued")
	sendTestSMTPCommand(t, conn, reader, "QUIT", "221 Bye")

	events := sink.Drain()
	want := "smtp from <a@x.test> to <b@y.test>\nX-Custom: keep\nSubject: hi\n\n.dot\n"
	if !reflect.DeepEqual(events, []string{want}) {
		t.Fatalf("Drain() = %#v, want [%q]", events, want)
	}
}

func TestSMTPSinkEnv(t *testing.T) {
	sink := startTestSMTPSink(t, SMTPConfig{Env: map[string]string{
		"MAIL_URL": EnvKindSMTPURL,
		"HOOK":     EnvKindSMTPHost,
		"PORT":     EnvKindSMTPPort,
	}})
	port := strconv.Itoa(sink.Port())
	url := "smtp://127.0.0.1:" + port
	want := []EnvVar{
		{Name: "SMTP_HOST", Value: "127.0.0.1"},
		{Name: "SMTP_PORT", Value: port},
		{Name: "RUST_ANYTHING_SMTP_SINK", Value: url},
		{Name: "HOOK", Value: "127.0.0.1"},
		{Name: "MAIL_URL", Value: url},
		{Name: "PORT", Value: port},
	}
	if got := sink.Env(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Env() = %#v, want %#v", got, want)
	}
	if got := sink.URL(); got != url {
		t.Fatalf("URL() = %q, want %q", got, url)
	}
}

func TestSMTPSinkRejectsInvalidEnvBindings(t *testing.T) {
	for _, config := range []SMTPConfig{
		{Env: map[string]string{"MAIL": "http-url"}},
		{Env: map[string]string{"": EnvKindSMTPPort}},
	} {
		sink, err := StartSMTPSink(config)
		if err == nil {
			_ = sink.Close()
			t.Fatalf("StartSMTPSink(%#v) succeeded, want error", config)
		}
	}
}

func TestSMTPSinkValidatesCommands(t *testing.T) {
	sink := startTestSMTPSink(t, SMTPConfig{})
	tests := map[string]string{
		"EHLO-invalid":    "500 5.5.1 Command unrecognized",
		"HELOinvalid":     "500 5.5.1 Command unrecognized",
		"AUTHENTICATE":    "500 5.5.1 Command unrecognized",
		"STARTTLS-now":    "500 5.5.1 Command unrecognized",
		"NOOP":            "500 5.5.1 Command unrecognized",
		"EHLO":            "501 5.5.2 Syntax: EHLO or HELO hostname",
		"HELO":            "501 5.5.2 Syntax: EHLO or HELO hostname",
		"MAIL":            "501 5.5.2 Syntax error in parameters or arguments",
		"MAIL FROM:":      "501 5.5.2 Syntax error in parameters or arguments",
		"RCPT":            "501 5.5.2 Syntax error in parameters or arguments",
		"RCPT TO:":        "501 5.5.2 Syntax error in parameters or arguments",
		"DATA x":          "501 5.5.2 DATA does not take arguments",
		"AUTH":            "501 5.5.2 AUTH requires a mechanism",
		"RSET x":          "501 5.5.2 RSET does not take arguments",
		"QUIT x":          "501 5.5.2 QUIT does not take arguments",
		"STARTTLS x":      "501 5.5.2 STARTTLS does not take arguments",
		"HELO me":         "250 rust-anything",
		"AUTH PLAIN":      "235 Authentication succeeded",
		"STARTTLS":        "454 4.7.0 TLS not available",
		"RSET":            "250 OK",
		"MAIL from:<a@x>": "250 OK",
		"RCPT to:<b@y>":   "250 OK",
	}
	for command, want := range tests {
		t.Run(command, func(t *testing.T) {
			conn, reader := dialTestSMTPSink(t, sink)
			expectTestSMTPLine(t, reader, "220 rust-anything ESMTP")
			sendTestSMTPCommand(t, conn, reader, command, want)
		})
	}
}

func TestSMTPSinkRejectsOversizedCommands(t *testing.T) {
	sink := startTestSMTPSink(t, SMTPConfig{})
	conn, reader := dialTestSMTPSink(t, sink)
	expectTestSMTPLine(t, reader, "220 rust-anything ESMTP")

	if _, err := io.WriteString(conn, strings.Repeat("X", maxSMTPCommandBytes+16)); err != nil {
		t.Fatalf("write oversized command: %v", err)
	}
	expectTestSMTPLine(t, reader, "500 5.5.2 Command line too long")
	if events := sink.Drain(); len(events) != 0 {
		t.Fatalf("Drain() = %#v, want empty", events)
	}
}

func TestSMTPSinkClearsEnvelopeAfterDataAndRSET(t *testing.T) {
	sink := startTestSMTPSink(t, SMTPConfig{Raw: true})
	conn, reader := dialTestSMTPSink(t, sink)
	expectTestSMTPLine(t, reader, "220 rust-anything ESMTP")

	sendTestSMTPCommand(t, conn, reader, "MAIL FROM:<a@x.test>", "250 OK")
	sendTestSMTPCommand(t, conn, reader, "RCPT TO:<b@y.test>", "250 OK")
	sendTestSMTPCommand(t, conn, reader, "RSET", "250 OK")
	sendTestSMTPCommand(t, conn, reader, "DATA", "354 End data with <CR><LF>.<CR><LF>")
	if _, err := io.WriteString(conn, "body\r\n.\r\n"); err != nil {
		t.Fatalf("write first DATA: %v", err)
	}
	expectTestSMTPLine(t, reader, "250 OK queued")

	sendTestSMTPCommand(t, conn, reader, "MAIL FROM:<c@x.test>", "250 OK")
	sendTestSMTPCommand(t, conn, reader, "RCPT TO:<d@y.test>", "250 OK")
	sendTestSMTPCommand(t, conn, reader, "DATA", "354 End data with <CR><LF>.<CR><LF>")
	if _, err := io.WriteString(conn, "second\r\n.\r\n"); err != nil {
		t.Fatalf("write second DATA: %v", err)
	}
	expectTestSMTPLine(t, reader, "250 OK queued")

	sendTestSMTPCommand(t, conn, reader, "DATA", "354 End data with <CR><LF>.<CR><LF>")
	if _, err := io.WriteString(conn, ".\r\n"); err != nil {
		t.Fatalf("write empty DATA: %v", err)
	}
	expectTestSMTPLine(t, reader, "250 OK queued")
	sendTestSMTPCommand(t, conn, reader, "QUIT", "221 Bye")

	want := []string{
		"smtp from  to \nbody\n",
		"smtp from <c@x.test> to <d@y.test>\nsecond\n",
		"smtp from  to \n",
	}
	if got := sink.Drain(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Drain() = %#v, want %#v", got, want)
	}
}

func TestReadSMTPDataDotUnstuffing(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "two lines", in: "a\r\nb\r\n.\r\n", want: "a\nb\n"},
		{name: "stuffed dots", in: "..dot\r\n...\r\n.one\r\n.\r\n", want: ".dot\n..\n.one\n"},
		{name: "empty line", in: "\r\n.\r\n", want: "\n"},
		{name: "strips trailing CRs", in: "trail\r\r\n.\r\n", want: "trail\n"},
		{name: "empty body", in: ".\r\n", want: ""},
		{name: "stuffed lone dot", in: "..\r\n.\r\n", want: ".\n"},
		{name: "lf line endings", in: "a\n.\n", want: "a\n"},
		{name: "dot terminator at EOF", in: ".", want: ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, complete, err := ReadSMTPData(bufio.NewReader(strings.NewReader(test.in)))
			if err != nil {
				t.Fatalf("ReadSMTPData: %v", err)
			}
			if !complete || got != test.want {
				t.Fatalf("ReadSMTPData() = %q, %v; want %q, true", got, complete, test.want)
			}
		})
	}
}

func TestReadSMTPDataKeepsFollowingCommandsBuffered(t *testing.T) {
	reader := bufio.NewReader(strings.NewReader("a\r\n.\r\nQUIT\r\n"))
	got, complete, err := ReadSMTPData(reader)
	if err != nil || !complete || got != "a\n" {
		t.Fatalf("ReadSMTPData() = %q, %v, %v; want %q, true, nil", got, complete, err, "a\n")
	}
	next, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("read buffered command: %v", err)
	}
	if next != "QUIT\r\n" {
		t.Fatalf("buffered command = %q, want QUIT\\r\\n", next)
	}
}

func TestReadSMTPDataReportsIncompleteAndInvalidInput(t *testing.T) {
	for _, input := range []string{"", "a\r\n", "a"} {
		_, complete, err := ReadSMTPData(bufio.NewReader(strings.NewReader(input)))
		if err != nil {
			t.Fatalf("ReadSMTPData(%q): %v", input, err)
		}
		if complete {
			t.Fatalf("ReadSMTPData(%q) reported a complete message", input)
		}
	}

	input := string([]byte{0xff}) + "\r\n.\r\n"
	_, complete, err := ReadSMTPData(bufio.NewReader(strings.NewReader(input)))
	if complete || !errors.Is(err, ErrSMTPDataInvalidUTF8) {
		t.Fatalf("invalid UTF-8: complete=%v err=%v, want false and ErrSMTPDataInvalidUTF8", complete, err)
	}
}

type countingReader struct {
	reader io.Reader
	read   int
}

func (r *countingReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	r.read += n
	return n, err
}

func TestReadSMTPDataBound(t *testing.T) {
	t.Run("accepts limit", func(t *testing.T) {
		input := strings.Repeat("a", MaxSMTPDataBytes-1) + "\r\n.\r\n"
		data, complete, err := ReadSMTPData(bufio.NewReaderSize(strings.NewReader(input), 32))
		if err != nil {
			t.Fatalf("ReadSMTPData: %v", err)
		}
		if !complete || len(data) != MaxSMTPDataBytes {
			t.Fatalf("ReadSMTPData() length=%d complete=%v, want %d and true", len(data), complete, MaxSMTPDataBytes)
		}
	})

	t.Run("rejects and bounds oversized line", func(t *testing.T) {
		source := &countingReader{reader: strings.NewReader(strings.Repeat("a", MaxSMTPDataBytes+64) + "\r\n.\r\n")}
		reader := bufio.NewReaderSize(source, 32)
		_, complete, err := ReadSMTPData(reader)
		if complete || !errors.Is(err, ErrSMTPDataTooLarge) {
			t.Fatalf("ReadSMTPData(): complete=%v err=%v, want false and ErrSMTPDataTooLarge", complete, err)
		}
		if limit := MaxSMTPDataBytes + 4 + 32; source.read > limit {
			t.Fatalf("reader consumed %d bytes, want at most %d", source.read, limit)
		}
	})

	t.Run("classifies split UTF-8 at limit as too large", func(t *testing.T) {
		input := strings.Repeat("a", MaxSMTPDataBytes+2) + "é\r\n.\r\n"
		source := &countingReader{reader: strings.NewReader(input)}
		reader := bufio.NewReaderSize(source, 32)
		_, complete, err := ReadSMTPData(reader)
		if complete || !errors.Is(err, ErrSMTPDataTooLarge) {
			t.Fatalf("ReadSMTPData(): complete=%v err=%v, want false and ErrSMTPDataTooLarge", complete, err)
		}
		if limit := MaxSMTPDataBytes + 4 + 32; source.read > limit {
			t.Fatalf("reader consumed %d bytes, want at most %d", source.read, limit)
		}
	})
}

func TestSMTPSinkRejectsOversizeDataWithoutRecording(t *testing.T) {
	sink := startTestSMTPSink(t, SMTPConfig{})
	conn, reader := dialTestSMTPSink(t, sink)
	expectTestSMTPLine(t, reader, "220 rust-anything ESMTP")

	sendTestSMTPCommand(t, conn, reader, "MAIL FROM:<a@x.test>", "250 OK")
	sendTestSMTPCommand(t, conn, reader, "RCPT TO:<b@y.test>", "250 OK")
	sendTestSMTPCommand(t, conn, reader, "DATA", "354 End data with <CR><LF>.<CR><LF>")
	// The terminating dot never fits because the line adds MaxSMTPDataBytes+1
	// normalized bytes.
	_, _ = io.WriteString(conn, strings.Repeat("a", MaxSMTPDataBytes)+"\r\n.\r\n")
	expectTestSMTPLine(t, reader, "552 Message size exceeds fixed maximum message size")
	if events := sink.Drain(); len(events) != 0 {
		t.Fatalf("Drain() = %#v, want empty", events)
	}
}

func TestSMTPSinkCloseIsIdempotent(t *testing.T) {
	sink, err := StartSMTPSink(SMTPConfig{})
	if err != nil {
		t.Fatalf("StartSMTPSink: %v", err)
	}
	if err := sink.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := sink.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if events := sink.Drain(); len(events) != 0 {
		t.Fatalf("Drain after Close = %#v, want empty", events)
	}
}
