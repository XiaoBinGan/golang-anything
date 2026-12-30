package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type captureResult struct {
	outcome CaptureOutcome
	err     error
}

type captureSession struct {
	addr    string
	out     string
	results <-chan captureResult
	cancel  context.CancelFunc
}

func startCaptureSession(t *testing.T, upstream string, configure func(*CaptureOptions)) *captureSession {
	t.Helper()
	out := filepath.Join(t.TempDir(), "capture")
	opts := CaptureOptions{
		Upstream:  upstream,
		Out:       out,
		Listen:    0,
		Requests:  1,
		Timeout:   5 * time.Second,
		SaveCases: true,
	}
	if configure != nil {
		configure(&opts)
	}
	ctx, cancel := context.WithCancel(context.Background())
	opts.Context = ctx
	listening := make(chan string, 1)
	results := make(chan captureResult, 1)
	go func() {
		outcome, err := Capture(opts, func(ev CaptureEvent) {
			if ev.Listening != "" {
				listening <- ev.Listening
			}
		})
		results <- captureResult{outcome: outcome, err: err}
	}()
	select {
	case addr := <-listening:
		s := &captureSession{addr: addr, out: opts.Out, results: results, cancel: cancel}
		t.Cleanup(cancel)
		return s
	case result := <-results:
		cancel()
		t.Fatalf("capture ended before listening: outcome=%+v err=%v", result.outcome, result.err)
		return nil
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatal("capture did not report its listener")
		return nil
	}
}

func (s *captureSession) finish(t *testing.T) CaptureOutcome {
	t.Helper()
	select {
	case result := <-s.results:
		if result.err != nil {
			t.Fatalf("capture failed: %v (outcome %+v)", result.err, result.outcome)
		}
		return result.outcome
	case <-time.After(5 * time.Second):
		s.cancel()
		t.Fatal("capture did not stop")
		return CaptureOutcome{}
	}
}

func captureHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			Proxy:              nil,
			DisableCompression: true,
		},
	}
}

func captureRequest(t *testing.T, client *http.Client, method, url string, body []byte, headers map[string]string) (int, []byte, http.Header) {
	t.Helper()
	req, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading %s %s: %v", method, url, err)
	}
	return resp.StatusCode, got, resp.Header
}

func readCaptureTrace(t *testing.T, path string) []CaptureExchange {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rows []CaptureExchange
	for i, line := range strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n") {
		if line == "" {
			continue
		}
		row, err := decodeCaptureTraceRow([]byte(line))
		if err != nil {
			t.Fatalf("trace line %d: %v", i+1, err)
		}
		if err := validateCaptureRow(row, i+1); err != nil {
			t.Fatalf("trace line %d: %v", i+1, err)
		}
		rows = append(rows, row)
	}
	return rows
}

