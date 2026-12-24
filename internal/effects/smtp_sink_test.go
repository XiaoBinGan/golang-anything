package effects

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func startSMTP(t *testing.T, config *EffectsConfig) (*Sinks, uint16) {
	t.Helper()
	sinks, err := Start(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sinks.Close)
	port := sinks.SMTPPort()
	if port == 0 {
		t.Fatal("SMTP sink has no port")
	}
	return sinks, port
}

func responseLines(reply string) []string {
	reply = strings.TrimSuffix(reply, "\r\n")
	if reply == "" {
		return nil
	}
	return strings.Split(reply, "\r\n")
}

func TestSMTPReadIdleTimeoutResetsWhileCommandMakesProgress(t *testing.T) {
	previous := ioTimeout
	ioTimeout = 120 * time.Millisecond
	t.Cleanup(func() { ioTimeout = previous })
	_, port := startSMTP(t, &EffectsConfig{SMTP: true})
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	reader := bufio.NewReader(conn)
	if greeting, err := reader.ReadString('\n'); err != nil || !strings.HasPrefix(greeting, "220 ") {
		t.Fatalf("SMTP greeting = %q, %v", greeting, err)
	}
	command := "EHLO me\r\n"
	for start := 0; start < len(command); {
		end := start + 1
		if start >= 7 {
			end = len(command)
		}
		if _, err := conn.Write([]byte(command[start:end])); err != nil {
			t.Fatalf("slow EHLO write = %v", err)
		}
		start = end
		time.Sleep(35 * time.Millisecond)
	}
	first, err := reader.ReadString('\n')
	if err != nil || !strings.HasPrefix(first, "250-rust-anything") {
		t.Fatalf("SMTP EHLO first line = %q, %v", first, err)
	}
	second, err := reader.ReadString('\n')
	if err != nil || !strings.HasPrefix(second, "250 ") {
		t.Fatalf("SMTP EHLO second line = %q, %v", second, err)
	}
	if _, err := io.WriteString(conn, "QUIT\r\n"); err != nil {
		t.Fatal(err)
	}
	if bye, err := reader.ReadString('\n'); err != nil || !strings.HasPrefix(bye, "221 Bye") {
		t.Fatalf("SMTP QUIT reply = %q, %v", bye, err)
	}
}

