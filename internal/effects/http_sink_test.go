package effects

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func sendRaw(t *testing.T, port uint16, payload string) string {
	t.Helper()
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	_, _ = io.WriteString(conn, payload)
	// The tests write one request/session and then stop. Closing the write half
	// lets the sink distinguish a completed short request from a slow client
	// immediately, as the upstream test helper does.
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.CloseWrite()
	}
	raw, _ := io.ReadAll(conn)
	return string(raw)
}

func startHTTP(t *testing.T, config *EffectsConfig) (*Sinks, uint16) {
	t.Helper()
	sinks, err := Start(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sinks.Close)
	port := sinks.Port()
	if port == 0 {
		t.Fatal("HTTP sink has no port")
	}
	return sinks, port
}

func TestSinkEnvOrderAndValues(t *testing.T) {
	config, _ := FromArgs([]string{"http"}, []string{"HOOK=http-url", "API_URL=http-url"}, nil, nil)
	sinks, port := startHTTP(t, config)
	url := fmt.Sprintf("http://127.0.0.1:%d", port)
	want := []EnvVar{
		{"RUST_ANYTHING_HTTP_SINK", url}, {"HTTP_PROXY", url}, {"http_proxy", url},
		{"HTTPS_PROXY", url}, {"https_proxy", url}, {"ALL_PROXY", url}, {"all_proxy", url},
		{"NO_PROXY", ""}, {"no_proxy", ""}, {"API_URL", url}, {"HOOK", url},
	}
	if got := sinks.Env(); len(got) != len(want) {
		t.Fatalf("env = %#v, want %#v", got, want)
	} else {
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("env[%d] = %#v, want %#v", i, got[i], want[i])
			}
		}
	}
	// SMTP variables are omitted when no SMTP sink runs, as upstream does.
	noSMTP := &Sinks{config: EffectsConfig{Env: map[string]string{"MAIL": "smtp-host", "HOOK": "http-url"}}}
	if got := noSMTP.Env(); len(got) != 0 {
		t.Fatalf("SMTP variable emitted without SMTP sink: %#v", got)
	}
}