func TestCaptureSavesInspectableCaseWithoutLeakingTraceFields(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Stable", "yes")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "hello")
	}))
	defer upstream.Close()
	host := strings.TrimPrefix(upstream.URL, "http://")
	session := startCaptureSession(t, host, nil)
	status, body, _ := captureRequest(t, captureHTTPClient(), "GET", "http://"+session.addr+"/ok?visible=yes", nil, nil)
	if status != 200 || string(body) != "hello" {
		t.Fatalf("client got status=%d body=%q", status, body)
	}
	outcome := session.finish(t)
	if outcome.Requests != 1 || outcome.Responses != 1 || outcome.Saved != 1 ||
		outcome.Skipped != 0 || outcome.UpstreamErrors != 0 {
		t.Fatalf("outcome: %+v", outcome)
	}
	if outcome.Trace != filepath.Join(session.out, "trace.jsonl") {
		t.Fatalf("trace path: %q", outcome.Trace)
	}
	ignore, err := os.ReadFile(filepath.Join(session.out, ".gitignore"))
	if err != nil || string(ignore) != "*\n" {
		t.Fatalf(".gitignore=%q err=%v", ignore, err)
	}
	traceRaw, err := os.ReadFile(outcome.Trace)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(traceRaw), "/ok") || strings.Contains(string(traceRaw), "visible") ||
		strings.Contains(string(traceRaw), "hello") || strings.Contains(string(traceRaw), "X-Stable") {
		t.Fatalf("trace leaked request/response data:\n%s", traceRaw)
	}
	rows := readCaptureTrace(t, outcome.Trace)
	if len(rows) != 1 {
		t.Fatalf("rows: %+v", rows)
	}
	row := rows[0]
	if row.Index != 1 || row.Method != "GET" || row.Status == nil || *row.Status != 200 ||
		row.RequestBytes != 0 || row.ResponseBytes == nil || *row.ResponseBytes != 5 ||
		row.Result != "saved" || row.Case != "capture-0000000001" {
		t.Fatalf("row: %+v", row)
	}

	fixturePath := filepath.Join(session.out, Dir, HTTPDir, "capture-0000000001.toml")
	fixture, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(fixture)
	for _, want := range []string{
		"method = \"GET\"", "path = \"/ok?visible=yes\"", "status = 200",
		"optional_headers = []", "\"x-stable\" = \"yes\"",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("fixture missing %q:\n%s", want, text)
		}
	}
	for _, unwanted := range []string{"host =", "Host\"", "Content-Length", "Transfer-Encoding", "Date", "Server\""} {
		if strings.Contains(text, unwanted) {
			t.Errorf("fixture kept volatile/framing header %q:\n%s", unwanted, text)
		}
	}
	bodyPath := filepath.Join(session.out, Dir, HTTPDir, "capture-0000000001.body")
	if saved, err := os.ReadFile(bodyPath); err != nil || string(saved) != "hello" {
		t.Fatalf("saved body=%q err=%v", saved, err)
	}

	report, err := InspectCapture(session.out, CaptureFilter{Limit: DefaultCaptureLimit})
	if err != nil {
		t.Fatal(err)
	}
	if report.Total != 1 || report.Selected != 1 || len(report.Rows) != 1 ||
		report.Statuses[200] != 1 || report.Outcomes["saved"] != 1 || report.SlowestMS == nil {
		t.Fatalf("report: %+v", report)
	}
	if report.Payload != nil {
		t.Fatal("payload must be opt-in")
	}
	report, err = InspectCapture(session.out, CaptureFilter{Limit: 10, ShowCase: 1})
	if err != nil {
		t.Fatal(err)
	}
	if report.Payload == nil || report.Payload.ResponseBody != "hello" ||
		!strings.Contains(report.Payload.FixtureTOML, "status = 200") {
		t.Fatalf("payload: %+v", report.Payload)
	}
	report, err = InspectCapture(session.out, CaptureFilter{Limit: 0})
	if err != nil || report.Selected != 1 || len(report.Rows) != 0 || report.Payload != nil {
		t.Fatalf("totals-only report=%+v err=%v", report, err)
	}
	if _, err := InspectCapture(session.out, CaptureFilter{Limit: 10, ShowCase: 2}); err == nil ||
		!strings.Contains(err.Error(), "no matching saved exchange") {
		t.Fatalf("show-case 2 should have no match: %v", err)
	}
}

func TestCaptureWritesReplayConfigForSavedCases(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer upstream.Close()
	host := strings.TrimPrefix(upstream.URL, "http://")
	session := startCaptureSession(t, host, func(opts *CaptureOptions) {
		opts.Requests = 2
		opts.Timeout = 5 * time.Second
	})
	client := captureHTTPClient()
	for _, path := range []string{"/one", "/two"} {
		status, body, _ := captureRequest(t, client, "GET", "http://"+session.addr+path, nil, nil)
		if status != http.StatusOK || string(body) != "ok" {
			t.Fatalf("%s: status=%d body=%q", path, status, body)
		}
	}
	outcome := session.finish(t)
	if outcome.Saved != 2 || outcome.Skipped != 0 {
		t.Fatalf("outcome: %+v", outcome)
	}

	config, err := LoadConfig(session.out)
	if err != nil || config == nil {
		t.Fatalf("LoadConfig: config=%+v err=%v", config, err)
	}
	want := NewConfig("capture")
	want.HTTP = json.RawMessage(`{}`)
	want.TimeoutSecs = 5
	want.Recorded = []string{"capture-0000000001", "capture-0000000002"}
	if !reflect.DeepEqual(*config, want) {
		t.Fatalf("capture config=%#v, want %#v", *config, want)
	}
	if _, err := os.Stat(filepath.Join(CasesDir(session.out), "config.pending")); !os.IsNotExist(err) {
		t.Fatalf("config.pending was left behind: %v", err)
	}

	manifest, err := loadHTTPReplayManifest(ConfigPath(session.out))
	if err != nil {
		t.Fatalf("loadHTTPReplayManifest: %v", err)
	}
	names, err := httpReplayFixtureNames(CasesDir(session.out), manifest)
	if err != nil {
		t.Fatalf("httpReplayFixtureNames: %v", err)
	}
	wantNames := []string{"capture-0000000001.toml", "capture-0000000002.toml"}
	if !reflect.DeepEqual(names, wantNames) {
		t.Fatalf("replay fixtures=%v, want %v", names, wantNames)
	}
}