func TestSMTPSinkRecordsParsedParts(t *testing.T) {
	config, err := FromArgs([]string{"smtp"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	sinks, port := startSMTP(t, config)
	if sinks.Port() != 0 {
		t.Fatalf("SMTP-only config has HTTP port %d", sinks.Port())
	}
	reply := sendRaw(t, port, "EHLO me\r\nMAIL FROM:<a@x.test>\r\nRCPT TO:<b@y.test>\r\nDATA\r\nSubject: hi\r\n\r\n..dot\r\n.\r\nQUIT\r\n")
	wantReply := []string{
		"220 rust-anything ESMTP",
		"250-rust-anything", "250 AUTH PLAIN LOGIN",
		"250 OK", "250 OK",
		"354 End data with <CR><LF>.<CR><LF>",
		"250 OK queued", "221 Bye",
	}
	if got := responseLines(reply); fmt.Sprint(got) != fmt.Sprint(wantReply) {
		t.Fatalf("SMTP replies:\n%q\nwant:\n%q\ngot list:\n%q\nwant list:\n%q", reply, wantReply, got, wantReply)
	}
	const want = "smtp from <a@x.test> to <b@y.test>\nSubject: hi\npart text/plain\n.dot\n"
	if got := sinks.Drain(); got != want {
		t.Fatalf("drained SMTP event = %q, want %q", got, want)
	}
	if got := sinks.Drain(); got != "" {
		t.Fatalf("second drain = %q, want empty", got)
	}
}

func TestSMTPSinkRawRecordsUnparsedData(t *testing.T) {
	config, err := FromArgs([]string{"smtp-raw"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if config.SMTPParts {
		t.Fatal("smtp-raw enabled decoded parts")
	}
	sinks, port := startSMTP(t, config)
	reply := sendRaw(t, port, "EHLO me\r\nMAIL FROM:<a@x.test>\r\nRCPT TO:<b@y.test>\r\nDATA\r\nX-Custom: keep\r\nSubject: hi\r\n\r\n..dot\r\n.\r\nQUIT\r\n")
	if want := "220 rust-anything ESMTP"; !strings.HasPrefix(reply, want+"\r\n") {
		t.Fatalf("greeting missing: %q", reply)
	}
	if !strings.HasSuffix(reply, "250 OK queued\r\n221 Bye\r\n") {
		t.Fatalf("final replies: %q", reply)
	}
	const want = "smtp from <a@x.test> to <b@y.test>\nX-Custom: keep\nSubject: hi\n\n.dot\n"
	if got := sinks.Drain(); got != want {
		t.Fatalf("drained raw SMTP event = %q, want %q", got, want)
	}
}

func TestSavedSMTPConfigWithoutPartsKeepsRecordingRaw(t *testing.T) {
	// Configs saved before smtp_parts existed deserialize as false and must
	// continue to record raw DATA.
	var config EffectsConfig
	if err := json.Unmarshal([]byte(`{"smtp":true}`), &config); err != nil {
		t.Fatal(err)
	}
	if !config.SMTP || config.SMTPParts {
		t.Fatalf("saved config = %#v, want raw SMTP", config)
	}
	sinks, port := startSMTP(t, &config)
	reply := sendRaw(t, port, "HELO saved\r\nMAIL FROM:<sender@x.test>\r\nRCPT TO:<rcpt@y.test>\r\nDATA\r\nX-Keep: raw\r\n\r\nbody\r\n.\r\nQUIT\r\n")
	if !strings.Contains(reply, "250 OK queued\r\n221 Bye\r\n") {
		t.Fatalf("saved raw mode replies: %q", reply)
	}
	const want = "smtp from <sender@x.test> to <rcpt@y.test>\nX-Keep: raw\n\nbody\n"
	if got := sinks.Drain(); got != want {
		t.Fatalf("saved raw event = %q, want %q", got, want)
	}
}

func TestSMTPSinkDotUnstuffingAndRecipients(t *testing.T) {
	config, _ := FromArgs([]string{"smtp-raw"}, nil, nil, nil)
	sinks, port := startSMTP(t, config)
	payload := "MAIL FROM:<first@x.test>\r\n" +
		"RCPT TO:<one@y.test>\r\n" +
		"RCPT TO:<two@y.test>\r\n" +
		// Upstream keeps the recipient list when another MAIL FROM replaces
		// the sender; it is cleared only by DATA completion or RSET.
		"MAIL FROM:<second@x.test>\r\n" +
		"DATA\r\n" +
		"..\r\n" + // becomes "."
		"...\r\n" + // becomes ".."
		".single\r\n" + // stays ".single"
		"..two\r\n" + // becomes ".two"
		"...three\r\n" + // becomes "..three"
		".\r\n" +
		"RSET\r\n" +
		"MAIL FROM:<third@x.test>\r\n" +
		"DATA\r\n" +
		"after reset\r\n" +
		".\r\n" +
		"QUIT\r\n"
	reply := sendRaw(t, port, payload)
	if !strings.Contains(reply, "221 Bye\r\n") || !strings.Contains(reply, "250 OK queued\r\n") {
		t.Fatalf("replies: %q", reply)
	}
	want := "smtp from <second@x.test> to <one@y.test>, <two@y.test>\n.\n..\n.single\n.two\n..three\n" +
		"smtp from <third@x.test> to \nafter reset\n"
	if got := sinks.Drain(); got != want {
		t.Fatalf("events = %q, want %q", got, want)
	}
}

func TestSMTPCommandRepliesAndReset(t *testing.T) {
	config, _ := FromArgs([]string{"smtp"}, nil, nil, nil)
	sinks, port := startSMTP(t, config)
	payload := "EHLO client\r\n" +
		"HELOx client\r\n" +
		"AUTH PLAIN\r\n" +
		"AUTHENTICATE LOGIN\r\n" +
		"STARTTLS\r\n" +
		"noop\r\n" +
		"MAIL FROM:<a@x.test>\r\n" +
		"RCPT TO:<b@y.test>\r\n" +
		"RSET\r\n" +
		"QUIT\r\n"
	reply := sendRaw(t, port, payload)
	want := []string{
		"220 rust-anything ESMTP",
		"250-rust-anything", "250 AUTH PLAIN LOGIN",
		"250 rust-anything",
		"235 Authentication succeeded",
		"235 Authentication succeeded",
		"454 TLS not available",
		"250 OK", "250 OK", "250 OK", "250 OK", "221 Bye",
	}
	if got := responseLines(reply); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("replies = %#v\nwant:\n%#v", got, want)
	}
	if got := sinks.Drain(); got != "" {
		t.Fatalf("reset envelope was recorded: %q", got)
	}
}

func TestSMTPSinkEnvironmentOrderAndValues(t *testing.T) {
	config, err := FromArgs(nil, []string{"PORT=smtp-port", "MAIL=smtp-url", "HOST=smtp-host", "URL=http-url"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	sinks, port := startSMTP(t, config)
	portText := fmt.Sprintf("%d", port)
	want := []EnvVar{
		{"SMTP_HOST", "127.0.0.1"},
		{"SMTP_PORT", portText},
		{"RUST_ANYTHING_SMTP_SINK", "smtp://127.0.0.1:" + portText},
		{"HOST", "127.0.0.1"},
		{"MAIL", "smtp://127.0.0.1:" + portText},
		{"PORT", portText},
	}
	// URL=http-url enabled the HTTP sink as well; it comes before SMTP in Env.
	if sinks.Port() == 0 {
		t.Fatal("http-url did not start the HTTP sink")
	}
	httpURL := fmt.Sprintf("http://127.0.0.1:%d", sinks.Port())
	want = append([]EnvVar{
		{"RUST_ANYTHING_HTTP_SINK", httpURL}, {"HTTP_PROXY", httpURL}, {"http_proxy", httpURL},
		{"HTTPS_PROXY", httpURL}, {"https_proxy", httpURL}, {"ALL_PROXY", httpURL}, {"all_proxy", httpURL},
		{"NO_PROXY", ""}, {"no_proxy", ""},
	}, want...)
	want = append(want, EnvVar{"URL", httpURL})
	got := sinks.Env()
	if len(got) != len(want) {
		t.Fatalf("env = %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("env[%d] = %#v, want %#v", i, got[i], want[i])
		}
	}
}

func TestSMTPReaderDotAtEOFAndInvalidUTF8(t *testing.T) {
	reader := bufio.NewReader(strings.NewReader("..dot\r\n.\r\n"))
	data, err := readSMTPData(reader)
	if err != nil || data != ".dot\n" {
		t.Fatalf("dot at EOF = %q, %v; want .dot newline", data, err)
	}
	reader = bufio.NewReader(strings.NewReader("partial\n"))
	if _, err := readSMTPData(reader); !errors.Is(err, io.EOF) {
		t.Fatalf("unterminated DATA error = %v, want EOF", err)
	}
	reader = bufio.NewReader(strings.NewReader("bad\xff\n.\r\n"))
	if _, err := readSMTPData(reader); err == nil {
		t.Fatal("invalid UTF-8 DATA accepted")
	}
	// A command without a final newline is still a complete line at EOF.
	reader = bufio.NewReader(strings.NewReader("QUIT"))
	line, err := readSMTPLine(reader, MaxSMTPLine)
	if err != nil || line != "QUIT" {
		t.Fatalf("partial final SMTP line = %q, %v", line, err)
	}
}

func TestSMTPReaderBounds(t *testing.T) {
	inside := strings.Repeat("a", MaxSMTPLine-1) + "\n"
	reader := bufio.NewReaderSize(strings.NewReader(inside), 1024)
	line, err := readSMTPLine(reader, MaxSMTPLine)
	if err != nil || len(line) != MaxSMTPLine {
		t.Fatalf("line at bound: len=%d err=%v", len(line), err)
	}
	over := strings.Repeat("a", MaxSMTPLine) + "\n"
	reader = bufio.NewReaderSize(strings.NewReader(over), 1024)
	if _, err := readSMTPLine(reader, MaxSMTPLine); !errors.Is(err, errSMTPLineTooLong) {
		t.Fatalf("oversize line error = %v", err)
	}

	// The DATA body cap counts un-stuffed bytes and newlines, not the
	// transport's CRs. The reader stops as soon as the next line crosses it.
	chunk := strings.Repeat("b", 1023) + "\n"
	var body strings.Builder
	body.Grow(MaxSMTPData + len(chunk) + 4)
	for body.Len()+len(chunk)+1 <= MaxSMTPData {
		body.WriteString(chunk)
	}
	remainder := MaxSMTPData - body.Len() - 1
	body.WriteString(strings.Repeat("c", remainder))
	body.WriteString("\n.\n")
	reader = bufio.NewReaderSize(strings.NewReader(body.String()), 4096)
	data, err := readSMTPData(reader)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != MaxSMTPData || !strings.HasSuffix(data, "\n") {
		t.Fatalf("DATA at bound length = %d, want %d", len(data), MaxSMTPData)
	}

	overData := strings.TrimSuffix(body.String(), ".\n") + "x\n.\n"
	reader = bufio.NewReaderSize(strings.NewReader(overData), 4096)
	if _, err := readSMTPData(reader); !errors.Is(err, errSMTPDataTooLong) {
		t.Fatalf("oversize DATA error = %v", err)
	}
}

func TestSMTPCommandOverBoundClosesWithoutRecording(t *testing.T) {
	config, _ := FromArgs([]string{"smtp"}, nil, nil, nil)
	sinks, port := startSMTP(t, config)
	oversize := "MAIL FROM:<" + strings.Repeat("a", MaxSMTPLine) + ">\r\n"
	reply := sendRaw(t, port, oversize)
	if !strings.Contains(reply, "500 Line too long\r\n") {
		t.Fatalf("oversize command reply = %q", reply)
	}
	if got := sinks.Drain(); got != "" {
		t.Fatalf("oversize command recorded: %q", got)
	}
	// Rejecting one connection leaves the listener serving another.
	reply = sendRaw(t, port, "QUIT\r\n")
	if got := responseLines(reply); len(got) != 2 || got[0] != "220 rust-anything ESMTP" || got[1] != "221 Bye" {
		t.Fatalf("next connection replies = %q", got)
	}
}