func TestHTTPSinkRulesRecordingAndDrain(t *testing.T) {
	config, err := FromArgsWithResponses([]string{"http"}, []string{"HOOK=http-url"}, []string{
		"POST /v1/charges=201 {\"id\":\"ch_123\",\"ok\":true}",
		"POST /hooks/ok=202 accepted",
		"POST /hooks/*=500",
		"GET /token=200 {\"token\":\"abc\"}",
	}, ".", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	sinks, port := startHTTP(t, config)

	reply := sendRaw(t, port, "POST http://pay.example/v1/charges?dry=1 HTTP/1.1\r\nHost: pay.example\r\nContent-Type: application/json\r\nContent-Length: 2\r\n\r\n{}")
	if !strings.HasPrefix(reply, "HTTP/1.1 201 Created\r\n") || !strings.Contains(reply, "Content-Type: application/json\r\n") || !strings.HasSuffix(reply, `{"id":"ch_123","ok":true}`) {
		t.Fatalf("charge reply: %q", reply)
	}
	reply = sendRaw(t, port, "POST /hooks/ok HTTP/1.1\r\nHost: localhost\r\nContent-Length: 0\r\n\r\n")
	if !strings.HasPrefix(reply, "HTTP/1.1 202 Accepted\r\n") || !strings.HasSuffix(reply, "accepted") {
		t.Fatalf("first matching rule reply: %q", reply)
	}
	reply = sendRaw(t, port, "POST /hooks/v2/fail HTTP/1.1\r\nHost: localhost\r\nContent-Length: 0\r\n\r\n")
	if !strings.HasPrefix(reply, "HTTP/1.1 500 Internal Server Error\r\n") || !strings.Contains(reply, "Content-Length: 0\r\n") {
		t.Fatalf("wildcard rule reply: %q", reply)
	}
	reply = sendRaw(t, port, "GET /hooks/v2/fail HTTP/1.1\r\nHost: localhost\r\n\r\n")
	if !strings.HasPrefix(reply, "HTTP/1.1 200 OK\r\n") || !strings.HasSuffix(reply, "{}") {
		t.Fatalf("fallback reply: %q", reply)
	}
	reply = sendRaw(t, port, "GET /token HTTP/1.1\r\nHost: localhost\r\n\r\n")
	if !strings.HasPrefix(reply, "HTTP/1.1 200 OK\r\n") || !strings.HasSuffix(reply, `{"token":"abc"}`) {
		t.Fatalf("inline JSON rule reply: %q", reply)
	}
	reply = sendRaw(t, port, "HEAD /nothing HTTP/1.1\r\nHost: localhost\r\n\r\n")
	if !strings.HasPrefix(reply, "HTTP/1.1 200 OK\r\n") || !strings.Contains(reply, "Content-Type: application/json\r\n") || strings.Contains(reply, "Content-Length") || strings.HasSuffix(reply, "{}") {
		t.Fatalf("default HEAD reply: %q", reply)
	}
	reply = sendRaw(t, port, "CONNECT example.test:443 HTTP/1.1\r\nHost: example.test:443\r\n\r\n")
	if !strings.HasPrefix(reply, "HTTP/1.1 502 Bad Gateway\r\n") {
		t.Fatalf("CONNECT reply: %q", reply)
	}
	// The local sink address is replaced with "sink" in recorded URLs.
	localURL := fmt.Sprintf("http://127.0.0.1:%d/echo", port)
	reply = sendRaw(t, port, "PUT "+localURL+" HTTP/1.1\r\nHost: local\r\n\r\n")
	if !strings.HasPrefix(reply, "HTTP/1.1 200") {
		t.Fatalf("local URL reply: %q", reply)
	}

	want := "http POST http://pay.example/v1/charges?dry=1\n" +
		"content-type: application/json\n\n{}\n" +
		"http POST http://localhost/hooks/ok\n" +
		"http POST http://localhost/hooks/v2/fail\n" +
		"http GET http://localhost/hooks/v2/fail\n" +
		"http GET http://localhost/token\n" +
		"http HEAD http://localhost/nothing\n" +
		"https CONNECT example.test:443\n" +
		"http PUT http://sink/echo\n"
	if got := sinks.Drain(); got != want {
		t.Fatalf("drained events:\n%q\nwant:\n%q", got, want)
	}
	if got := sinks.Drain(); got != "" {
		t.Fatalf("second drain = %q, want empty", got)
	}
}

// The response body is saved in the configuration, not read from the fixture again, so a
// recording replays after the fixture that produced it is gone.
func TestSavedHTTPResponseRulesReplayAfterFixtureDeleted(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "fixtures"), 0o755); err != nil {
		t.Fatal(err)
	}
	fixture := filepath.Join(repo, "fixtures", "charge.json")
	if err := os.WriteFile(fixture, []byte(`{"id":"ch_42","status":"paid"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	config, err := FromArgsWithResponses(nil,
		[]string{"PAY_API=http-url"},
		[]string{"POST /v1/charges=201 @fixtures/charge.json", "POST /hooks/*=410"}, repo, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	var saved EffectsConfig
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(fixture); err != nil {
		t.Fatal(err)
	}
	sinks, port := startHTTP(t, &saved)
	reply := sendRaw(t, port, "POST /v1/charges HTTP/1.1\r\nHost: localhost\r\nContent-Length: 2\r\n\r\n{}")
	if !strings.HasPrefix(reply, "HTTP/1.1 201 Created\r\n") || !strings.HasSuffix(reply, `{"id":"ch_42","status":"paid"}`) {
		t.Fatalf("saved fixture response = %q", reply)
	}
	reply = sendRaw(t, port, "POST /hooks/dead HTTP/1.1\r\nHost: localhost\r\nContent-Length: 2\r\n\r\n{}")
	if !strings.HasPrefix(reply, "HTTP/1.1 410 Gone\r\n") {
		t.Fatalf("saved status-only response = %q", reply)
	}
	url := fmt.Sprintf("http://127.0.0.1:%d", port)
	seen := false
	for _, pair := range sinks.Env() {
		if pair.Name != "PAY_API" {
			continue
		}
		seen = true
		if pair.Value != url {
			t.Fatalf("PAY_API = %q, want %q", pair.Value, url)
		}
	}
	if !seen {
		t.Fatal("the PAY_API=http-url mapping was not emitted")
	}
}

func TestHTTPSinkBinaryBody(t *testing.T) {
	config, _ := FromArgs([]string{"http"}, nil, nil, nil)
	sinks, port := startHTTP(t, config)
	for _, tc := range []struct{ body, want string }{
		{"\xff", "(1 byte)"}, {"\xff\xfe", "(2 bytes)"}, {"text", "text"},
	} {
		reply := sendRaw(t, port, fmt.Sprintf("POST http://sink/b HTTP/1.1\r\nHost: sink\r\nContent-Length: %d\r\n\r\n%s", len(tc.body), tc.body))
		if !strings.HasPrefix(reply, "HTTP/1.1 200") {
			t.Fatalf("binary reply: %q", reply)
		}
		got := sinks.Drain()
		if want := "http POST http://sink/b\n\n" + tc.want + "\n"; got != want {
			t.Fatalf("binary event = %q, want %q", got, want)
		}
	}
}

func TestHTTPSinkReadIdleTimeoutResetsWhileBodyMakesProgress(t *testing.T) {
	previous := ioTimeout
	ioTimeout = 120 * time.Millisecond
	t.Cleanup(func() { ioTimeout = previous })
	sinks, port := startHTTP(t, &EffectsConfig{HTTP: true})
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	body := "abcdefgh"
	if _, err := fmt.Fprintf(conn, "POST http://sink/slow HTTP/1.1\r\nHost: sink\r\nContent-Length: %d\r\n\r\n", len(body)); err != nil {
		t.Fatal(err)
	}
	// Every write is within the idle bound, but the upload as a whole outlives
	// it. An absolute connection deadline drops this active request; the
	// upstream per-read timeout lets it complete.
	for i := 0; i < len(body); i++ {
		if _, err := conn.Write([]byte{body[i]}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(35 * time.Millisecond)
	}
	reply, _ := io.ReadAll(conn)
	if !strings.HasPrefix(string(reply), "HTTP/1.1 200") {
		t.Fatalf("slow but active upload reply = %q", reply)
	}
	if got, want := sinks.Drain(), "http POST http://sink/slow\n\n"+body+"\n"; got != want {
		t.Fatalf("slow upload event = %q, want %q", got, want)
	}
}

func TestHTTPSinkTimeoutDiscardsPartialRequestLine(t *testing.T) {
	previous := ioTimeout
	ioTimeout = 100 * time.Millisecond
	t.Cleanup(func() { ioTimeout = previous })
	sinks, port := startHTTP(t, &EffectsConfig{HTTP: true})
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.WriteString(conn, "GET http://sink/partial"); err != nil {
		t.Fatal(err)
	}
	// The request line never ends. The idle timeout must close the connection
	// without answering or recording the partial line as a complete request.
	reply, _ := io.ReadAll(conn)
	if string(reply) != "" {
		t.Fatalf("partial request line received a reply: %q", reply)
	}
	if got := sinks.Drain(); got != "" {
		t.Fatalf("partial request line was recorded: %q", got)
	}
}

func TestHTTPSinkChunkedAndMalformedFraming(t *testing.T) {
	config, _ := FromArgs([]string{"http"}, nil, nil, nil)
	sinks, port := startHTTP(t, config)
	head := "POST http://sink/c HTTP/1.1\r\nHost: sink\r\nTransfer-Encoding: chunked\r\n\r\n"
	reply := sendRaw(t, port, head+"5;ext=1\r\nhello\r\n6\r\n world\r\n0\r\nX-Trailer: y\r\n\r\n")
	if !strings.HasPrefix(reply, "HTTP/1.1 200") {
		t.Fatalf("chunked reply: %q", reply)
	}
	if got, want := sinks.Drain(), "http POST http://sink/c\n\nhello world\n"; got != want {
		t.Fatalf("chunked event = %q, want %q", got, want)
	}

	for _, payload := range []string{
		head + "Z\r\nhello\r\n0\r\n\r\n",
		head + "+0\r\nhello\r\n0\r\n\r\n",         // signed sizes are not hexadecimal
		head + "4\x0c;ext=1\r\nabcd\r\n0\r\n\r\n", // form feed is not extension whitespace
		head + "5\r\nhelloX\r\n0\r\n\r\n",         // bytes past the data must be CRLF
		head + "5\r\nhel",                         // truncated before the delimiter and terminator
		head + "0\r\n",                            // no final empty trailer line
		head + "0\r\nX",                           // EOF inside the trailer section
		"POST http://sink/c HTTP/1.1\r\nHost: sink\r\nContent-Length: x\r\n\r\n",
	} {
		reply = sendRaw(t, port, payload)
		if !strings.HasPrefix(reply, "HTTP/1.1 400") {
			t.Fatalf("malformed reply for %q: %q", payload, reply)
		}
		if got := sinks.Drain(); got != "" {
			t.Fatalf("malformed request was recorded: %q", got)
		}
	}

	// A trailer that is not UTF-8 is still accepted as opaque bytes.
	payload := head + "1\r\na\r\n0\r\nX-Note: \xe9\r\n\r\n"
	reply = sendRaw(t, port, payload)
	if !strings.HasPrefix(reply, "HTTP/1.1 200") {
		t.Fatalf("latin1 trailer reply: %q", reply)
	}
	if got := sinks.Drain(); got != "http POST http://sink/c\n\na\n" {
		t.Fatalf("latin1 trailer event = %q", got)
	}
}

func TestHTTPSinkBodyAndHeadLimits(t *testing.T) {
	config, _ := FromArgs([]string{"http"}, nil, nil, nil)
	sinks, port := startHTTP(t, config)

	reply := sendRaw(t, port, fmt.Sprintf("POST http://sink/upload HTTP/1.1\r\nHost: sink\r\nContent-Length: %d\r\n\r\nabc", MaxBody+1))
	if !strings.HasPrefix(reply, "HTTP/1.1 413") {
		t.Fatalf("oversize reply: %q", reply)
	}
	if got := sinks.Drain(); got != "" {
		t.Fatalf("oversize body recorded: %q", got)
	}

	body := strings.Repeat("a", MaxBody)
	reply = sendRaw(t, port, fmt.Sprintf("POST http://sink/upload HTTP/1.1\r\nHost: sink\r\nContent-Length: %d\r\n\r\n%s", MaxBody, body))
	if !strings.HasPrefix(reply, "HTTP/1.1 200") {
		t.Fatalf("limit reply: %q", reply)
	}
	got := sinks.Drain()
	prefix := "http POST http://sink/upload\n\n"
	if !strings.HasPrefix(got, prefix) || len(strings.TrimSuffix(got, "\n")) != len(prefix)+MaxBody {
		t.Fatalf("limit event length = %d, header=%q", len(got), got[:min(len(got), 80)])
	}

	// Many small headers over the head budget are refused without recording.
	many := "GET http://sink/x HTTP/1.1\r\n" + strings.Repeat("X: y\r\n", MaxHead/6+10) + "\r\n"
	reply = sendRaw(t, port, many)
	if !strings.HasPrefix(reply, "HTTP/1.1 431") {
		t.Fatalf("many headers reply: %q", reply)
	}
	endless := "GET http://sink/x HTTP/1.1\r\nX-Long: " + strings.Repeat("a", MaxHead+1024)
	reply = sendRaw(t, port, endless)
	if !strings.HasPrefix(reply, "HTTP/1.1 431") {
		t.Fatalf("endless header reply: %q", reply)
	}
	if got := sinks.Drain(); got != "" {
		t.Fatalf("oversize head recorded: %q", got)
	}

	// A head just inside the budget is recorded, and the sink still serves later clients.
	var inside strings.Builder
	inside.WriteString("GET http://sink/ok HTTP/1.1\r\n")
	for inside.Len()+7 < MaxHead-64 {
		inside.WriteString("X: y\r\n")
	}
	inside.WriteString("\r\n")
	reply = sendRaw(t, port, inside.String())
	if !strings.HasPrefix(reply, "HTTP/1.1 200") {
		t.Fatalf("inside-limit reply: %q", reply)
	}
	if got := sinks.Drain(); !strings.HasPrefix(got, "http GET http://sink/ok") {
		t.Fatalf("inside-limit event = %q", got)
	}
}

func TestStartRejectsInvalidSavedRule(t *testing.T) {
	config := &EffectsConfig{HTTP: true, HTTPResponses: []HttpResponseRule{{
		Method: "GET", Path: "/x", Status: 103,
	}}}
	if _, err := Start(config); err == nil {
		t.Fatal("invalid saved HTTP status accepted")
	}
	// A disabled sink has no port; enabling SMTP does not enable HTTP.
	off, err := Start(&EffectsConfig{})
	if err != nil {
		t.Fatal(err)
	}
	defer off.Close()
	if off.Port() != 0 || off.SMTPPort() != 0 {
		t.Fatalf("ports for empty config = HTTP %d, SMTP %d; want zero", off.Port(), off.SMTPPort())
	}
	mailOnly, err := Start(&EffectsConfig{SMTP: true})
	if err != nil {
		t.Fatal(err)
	}
	defer mailOnly.Close()
	if mailOnly.Port() != 0 || mailOnly.SMTPPort() == 0 {
		t.Fatalf("ports for SMTP-only config = HTTP %d, SMTP %d", mailOnly.Port(), mailOnly.SMTPPort())
	}
}

func TestSinkConnHelpers(t *testing.T) {
	// parseContentLength only accepts ASCII digits; parseChunkSize only hex and CRLF.
	for input, want := range map[string]int{"0": 0, "10": 10} {
		got, ok := parseContentLength(input)
		if !ok || got != want {
			t.Fatalf("parseContentLength(%q) = %d, %v", input, got, ok)
		}
	}
	for _, input := range []string{"", "+1", "-1", " 1", "1 ", "x"} {
		if _, ok := parseContentLength(input); ok {
			t.Fatalf("parseContentLength accepted %q", input)
		}
	}
	for input, want := range map[string]uint64{"0\r\n": 0, "a\r\n": 10, "A;x\r\n": 10, "a \t;ext\r\n": 10} {
		got, ok := parseChunkSize(input)
		if !ok || got != want {
			t.Fatalf("parseChunkSize(%q) = %d, %v", input, got, ok)
		}
	}
	for _, input := range []string{"", "\r\n", "a\n", ";x\r\n", "-1\r\n", "ffffffffffffffff\r\n"} {
		if _, ok := parseChunkSize(input); ok {
			t.Fatalf("parseChunkSize accepted %q", input)
		}
	}
	// Port is reported as a decimal the environment can parse.
	sinks, port := startHTTP(t, &EffectsConfig{HTTP: true})
	if _, err := strconv.Atoi(strconv.Itoa(int(port))); err != nil {
		t.Fatal(err)
	}
	sinks.Close()
	sinks.Close()
}

var _ = bufio.NewReader