func TestCaptureFailedPublishDoesNotListCaseInConfig(t *testing.T) {
	out := filepath.Join(t.TempDir(), "capture")
	if err := os.Mkdir(out, 0o700); err != nil {
		t.Fatal(err)
	}
	cases, err := newCaptureCases(out, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	req := &wireRequest{Method: "GET", Target: "/"}
	resp := &wireResponse{Code: http.StatusOK, Body: []byte("ok")}
	if name, err := cases.save(1, req, resp); err != nil || name != "capture-0000000001" {
		t.Fatalf("first save: name=%q err=%v", name, err)
	}
	blocked := filepath.Join(cases.httpDir, "capture-0000000002.toml")
	if err := os.Mkdir(blocked, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := cases.save(2, req, resp); err == nil {
		t.Fatal("save with a blocked TOML destination succeeded")
	}
	config, err := LoadConfig(out)
	if err != nil || config == nil {
		t.Fatalf("LoadConfig: config=%+v err=%v", config, err)
	}
	if want := []string{"capture-0000000001"}; !reflect.DeepEqual(config.Recorded, want) {
		t.Fatalf("recorded=%v, want %v", config.Recorded, want)
	}
	if _, err := os.Stat(filepath.Join(CasesDir(out), "config.pending")); !os.IsNotExist(err) {
		t.Fatalf("config.pending was left behind: %v", err)
	}
}

func TestCaptureConfigTimeoutSecs(t *testing.T) {
	for _, tc := range []struct {
		timeout time.Duration
		want    uint64
	}{
		{0, DefaultTimeoutSecs},
		{time.Nanosecond, 1},
		{1500 * time.Millisecond, 2},
		{5 * time.Second, 5},
	} {
		if got := captureConfigTimeoutSecs(tc.timeout); got != tc.want {
			t.Errorf("captureConfigTimeoutSecs(%v)=%d, want %d", tc.timeout, got, tc.want)
		}
	}
}

func TestCaptureSkipRulesKeepClientAnswerButOmitPlaintextCase(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			_, _ = io.WriteString(w, "saved")
		case "/secret":
			_, _ = io.WriteString(w, "path-sensitive")
		case "/header":
			_, _ = io.WriteString(w, "header-sensitive")
		case "/opaque":
			_, _ = w.Write([]byte{0xff, 0xfe})
		case "/encoded":
			w.Header().Set("Content-Encoding", "gzip")
			_, _ = io.WriteString(w, "plain-but-encoded")
		case "/wild":
			w.Header().Set("X-Note", "[..]")
			_, _ = io.WriteString(w, "wild")
		case "/trace":
			_, _ = io.WriteString(w, "traced")
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	host := strings.TrimPrefix(upstream.URL, "http://")
	session := startCaptureSession(t, host, func(opts *CaptureOptions) {
		opts.Requests = 7
		opts.SaveCases = true
	})
	client := captureHTTPClient()
	base := "http://" + session.addr

	type check struct {
		method  string
		path    string
		headers map[string]string
		body    []byte
	}
	checks := []check{
		{method: "GET", path: "/ok", body: []byte("saved")},
		{method: "GET", path: "/secret?token=abc", body: []byte("path-sensitive")},
		{method: "GET", path: "/header", headers: map[string]string{"X-Api-Key": "secret"}, body: []byte("header-sensitive")},
		{method: "GET", path: "/opaque", body: []byte{0xff, 0xfe}},
		{method: "GET", path: "/encoded", body: []byte("plain-but-encoded")},
		{method: "GET", path: "/wild", body: []byte("wild")},
		{method: "TRACE", path: "/trace", body: []byte("traced")},
	}
	for _, c := range checks {
		status, body, _ := captureRequest(t, client, c.method, base+c.path, nil, c.headers)
		if status != 200 || !bytes.Equal(body, c.body) {
			t.Fatalf("%s %s: status=%d body=%q, want 200 %q", c.method, c.path, status, body, c.body)
		}
	}
	outcome := session.finish(t)
	if outcome.Requests != 7 || outcome.Responses != 7 || outcome.Saved != 1 ||
		outcome.Skipped != 6 || outcome.UpstreamErrors != 0 {
		t.Fatalf("outcome: %+v", outcome)
	}
	rows := readCaptureTrace(t, outcome.Trace)
	if len(rows) != 7 {
		t.Fatalf("rows: %+v", rows)
	}
	wantResults := []string{"saved", "sensitive", "sensitive", "opaque_payload", "opaque_payload", "ambiguous_header", "unsupported_method"}
	for i, want := range wantResults {
		if rows[i].Result != want {
			t.Errorf("row %d result=%q, want %q", i+1, rows[i].Result, want)
		}
		if rows[i].Index != i+1 {
			t.Errorf("row %d index=%d", i+1, rows[i].Index)
		}
	}
	if rows[0].Case != "capture-0000000001" {
		t.Errorf("saved case name: %q", rows[0].Case)
	}
	for i := 1; i < len(rows); i++ {
		if rows[i].Case != "" {
			t.Errorf("row %d should not name a case: %q", i+1, rows[i].Case)
		}
	}
	if rows[6].Method != "OTHER" {
		t.Errorf("TRACE method category: %q", rows[6].Method)
	}
	entries, err := os.ReadDir(filepath.Join(session.out, Dir, HTTPDir))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("only the saved exchange should have fixture files, got %d: %+v", len(entries), entries)
	}
	report, err := InspectCapture(session.out, CaptureFilter{Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if report.Total != 7 || report.Selected != 7 ||
		report.Outcomes["sensitive"] != 2 || report.Outcomes["opaque_payload"] != 2 ||
		report.Outcomes["ambiguous_header"] != 1 || report.Outcomes["unsupported_method"] != 1 ||
		report.Outcomes["saved"] != 1 {
		t.Fatalf("report: %+v", report)
	}
	if _, err := InspectCapture(session.out, CaptureFilter{Limit: 20, ShowCase: 2}); err == nil ||
		!strings.Contains(err.Error(), "Only --save-cases") {
		t.Fatalf("show-case for skipped exchange should fail: %v", err)
	}
}

func TestCaptureUpstreamFailureReturns502AndNullTraceStatus(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	go func() {
		defer close(stop)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		<-stop
	})
	upstream := listener.Addr().String()
	session := startCaptureSession(t, upstream, func(opts *CaptureOptions) {
		opts.Requests = 1
		opts.SaveCases = true
	})
	status, body, _ := captureRequest(t, captureHTTPClient(), "GET", "http://"+session.addr+"/down", nil, nil)
	if status != 502 || len(body) != 0 {
		t.Fatalf("client got status=%d body=%q, want 502 empty", status, body)
	}
	outcome := session.finish(t)
	if outcome.Requests != 1 || outcome.Responses != 0 || outcome.Saved != 0 ||
		outcome.Skipped != 0 || outcome.UpstreamErrors != 1 {
		t.Fatalf("outcome: %+v", outcome)
	}
	rows := readCaptureTrace(t, outcome.Trace)
	if len(rows) != 1 {
		t.Fatalf("rows: %+v", rows)
	}
	row := rows[0]
	if row.Status != nil || row.ResponseBytes != nil || row.Result != "upstream_error" || row.Case != "" {
		t.Fatalf("upstream failure row: %+v", row)
	}
	if row.RequestBytes != 0 {
		t.Fatalf("request bytes: %+v", row)
	}
	report, err := InspectCapture(session.out, CaptureFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if report.Total != 1 || report.Selected != 1 || len(report.Statuses) != 0 ||
		report.Outcomes["upstream_error"] != 1 || report.SlowestMS == nil {
		t.Fatalf("report: %+v", report)
	}
	if entries, err := os.ReadDir(filepath.Join(session.out, Dir, HTTPDir)); err != nil || len(entries) != 0 {
		t.Fatalf("upstream failure wrote case files: entries=%+v err=%v", entries, err)
	}
}

func TestCaptureBadRequestsDoNotCountTowardRequestsLimit(t *testing.T) {
	var upstreamHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		_, _ = io.WriteString(w, "ok")
	}))
	defer upstream.Close()
	host := strings.TrimPrefix(upstream.URL, "http://")
	session := startCaptureSession(t, host, func(opts *CaptureOptions) {
		opts.Requests = 1
		opts.SaveCases = false
	})
	badRequests := []struct {
		raw  string
		code string
	}{
		{"NOT HTTP\r\n\r\n", "400"},
		{"POST /x HTTP/1.1\r\nHost: a\r\nContent-Length: 1\r\nContent-Length: 2\r\n\r\n", "400"},
		{"POST /x HTTP/1.1\r\nHost: a\r\nTransfer-Encoding: gzip, chunked\r\n\r\n0\r\n\r\n", "501"},
	}
	for _, bad := range badRequests {
		conn, err := net.DialTimeout("tcp", session.addr, 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err := io.WriteString(conn, bad.raw); err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(conn)
		_ = conn.Close()
		if !strings.HasPrefix(string(got), "HTTP/1.1 "+bad.code+" ") {
			t.Fatalf("bad request %q got %q, want %s", bad.raw, got, bad.code)
		}
	}
	status, body, _ := captureRequest(t, captureHTTPClient(), "GET", "http://"+session.addr+"/ok", nil, nil)
	if status != 200 || string(body) != "ok" {
		t.Fatalf("valid request got %d %q", status, body)
	}
	outcome := session.finish(t)
	if outcome.Requests != 1 || outcome.Responses != 1 || outcome.Saved != 0 || outcome.Trace == "" {
		t.Fatalf("outcome: %+v", outcome)
	}
	if upstreamHits.Load() != 1 {
		t.Fatalf("upstream hits=%d, want 1", upstreamHits.Load())
	}
	rows := readCaptureTrace(t, outcome.Trace)
	if len(rows) != 1 || rows[0].Result != "metadata" || rows[0].Status == nil || *rows[0].Status != 200 {
		t.Fatalf("rows: %+v", rows)
	}
}

func TestCaptureRejectsBadOptionsAndStopsOnCancel(t *testing.T) {
	newOut := func() string { return filepath.Join(t.TempDir(), "capture") }
	cases := []struct {
		name string
		opts CaptureOptions
		want string
	}{
		{"no out", CaptureOptions{Upstream: "127.0.0.1:1"}, "no --out"},
		{"negative listen", CaptureOptions{Upstream: "127.0.0.1:1", Out: newOut(), Listen: -1}, "--listen"},
		{"large listen", CaptureOptions{Upstream: "127.0.0.1:1", Out: newOut(), Listen: 70000}, "--listen"},
		{"negative requests", CaptureOptions{Upstream: "127.0.0.1:1", Out: newOut(), Requests: -1}, "--requests"},
		{"negative timeout", CaptureOptions{Upstream: "127.0.0.1:1", Out: newOut(), Timeout: -time.Second}, "--timeout"},
		{"named upstream", CaptureOptions{Upstream: "localhost:3000", Out: newOut()}, "loopback"},
		{"zero upstream port", CaptureOptions{Upstream: "127.0.0.1:0", Out: newOut()}, "loopback"},
		{"non-loopback", CaptureOptions{Upstream: "192.0.2.1:80", Out: newOut()}, "loopback"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Capture(tc.opts, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v, want substring %q", err, tc.want)
			}
		})
	}

	existing := t.TempDir()
	if _, err := Capture(CaptureOptions{Upstream: "127.0.0.1:1", Out: existing}, nil); err == nil ||
		!strings.Contains(err.Error(), "new capture directory") {
		t.Fatalf("existing out err=%v", err)
	}

	probe, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	_ = probe.Close()
	if _, err := Capture(CaptureOptions{
		Upstream: fmt.Sprintf("127.0.0.1:%d", port),
		Out:      newOut(),
		Listen:   port,
	}, nil); err == nil || !strings.Contains(err.Error(), "own listener") {
		t.Fatalf("self-forward err=%v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out := newOut()
	outcome, err := Capture(CaptureOptions{
		Upstream: "127.0.0.1:1",
		Out:      out,
		Timeout:  time.Second,
		Context:  ctx,
	}, nil)
	if err != nil {
		t.Fatalf("cancelled capture should return partial outcome: %v", err)
	}
	if outcome.Requests != 0 || outcome.Trace != filepath.Join(out, "trace.jsonl") {
		t.Fatalf("outcome: %+v", outcome)
	}
}

// startRawCaptureUpstream serves fixed raw HTTP responses on a loopback
// listener and returns every request it received, head and body together.
func startRawCaptureUpstream(t *testing.T, responses []string) (string, <-chan []string) {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	calls := make(chan []string, 1)
	go func() {
		var got []string
		defer func() { calls <- got }()
		for _, response := range responses {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.SetDeadline(time.Now().Add(6 * time.Second))
			reader := bufio.NewReader(conn)
			var head strings.Builder
			for {
				line, readErr := reader.ReadString('\n')
				if readErr != nil {
					_ = conn.Close()
					return
				}
				head.WriteString(line)
				if line == "\r\n" {
					break
				}
			}
			text := head.String()
			length := 0
			for _, line := range strings.Split(text, "\r\n") {
				if name, value, ok := strings.Cut(line, ":"); ok && strings.EqualFold(name, "content-length") {
					length, _ = strconv.Atoi(strings.TrimSpace(value))
				}
			}
			if length > 0 {
				body := make([]byte, length)
				if _, err := io.ReadFull(reader, body); err != nil {
					_ = conn.Close()
					return
				}
				text += string(body)
			}
			got = append(got, text)
			_, _ = io.WriteString(conn, response)
			_ = conn.Close()
		}
	}()
	return listener.Addr().String(), calls
}

func captureRawRequest(t *testing.T, addr, raw string) string {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(8 * time.Second))
	if _, err := io.WriteString(conn, raw); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(conn)
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}

func TestCaptureRelaysRawResponseAndKeepsDefaultMetadata(t *testing.T) {
	const reply = "HTTP/1.1 200 OK\r\nSet-Cookie: private-cookie\r\nTransfer-Encoding: chunked\r\n\r\n7\r\nprivate\r\n0\r\n\r\n"
	upstream, calls := startRawCaptureUpstream(t, []string{reply})
	session := startCaptureSession(t, upstream, func(opts *CaptureOptions) {
		opts.SaveCases = false
	})
	raw := "POST /private?url=https://private.example/ HTTP/1.1\r\nHost: private\r\nAuthorization: Bearer private\r\nContent-Length: 7\r\n\r\nprivate"
	if got := captureRawRequest(t, session.addr, raw); got != reply {
		t.Fatalf("client got %q, want the upstream bytes %q", got, reply)
	}
	outcome := session.finish(t)
	if outcome.Requests != 1 || outcome.Responses != 1 || outcome.Saved != 0 ||
		outcome.Skipped != 0 || outcome.UpstreamErrors != 0 {
		t.Fatalf("outcome: %+v", outcome)
	}
	received := <-calls
	if len(received) != 1 || !strings.HasPrefix(received[0], "POST /private?url=https://private.example/ ") ||
		!strings.Contains(received[0], "Authorization: Bearer private\r\n") ||
		!strings.HasSuffix(received[0], "private") {
		t.Fatalf("forwarded request: %q", received)
	}
	traceRaw, err := os.ReadFile(outcome.Trace)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(traceRaw), "private") || strings.Contains(string(traceRaw), "cookie") {
		t.Fatalf("trace leaked payload data:\n%s", traceRaw)
	}
	rows := readCaptureTrace(t, outcome.Trace)
	if len(rows) != 1 || rows[0].RequestBytes != 7 || rows[0].ResponseBytes == nil ||
		*rows[0].ResponseBytes != 7 || rows[0].Status == nil || *rows[0].Status != 200 ||
		rows[0].Result != "metadata" || rows[0].Case != "" {
		t.Fatalf("rows: %+v", rows)
	}
	if _, err := os.Stat(filepath.Join(session.out, Dir)); !os.IsNotExist(err) {
		t.Fatalf("metadata capture created a cases directory: %v", err)
	}
}

func TestCapturePreservesTargetsAndCombinesOrderedHeaders(t *testing.T) {
	const ok = "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok"
	upstream, calls := startRawCaptureUpstream(t, []string{ok, ok})
	session := startCaptureSession(t, upstream, func(opts *CaptureOptions) {
		opts.Requests = 2
	})
	raw := "GET http://127.0.0.1:3000?x=1&url=https://example.test/a HTTP/1.1\r\n" +
		"X-Before: discard\r\nConnection: keep-alive, x-before\r\n" +
		"Accept: text/plain\r\nAccept: application/json\r\n" +
		"cOnNeCtIoN: X-After\r\nACCEPT: text/html\r\nx-after: discard\r\n\r\n"
	if got := captureRawRequest(t, session.addr, raw); got != ok {
		t.Fatalf("first response %q", got)
	}
	if got := captureRawRequest(t, session.addr, "GET * HTTP/1.1\r\n\r\n"); !strings.HasPrefix(got, "HTTP/1.1 400") {
		t.Fatalf("GET * response %q", got)
	}
	if got := captureRawRequest(t, session.addr, "OPTIONS * HTTP/1.1\r\n\r\n"); got != ok {
		t.Fatalf("OPTIONS * response %q", got)
	}
	outcome := session.finish(t)
	if outcome.Requests != 2 || outcome.Responses != 2 || outcome.Saved != 2 || outcome.Skipped != 0 {
		t.Fatalf("outcome: %+v", outcome)
	}
	received := <-calls
	if len(received) != 2 {
		t.Fatalf("upstream calls: %q", received)
	}
	if !strings.HasPrefix(received[0], "GET /?x=1&url=https://example.test/a HTTP/1.1\r\n") {
		t.Fatalf("target was not preserved: %q", received[0])
	}
	if !strings.Contains(received[0], "Accept: text/plain, application/json, text/html\r\n") {
		t.Fatalf("duplicate Accept fields were not combined in order: %q", received[0])
	}
	if strings.Contains(received[0], "discard") {
		t.Fatalf("connection-nominated fields were forwarded: %q", received[0])
	}
	if !strings.HasPrefix(received[1], "OPTIONS * HTTP/1.1\r\n") {
		t.Fatalf("OPTIONS target: %q", received[1])
	}
	httpDir := filepath.Join(session.out, Dir, HTTPDir)
	first, err := os.ReadFile(filepath.Join(httpDir, "capture-0000000001.toml"))
	if err != nil {
		t.Fatal(err)
	}
	firstText := string(first)
	for _, want := range []string{
		`path = "/?x=1&url=https://example.test/a"`,
		`"accept" = "text/plain, application/json, text/html"`,
	} {
		if !strings.Contains(firstText, want) {
			t.Errorf("first fixture missing %q:\n%s", want, firstText)
		}
	}
	if strings.Contains(firstText, "discard") || strings.Contains(firstText, "Connection") || strings.Contains(firstText, "Host") {
		t.Errorf("first fixture kept a removed header:\n%s", firstText)
	}
	second, err := os.ReadFile(filepath.Join(httpDir, "capture-0000000002.toml"))
	if err != nil {
		t.Fatal(err)
	}
	secondText := string(second)
	if !strings.Contains(secondText, `method = "OPTIONS"`) || !strings.Contains(secondText, `path = "*"`) {
		t.Errorf("second fixture did not preserve OPTIONS *:\n%s", secondText)
	}
}

func TestCaptureSkipRulesIgnoreFramingAndRedactVolatileResponseHeaders(t *testing.T) {
	const ok = "HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n"
	const redacted = "HTTP/1.1 200 OK\r\nETag: \"real-tag\"\r\nLast-Modified: Wed, 01 Jan 2025 00:00:00 GMT\r\nX-Stable: yes\r\nContent-Length: 2\r\n\r\nok"
	upstream, calls := startRawCaptureUpstream(t, []string{ok, redacted, ok})
	session := startCaptureSession(t, upstream, func(opts *CaptureOptions) {
		opts.Requests = 3
	})
	// Connection field values are not saved fixture content. Upstream still
	// checks Connection-nominated fields, which the next exchange exercises.
	if got := captureRawRequest(t, session.addr, "GET /connection HTTP/1.1\r\nConnection: X-Token\r\n\r\n"); got != ok {
		t.Fatalf("connection exchange response %q", got)
	}
	if got := captureRawRequest(t, session.addr, "GET /redact HTTP/1.1\r\n\r\n"); !strings.HasSuffix(got, "ok") {
		t.Fatalf("redaction exchange response %q", got)
	}
	if got := captureRawRequest(t, session.addr, "GET /header HTTP/1.1\r\nConnection: X-Api-Key\r\nX-API-Key: value\r\n\r\n"); got != ok {
		t.Fatalf("sensitive exchange response %q", got)
	}
	outcome := session.finish(t)
	if outcome.Requests != 3 || outcome.Responses != 3 || outcome.Saved != 2 || outcome.Skipped != 1 {
		t.Fatalf("outcome: %+v", outcome)
	}
	received := <-calls
	if len(received) != 3 || strings.Contains(received[2], "value") || strings.Contains(received[0], "X-Token") {
		t.Fatalf("upstream calls: %q", received)
	}
	rows := readCaptureTrace(t, outcome.Trace)
	if len(rows) != 3 || rows[0].Result != "saved" || rows[1].Result != "saved" || rows[2].Result != "sensitive" {
		t.Fatalf("rows: %+v", rows)
	}
	httpDir := filepath.Join(session.out, Dir, HTTPDir)
	first, err := os.ReadFile(filepath.Join(httpDir, "capture-0000000001.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(first), "X-Token") || strings.Contains(string(first), "Connection") {
		t.Fatalf("first fixture kept a framing header:\n%s", first)
	}
	second, err := os.ReadFile(filepath.Join(httpDir, "capture-0000000002.toml"))
	if err != nil {
		t.Fatal(err)
	}
	secondText := string(second)
	for _, want := range []string{`"etag" = "[..]"`, `"last-modified" = "[..]"`, `"x-stable" = "yes"`} {
		if !strings.Contains(secondText, want) {
			t.Errorf("second fixture missing %q:\n%s", want, secondText)
		}
	}
	if strings.Contains(secondText, "real-tag") || strings.Contains(secondText, "2025") {
		t.Errorf("second fixture kept volatile header values:\n%s", secondText)
	}
}

func TestReadWireRequestChunkedAndContinue(t *testing.T) {
	raw := "POST /upload?x=1 HTTP/1.1\r\nHost: example.test\r\nTransfer-Encoding: chunked\r\nExpect: 100-continue\r\nX-Keep: yes\r\nConnection: close, X-Drop\r\nX-Drop: gone\r\n\r\n" +
		"5\r\nhello\r\n6;ext=1\r\n world\r\n0\r\n\r\n"
	var continued bytes.Buffer
	req, err := readWireRequest(bufio.NewReader(strings.NewReader(raw)), &continued)
	if err != nil {
		t.Fatal(err)
	}
	if continued.String() != "HTTP/1.1 100 Continue\r\n\r\n" {
		t.Fatalf("interim response: %q", continued.String())
	}
	if req.Method != "POST" || req.Target != "/upload?x=1" || !req.HasBody ||
		string(req.Body) != "hello world" {
		t.Fatalf("request: %+v body=%q", req, req.Body)
	}
	encoded, err := req.encodedRequest("127.0.0.1:3000")
	if err != nil {
		t.Fatal(err)
	}
	text := string(encoded)
	if !strings.Contains(text, "Host: example.test\r\n") ||
		!strings.Contains(text, "Content-Length: 11\r\n") ||
		!strings.Contains(text, "X-Keep: yes\r\n") ||
		strings.Contains(text, "Transfer-Encoding") ||
		strings.Contains(text, "X-Drop") ||
		strings.Contains(text, "Expect:") {
		t.Fatalf("encoded request:\n%s", text)
	}
	if !strings.HasSuffix(text, "\r\n\r\nhello world") {
		t.Fatalf("encoded body:\n%s", text)
	}
}

func TestReadWireRequestAndResponseRejectBadFraming(t *testing.T) {
	badRequests := []struct {
		raw  string
		want error
	}{
		{"GET / HTTP/1.1\r\nHost: a\r\nHost: b\r\n\r\n", nil},
		{"POST / HTTP/1.1\r\nHost: a\r\nContent-Length: nope\r\n\r\n", nil},
		{"POST / HTTP/1.1\r\nHost: a\r\nContent-Length: 1\r\nTransfer-Encoding: chunked\r\n\r\n", nil},
		{"POST / HTTP/1.1\r\nHost: a\r\nTransfer-Encoding: gzip, chunked\r\n\r\n", errUnsupportedTransferCoding},
		{"GET relative HTTP/1.1\r\nHost: a\r\n\r\n", nil},
		{"GET / HTTP/1.1\r\nHost: a\r\nContent-Length: 1\r\n\r\n", nil},
	}
	for _, tc := range badRequests {
		_, err := readWireRequest(bufio.NewReader(strings.NewReader(tc.raw)), io.Discard)
		if err == nil {
			t.Errorf("request should fail: %q", tc.raw)
			continue
		}
		if tc.want != nil && !errors.Is(err, tc.want) {
			t.Errorf("request %q err=%v, want %v", tc.raw, err, tc.want)
		}
	}

	absolute, err := readWireRequest(bufio.NewReader(strings.NewReader(
		"GET http://example.test/a?b=1 HTTP/1.1\r\nHost: example.test\r\n\r\n")), io.Discard)
	if err != nil || absolute.Target != "/a?b=1" {
		t.Fatalf("absolute-form target: req=%+v err=%v", absolute, err)
	}
}

func TestWireResponseFramingAndRelay(t *testing.T) {
	chunked := "HTTP/1.1 201 Created\r\nTransfer-Encoding: chunked\r\nContent-Type: text/plain\r\n\r\n5\r\nhello\r\n0\r\n\r\n"
	resp, err := readWireResponse(bufio.NewReader(strings.NewReader(chunked)), false)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Code != 201 || resp.Reason != "Created" || string(resp.Body) != "hello" {
		t.Fatalf("response: %+v", resp)
	}
	relay := string(encodedResponse(resp, "GET"))
	if !strings.Contains(relay, "HTTP/1.1 201 Created\r\n") ||
		!strings.Contains(relay, "Content-Length: 5\r\n") ||
		strings.Contains(relay, "Transfer-Encoding") ||
		!strings.HasSuffix(relay, "\r\n\r\nhello") {
		t.Fatalf("relay:\n%s", relay)
	}

	head, err := readWireResponse(bufio.NewReader(strings.NewReader(
		"HTTP/1.1 200 OK\r\nContent-Length: 5\r\n\r\n")), true)
	if err != nil {
		t.Fatal(err)
	}
	if len(head.Body) != 0 {
		t.Fatalf("HEAD response body=%q", head.Body)
	}
	headRelay := string(encodedResponse(head, "HEAD"))
	if !strings.Contains(headRelay, "Content-Length: 5\r\n") || strings.Contains(headRelay, "hello") {
		t.Fatalf("HEAD relay:\n%s", headRelay)
	}

	interim := "HTTP/1.1 100 Continue\r\n\r\nHTTP/1.1 204 No Content\r\n\r\n"
	none, err := readWireResponse(bufio.NewReader(strings.NewReader(interim)), false)
	if err != nil || none.Code != 204 || len(none.Body) != 0 {
		t.Fatalf("interim/204 response: resp=%+v err=%v", none, err)
	}

	for _, bad := range []string{
		"HTTP/1.1 200 OK\r\nTransfer-Encoding: gzip\r\n\r\n",
		"HTTP/1.1 200 OK\r\nContent-Length: 5\r\nContent-Length: 6\r\n\r\n",
		"NOT HTTP\r\n\r\n",
	} {
		if _, err := readWireResponse(bufio.NewReader(strings.NewReader(bad)), false); err == nil {
			t.Errorf("response should fail: %q", bad)
		}
	}
}

func TestSensitiveAndWildcardHelpers(t *testing.T) {
	for _, text := range []string{"/?API%5fKey=abc", "ProXY-Authorization", `{"password":"x"}`, "Cookie: sid=1"} {
		if !sensitiveText(text) {
			t.Errorf("%q should be sensitive", text)
		}
	}
	if sensitiveText("/items?page=1") {
		t.Error("plain page parameter should not be sensitive")
	}
	if !hasWildcardText("a[..]b") || !hasWildcardText("x\n...\ny") {
		t.Error("wildcard markers should be detected")
	}
	if hasWildcardText("...x") || hasWildcardText("..") {
		t.Error("similar text is not a wildcard")
	}
}
