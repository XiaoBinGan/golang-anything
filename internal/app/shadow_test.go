package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	shadowOKBody          = `{"ok":true}`
	shadowUpstreamSecret  = "upstream-secret-body"
	shadowUpstreamHeader  = "upstream-secret-header"
	shadowBuildSecret     = "build-secret-body"
	shadowBuildHeader     = "build-secret-header"
	shadowRequestSecret   = "request-secret-body"
	shadowQuerySecret     = "query-secret"
	shadowCredentialValue = "credential-secret"
	shadowKeptHeader      = "kept-value"
)

// TestShadowHelper is both a normal test and the original/build HTTP server used by the shadow
// tests. The parent invokes it as:
//
//	-test.run=^TestShadowHelper$ -- <mode> [request-count-file]
func TestShadowHelper(t *testing.T) {
	sep := -1
	for i, arg := range os.Args {
		if arg == "--" {
			sep = i
			break
		}
	}
	if sep < 0 || sep+1 >= len(os.Args) {
		return
	}
	mode := os.Args[sep+1]
	extra := os.Args[sep+2:]
	if mode == "slow" {
		time.Sleep(3 * time.Second)
	}
	if mode == "exit" {
		os.Exit(5)
	}
	port := os.Getenv("PORT")
	if port == "" {
		os.Exit(2)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil {
		os.Exit(3)
	}
	countPath := ""
	if len(extra) > 0 {
		countPath = extra[0]
	}
	var mu sync.Mutex
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if countPath != "" {
			mu.Lock()
			file, err := os.OpenFile(countPath, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
			if err == nil {
				_, _ = io.WriteString(file, r.Method+" "+r.URL.RequestURI()+"\n")
				_ = file.Close()
			}
			mu.Unlock()
		}
		switch mode {
		case "mismatch":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Shadow", shadowBuildHeader)
			w.WriteHeader(500)
			_, _ = io.WriteString(w, `{"value":"`+shadowBuildSecret+`"}`)
		case "normalized":
			// The recording's timestamp normalizer makes this differ from the original only
			// in the header and body timestamps, and JSON charset is optional.
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-At", "2025-06-07T08:09:10Z")
			w.WriteHeader(200)
			_, _ = io.WriteString(w, `{"at":"2025-06-07T08:09:10Z","value":"same"}`)
		case "headerrules":
			// A recorded optional header may be absent and a recorded noisy header may vary.
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Set-Cookie", "id=build")
			w.WriteHeader(200)
			_, _ = io.WriteString(w, shadowOKBody)
		case "buildfail":
			hijacker, ok := w.(http.Hijacker)
			if !ok {
				w.WriteHeader(500)
				return
			}
			conn, _, hijackErr := hijacker.Hijack()
			if hijackErr == nil {
				_ = conn.Close()
			}
		default:
			// The success mode proves the comparison rules: Content-Type differs only by
			// parameters, ETag and Last-Modified differ in value, and Server-Timing is ignored.
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("ETag", `"build-etag"`)
			w.Header().Set("Last-Modified", "Thu, 01 Jan 2026 00:00:00 GMT")
			w.Header().Set("Server-Timing", "build;dur=0.001")
			w.Header().Set("X-Shadow", "same")
			w.WriteHeader(200)
			_, _ = io.WriteString(w, shadowOKBody)
		}
	})
	server := &http.Server{Handler: handler, ErrorLog: log.New(io.Discard, "", 0)}
	_ = server.Serve(listener)
	os.Exit(0)
}

func shadowBuild(t *testing.T, mode string, extra ...string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	parts := []string{shellQuoteTest(exe), "-test.run=^TestShadowHelper$", "--", mode}
	for _, arg := range extra {
		parts = append(parts, shellQuoteTest(arg))
	}
	return strings.Join(parts, " ")
}

func writeShadowUpstreamOK(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("ETag", `"upstream-etag"`)
	w.Header().Set("Last-Modified", "Wed, 31 Dec 2025 00:00:00 GMT")
	w.Header().Set("Server-Timing", "original;dur=9")
	w.Header().Set("X-Shadow", "same")
	w.WriteHeader(200)
	_, _ = io.WriteString(w, shadowOKBody)
}

type shadowSessionResult struct {
	outcome ShadowOutcome
	err     error
}

type shadowSession struct {
	addr    string
	results <-chan shadowSessionResult
	cancel  func()
}

func startShadowSession(t *testing.T, opts ShadowOptions) *shadowSession {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	opts.Context = ctx
	listening := make(chan string, 1)
	results := make(chan shadowSessionResult, 1)
	go func() {
		outcome, err := Shadow(opts, func(ev ShadowEvent) {
			if ev.Listening != "" {
				listening <- ev.Listening
			}
		})
		results <- shadowSessionResult{outcome: outcome, err: err}
	}()
	t.Cleanup(cancel)
	select {
	case addr := <-listening:
		return &shadowSession{addr: addr, results: results, cancel: cancel}
	case result := <-results:
		cancel()
		t.Fatalf("shadow ended before listening: outcome=%+v err=%v", result.outcome, result.err)
		return nil
	case <-time.After(8 * time.Second):
		cancel()
		t.Fatal("shadow did not report its listener")
		return nil
	}
}

func shadowClient() *http.Client {
	return &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			Proxy:              nil,
			DisableCompression: true,
		},
	}
}

func shadowDo(t *testing.T, client *http.Client, addr, method, target string, headers map[string]string, body string) (int, []byte, http.Header) {
	t.Helper()
	req, err := http.NewRequest(method, "http://"+addr+target, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range headers {
		if strings.EqualFold(name, "host") {
			req.Host = value
			continue
		}
		req.Header.Set(name, value)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, target, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading %s %s: %v", method, target, err)
	}
	return resp.StatusCode, raw, resp.Header
}

func (s *shadowSession) finish(t *testing.T) ShadowOutcome {
	t.Helper()
	select {
	case result := <-s.results:
		if result.err != nil {
			t.Fatalf("shadow failed: %v (outcome %+v)", result.err, result.outcome)
		}
		return result.outcome
	case <-time.After(8 * time.Second):
		s.cancel()
		t.Fatal("shadow did not stop")
		return ShadowOutcome{}
	}
}

func TestShadowMatchesRelayedOriginalAndComparesRules(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeShadowUpstreamOK(w)
	}))
	defer upstream.Close()

	session := startShadowSession(t, ShadowOptions{
		Repo:     t.TempDir(),
		Build:    shadowBuild(t, "ok"),
		Upstream: strings.TrimPrefix(upstream.URL, "http://"),
		Requests: 1,
		Timeout:  5 * time.Second,
	})
	status, body, headers := shadowDo(t, shadowClient(), session.addr, "GET", "/same?x=1", nil, "")
	if status != 200 || string(body) != shadowOKBody || headers.Get("ETag") != `"upstream-etag"` {
		t.Fatalf("relayed original = %d %q etag=%q", status, body, headers.Get("ETag"))
	}
	outcome := session.finish(t)
	if outcome.Requests != 1 || outcome.Eligible != 1 || outcome.Selected != 1 ||
		outcome.Compared != 1 || outcome.Matched != 1 || outcome.OriginalErrors != 0 ||
		outcome.BuildErrors != 0 || len(outcome.Mismatches) != 0 {
		t.Fatalf("unexpected outcome: %+v", outcome)
	}
	if _, err := os.Stat(outcome.Log); !os.IsNotExist(err) {
		t.Fatalf("matched run wrote a mismatch log: %v", err)
	}
	if outcome.Inputs != "" {
		t.Fatalf("unexpected inputs path: %q", outcome.Inputs)
	}
}

func TestShadowRecordsRedactedMismatchAndKeepsSafeRequest(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Shadow", shadowUpstreamHeader)
		w.WriteHeader(200)
		_, _ = io.WriteString(w, `{"value":"`+shadowUpstreamSecret+`"}`)
	}))
	defer upstream.Close()

	repo := t.TempDir()
	session := startShadowSession(t, ShadowOptions{
		Repo:     repo,
		Build:    shadowBuild(t, "mismatch"),
		Upstream: strings.TrimPrefix(upstream.URL, "http://"),
		Requests: 1,
		Timeout:  5 * time.Second,
		Keep:     true,
	})
	target := "/orders?token=" + shadowQuerySecret
	status, body, _ := shadowDo(t, shadowClient(), session.addr, "POST", target, map[string]string{
		"Authorization": "Bearer " + shadowCredentialValue,
		"Cookie":        "sid=" + shadowCredentialValue,
		"X-Api-Key":     shadowCredentialValue,
		"X-Safe":        shadowKeptHeader,
		"Content-Type":  "text/plain",
		"Host":          "client.example.test",
	}, shadowRequestSecret)
	if status != 200 || !strings.Contains(string(body), shadowUpstreamSecret) {
		t.Fatalf("client did not receive the original: %d %q", status, body)
	}
	outcome := session.finish(t)
	if outcome.Requests != 1 || outcome.Selected != 1 || outcome.Compared != 1 ||
		outcome.Matched != 0 || len(outcome.Mismatches) != 1 {
		t.Fatalf("unexpected outcome: %+v", outcome)
	}
	failure := outcome.Mismatches[0]
	if failure.Case != "POST "+shadowHash(target) || len(failure.Problems) != 3 {
		t.Fatalf("unexpected failure: %+v", failure)
	}
	fields := []string{}
	for _, problem := range failure.Problems {
		fields = append(fields, problem.Field)
	}
	if strings.Join(fields, ",") != "status,header x-shadow,body" {
		t.Fatalf("mismatch fields = %v", fields)
	}
	if outcome.Inputs != filepath.Join(repo, Dir, ShadowDir, ShadowInputsFile) {
		t.Fatalf("inputs path = %q", outcome.Inputs)
	}

	mismatchRaw, err := os.ReadFile(outcome.Log)
	if err != nil {
		t.Fatalf("read mismatch log: %v", err)
	}
	for _, secret := range []string{
		shadowQuerySecret, shadowUpstreamSecret, shadowBuildSecret,
		shadowUpstreamHeader, shadowBuildHeader, shadowCredentialValue, shadowRequestSecret,
	} {
		if strings.Contains(string(mismatchRaw), secret) {
			t.Errorf("mismatch log leaked %q: %s", secret, mismatchRaw)
		}
	}
	var logged ShadowFailure
	if err := json.Unmarshal(bytes.TrimSpace(mismatchRaw), &logged); err != nil {
		t.Fatalf("mismatch line is not JSON: %v", err)
	}
	if logged.Case != failure.Case {
		t.Fatalf("logged case = %q, want %q", logged.Case, failure.Case)
	}

	inputRaw, err := os.ReadFile(outcome.Inputs)
	if err != nil {
		t.Fatalf("read inputs log: %v", err)
	}
	for _, secret := range []string{shadowCredentialValue, "Authorization", "Cookie", "X-Api-Key", "Host"} {
		if strings.Contains(string(inputRaw), secret) {
			t.Errorf("kept input contains credential marker %q: %s", secret, inputRaw)
		}
	}
	var kept ShadowInput
	if err := json.Unmarshal(bytes.TrimSpace(inputRaw), &kept); err != nil {
		t.Fatalf("kept input is not JSON: %v", err)
	}
	if kept.Method != "POST" || kept.Path != target || kept.Body != shadowRequestSecret {
		t.Fatalf("unexpected kept request: %+v", kept)
	}
	foundSafe := false
	for _, header := range kept.Headers {
		if strings.EqualFold(header.Name, "X-Safe") && header.Value == shadowKeptHeader {
			foundSafe = true
		}
	}
	if !foundSafe {
		t.Fatalf("kept input lost X-Safe: %+v", kept.Headers)
	}
}

func TestShadowOriginalFailureReturns502AndSkipsBuild(t *testing.T) {
	down, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	upstream := down.Addr().String()
	_ = down.Close()
	countPath := filepath.Join(t.TempDir(), "build-calls.log")
	session := startShadowSession(t, ShadowOptions{
		Repo:     t.TempDir(),
		Build:    shadowBuild(t, "ok", countPath),
		Upstream: upstream,
		Requests: 1,
		Timeout:  2 * time.Second,
	})
	status, _, _ := shadowDo(t, shadowClient(), session.addr, "GET", "/down", nil, "")
	if status != 502 {
		t.Fatalf("status = %d, want 502", status)
	}
	outcome := session.finish(t)
	if outcome.Requests != 1 || outcome.Selected != 1 || outcome.OriginalErrors != 1 ||
		outcome.BuildErrors != 0 || outcome.Compared != 0 || len(outcome.Mismatches) != 1 {
		t.Fatalf("unexpected outcome: %+v", outcome)
	}
	if outcome.Mismatches[0].Problems[0].Field != "original" {
		t.Fatalf("unexpected problems: %+v", outcome.Mismatches[0].Problems)
	}
	if _, err := os.Stat(countPath); !os.IsNotExist(err) {
		t.Fatalf("build received a request after the original failed: %v", err)
	}
}

func TestShadowBuildStartupFailureIsReported(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeShadowUpstreamOK(w)
	}))
	defer upstream.Close()
	started := time.Now()
	_, err := Shadow(ShadowOptions{
		Repo:     t.TempDir(),
		Build:    shadowBuild(t, "exit"),
		Upstream: strings.TrimPrefix(upstream.URL, "http://"),
		Requests: 1,
		Timeout:  2 * time.Second,
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "build exited before listening") {
		t.Fatalf("build startup error = %v", err)
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("build failure took %s, want a prompt exit", elapsed)
	}
}

func TestShadowBuildRequestFailureStillRelaysAndRecords(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, shadowOKBody)
	}))
	defer upstream.Close()
	session := startShadowSession(t, ShadowOptions{
		Repo:     t.TempDir(),
		Build:    shadowBuild(t, "buildfail"),
		Upstream: strings.TrimPrefix(upstream.URL, "http://"),
		Requests: 1,
		Timeout:  5 * time.Second,
	})
	status, body, _ := shadowDo(t, shadowClient(), session.addr, "GET", "/build-fails", nil, "")
	if status != 200 || string(body) != shadowOKBody {
		t.Fatalf("client did not receive the original: %d %q", status, body)
	}
	outcome := session.finish(t)
	if outcome.OriginalErrors != 0 || outcome.BuildErrors != 1 || outcome.Compared != 0 ||
		outcome.Matched != 0 || len(outcome.Mismatches) != 1 {
		t.Fatalf("unexpected outcome: %+v", outcome)
	}
	if outcome.Mismatches[0].Problems[0].Field != "response" {
		t.Fatalf("unexpected problems: %+v", outcome.Mismatches[0].Problems)
	}
}

func TestShadowSamplesReadMethodsAndWholePathSegments(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeShadowUpstreamOK(w)
	}))
	defer upstream.Close()
	countPath := filepath.Join(t.TempDir(), "build-calls.log")
	session := startShadowSession(t, ShadowOptions{
		Repo:        t.TempDir(),
		Build:       shadowBuild(t, "ok", countPath),
		Upstream:    strings.TrimPrefix(upstream.URL, "http://"),
		PathPrefix:  "/catalog",
		SampleEvery: 2,
		Requests:    5,
		Timeout:     5 * time.Second,
	})
	client := shadowClient()
	for _, request := range []struct {
		method string
		target string
	}{
		{"GET", "/catalog/a"},
		{"GET", "/catalogue/b"},
		{"GET", "/catalog/c?q=1"},
		{"POST", "/catalog"},
		{"HEAD", "/catalog/d"},
	} {
		status, _, _ := shadowDo(t, client, session.addr, request.method, request.target, nil, "")
		if status != 200 {
			t.Fatalf("%s %s status = %d", request.method, request.target, status)
		}
	}
	outcome := session.finish(t)
	if outcome.Requests != 5 || outcome.Eligible != 3 || outcome.Selected != 1 ||
		outcome.Compared != 1 || outcome.Matched != 1 || outcome.BuildErrors != 0 {
		t.Fatalf("unexpected outcome: %+v", outcome)
	}
	countRaw, err := os.ReadFile(countPath)
	if err != nil {
		t.Fatalf("read build call count: %v", err)
	}
	if got := strings.TrimSpace(string(countRaw)); got != "GET /catalog/c?q=1" {
		t.Fatalf("build received %q, want only the second eligible request", got)
	}
}

func TestShadowPathPrefixAloneSelectsEveryReadRequest(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeShadowUpstreamOK(w)
	}))
	defer upstream.Close()
	countPath := filepath.Join(t.TempDir(), "build-calls.log")
	session := startShadowSession(t, ShadowOptions{
		Repo:       t.TempDir(),
		Build:      shadowBuild(t, "ok", countPath),
		Upstream:   strings.TrimPrefix(upstream.URL, "http://"),
		PathPrefix: "/catalog/",
		Requests:   3,
		Timeout:    5 * time.Second,
	})
	client := shadowClient()
	for _, request := range []struct {
		method string
		target string
	}{
		{"GET", "/catalog"},
		{"GET", "/catalogue"},
		{"POST", "/catalog"},
	} {
		status, _, _ := shadowDo(t, client, session.addr, request.method, request.target, nil, "")
		if status != 200 {
			t.Fatalf("%s %s status = %d", request.method, request.target, status)
		}
	}
	outcome := session.finish(t)
	if outcome.Requests != 3 || outcome.Eligible != 1 || outcome.Selected != 1 ||
		outcome.Compared != 1 || outcome.Matched != 1 {
		t.Fatalf("unexpected outcome: %+v", outcome)
	}
	countRaw, err := os.ReadFile(countPath)
	if err != nil {
		t.Fatalf("read build call count: %v", err)
	}
	if got := strings.TrimSpace(string(countRaw)); got != "GET /catalog" {
		t.Fatalf("build received %q, want only GET /catalog", got)
	}
}

func TestShadowStartsSavedOriginalWithPort(t *testing.T) {
	repo := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	casesDir := filepath.Join(repo, Dir)
	if err := os.MkdirAll(casesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	meta, err := json.Marshal(map[string]any{
		"command": exe,
		"args":    []string{"-test.run=^TestShadowHelper$", "--", "ok"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(casesDir, "meta.json"), meta, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(casesDir, "cases.json"), []byte("[]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	session := startShadowSession(t, ShadowOptions{
		Repo:     repo,
		Build:    shadowBuild(t, "ok"),
		Requests: 1,
		Timeout:  5 * time.Second,
	})
	status, body, _ := shadowDo(t, shadowClient(), session.addr, "GET", "/saved-original", nil, "")
	if status != 200 || string(body) != shadowOKBody {
		t.Fatalf("saved original answer = %d %q", status, body)
	}
	outcome := session.finish(t)
	if outcome.Compared != 1 || outcome.Matched != 1 || outcome.OriginalErrors != 0 {
		t.Fatalf("unexpected outcome: %+v", outcome)
	}
}

func TestShadowUsesSavedRecordingTimeout(t *testing.T) {
	repo := t.TempDir()
	casesDir := filepath.Join(repo, Dir)
	if err := os.MkdirAll(casesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	config, err := json.Marshal(map[string]any{
		"schema":       ConfigSchema,
		"name":         "server",
		"run":          []string{"server"},
		"timeout_secs": 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(casesDir, ConfigFile), config, 0o644); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	started := time.Now()
	_, err = Shadow(ShadowOptions{
		Repo:     repo,
		Build:    shadowBuild(t, "slow"),
		Upstream: "127.0.0.1:1",
		Context:  ctx,
	}, nil)
	elapsed := time.Since(started)
	if err == nil || !strings.Contains(err.Error(), "within 1s") {
		t.Fatalf("shadow timeout = %v, want the saved one-second timeout", err)
	}
	if elapsed >= 2500*time.Millisecond {
		t.Fatalf("shadow used %s, want the saved one-second timeout instead of the default", elapsed)
	}
}

func TestShadowStartsSavedOriginalFromConfig(t *testing.T) {
	repo := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	casesDir := filepath.Join(repo, Dir)
	if err := os.MkdirAll(casesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	config, err := json.Marshal(map[string]any{
		"schema":       ConfigSchema,
		"name":         "server",
		"run":          []string{exe, "-test.run=^TestShadowHelper$", "--", "ok"},
		"timeout_secs": 5,
		"http":         map[string]any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(casesDir, ConfigFile), config, 0o644); err != nil {
		t.Fatal(err)
	}
	session := startShadowSession(t, ShadowOptions{
		Repo:     repo,
		Build:    shadowBuild(t, "ok"),
		Requests: 1,
		Timeout:  5 * time.Second,
	})
	status, body, _ := shadowDo(t, shadowClient(), session.addr, "GET", "/saved-config-original", nil, "")
	if status != 200 || string(body) != shadowOKBody {
		t.Fatalf("saved config original answer = %d %q", status, body)
	}
	outcome := session.finish(t)
	if outcome.Compared != 1 || outcome.Matched != 1 || outcome.OriginalErrors != 0 {
		t.Fatalf("unexpected outcome: %+v", outcome)
	}
}

func TestShadowEffectiveTimeout(t *testing.T) {
	for _, tc := range []struct {
		name    string
		option  time.Duration
		config  *Config
		want    time.Duration
		wantErr bool
	}{
		{"no recording keeps default", 0, nil, ShadowDefaultTimeout, false},
		{"saved timeout", 0, &Config{TimeoutSecs: 7}, 7 * time.Second, false},
		{"explicit option wins", 250 * time.Millisecond, &Config{TimeoutSecs: 7}, 250 * time.Millisecond, false},
		{"saved zero is rejected", 0, &Config{TimeoutSecs: 0}, 0, true},
		{"negative option", -time.Second, nil, 0, true},
		{"saved timeout overflow", 0, &Config{TimeoutSecs: ^uint64(0)}, 0, true},
	} {
		got, err := shadowEffectiveTimeout(tc.option, tc.config)
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Errorf("%s: timeout = %s, err = %v; want %s, error=%v", tc.name, got, err, tc.want, tc.wantErr)
		}
	}
}

func TestParseShadowFlagsAndJSON(t *testing.T) {
	cli, err := ParseShadowFlags([]string{
		"repo", "--build", `python3 -I "server path.py"`,
		"--upstream", "127.0.0.1:3000", "--listen", "8080",
		"--path-prefix", "/catalog", "--sample-every", "20",
		"--requests", "1000", "--timeout", "1.5", "--keep", "--json",
	})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cli.Repo != "repo" || cli.Build != `python3 -I "server path.py"` ||
		cli.Upstream != "127.0.0.1:3000" || cli.Listen != 8080 ||
		cli.PathPrefix != "/catalog" || cli.SampleEvery != 20 || cli.Requests != 1000 ||
		cli.Timeout != 1500*time.Millisecond || !cli.Keep || !cli.JSON {
		t.Fatalf("unexpected cli: %+v", cli)
	}
	defaults, err := ParseShadowFlags([]string{"--build=server"})
	if err != nil {
		t.Fatalf("default parse: %v", err)
	}
	if defaults.Repo != "." || defaults.Timeout != ShadowDefaultTimeout || defaults.TimeoutSet || defaults.Listen != 0 ||
		defaults.SampleEvery != 0 || defaults.Requests != 0 || defaults.Keep || defaults.JSON {
		t.Fatalf("unexpected defaults: %+v", defaults)
	}
	if got := defaults.shadowOptions().Timeout; got != 0 {
		t.Fatalf("omitted --timeout reached backend as %s; want zero to select the saved recording timeout", got)
	}
	if !cli.TimeoutSet || cli.shadowOptions().Timeout != 1500*time.Millisecond {
		t.Fatalf("explicit --timeout was not forwarded: %+v", cli.shadowOptions())
	}
	interleaved, err := ParseShadowFlags([]string{"--build", "server", "repo2", "--timeout=250ms"})
	if err != nil || interleaved.Repo != "repo2" || interleaved.Timeout != 250*time.Millisecond {
		t.Fatalf("interleaved parse: %+v, %v", interleaved, err)
	}
	bad := [][]string{
		{}, {"--build"}, {"--build", ""}, {"--build", "a", "--listen", "-1"},
		{"--build", "a", "--listen", "65536"}, {"--build", "a", "--listen", "nope"},
		{"--build", "a", "--path-prefix", "catalog"},
		{"--build", "a", "--path-prefix", "/a?b"},
		{"--build", "a", "--path-prefix", "/a b"},
		{"--build", "a", "--path-prefix", ""},
		{"--build", "a", "--sample-every", "0"},
		{"--build", "a", "--sample-every", "-1"},
		{"--build", "a", "--requests", "0"},
		{"--build", "a", "--requests", "-1"},
		{"--build", "a", "--timeout", "0"},
		{"--build", "a", "--timeout", "NaN"},
		{"--build", "a", "--upstream", ""},
		{"--build", "a", "--upstream", "nohost"},
		{"--build", "a", "--upstream", "host:0"},
		{"--build", "a", "--keep=maybe"}, {"--build", "a", "--json=maybe"},
		{"--build", "a", "repo1", "repo2"}, {"--build", "a", "--unknown", "x"},
	}
	for _, args := range bad {
		if _, err := ParseShadowFlags(args); err == nil {
			t.Errorf("ParseShadowFlags(%q) succeeded, want error", args)
		}
	}

	outcome := ShadowOutcome{
		Requests: 1, Mismatches: []ShadowFailure{{
			Case: "GET " + shadowHash("/secret"), Args: []string{"GET", shadowHash("/secret")},
			Problems: []ShadowProblem{{Field: "body", Shape: "differs"}},
		}},
		Log: "shadow/mismatches.jsonl",
	}
	raw, err := outcome.JSON()
	if err != nil || !json.Valid(raw) {
		t.Fatalf("outcome JSON: %s, %v", raw, err)
	}
	if !strings.Contains(string(raw), `"mismatches"`) || !strings.Contains(string(raw), `"compared"`) {
		t.Fatalf("outcome JSON missing fields: %s", raw)
	}
	if strings.Contains(string(raw), "/secret") {
		t.Fatalf("outcome JSON leaked the request target: %s", raw)
	}
}

func TestShadowEligibility(t *testing.T) {
	request := func(method, target string) *wireRequest {
		return &wireRequest{Method: method, Target: target}
	}
	for _, tc := range []struct {
		name     string
		req      *wireRequest
		prefix   string
		sampling bool
		want     bool
	}{
		{"no sampling includes writes", request("POST", "/catalog"), "", false, true},
		{"prefix exact", request("GET", "/catalog"), "/catalog", true, true},
		{"prefix child", request("GET", "/catalog/a"), "/catalog", true, true},
		{"prefix query ignored", request("GET", "/catalog?a=/catalog"), "/catalog", true, true},
		{"prefix sibling stays out", request("GET", "/catalogue"), "/catalog", true, false},
		{"query cannot select", request("GET", "/other?next=/catalog"), "/catalog", true, false},
		{"sampling limits methods", request("POST", "/catalog"), "/catalog", true, false},
		{"HEAD is a read", request("HEAD", "/catalog"), "/catalog", true, true},
		{"OPTIONS is a read", request("OPTIONS", "/catalog"), "/catalog", true, true},
		{"no prefix reads all paths", request("GET", "/other"), "", true, true},
		{"root prefix includes all paths", request("GET", "/other"), "/", true, true},
	} {
		if got := shadowEligible(tc.req, tc.prefix, tc.sampling); got != tc.want {
			t.Errorf("%s: eligible = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestShadowRejectsUnsafeBuildCommand(t *testing.T) {
	for _, build := range []string{`'unterminated`, `./server | cat`, `./server && cat`} {
		_, err := Shadow(ShadowOptions{
			Repo:     t.TempDir(),
			Build:    build,
			Upstream: "127.0.0.1:1",
		}, nil)
		if err == nil {
			t.Errorf("build %q was accepted, want shell parsing error", build)
		}
	}
}

func TestRunShadowCLI(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeShadowUpstreamOK(w)
	}))
	defer upstream.Close()
	reserved, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := reserved.Addr().(*net.TCPAddr).Port
	_ = reserved.Close()
	repo := t.TempDir()
	results := make(chan shadowSessionResult, 1)
	go func() {
		outcome, runErr := RunShadowCLI([]string{
			repo,
			"--build", shadowBuild(t, "ok"),
			"--upstream", strings.TrimPrefix(upstream.URL, "http://"),
			"--listen", strconv.Itoa(port),
			"--requests", "1",
			"--timeout", "5",
			"--json",
		})
		results <- shadowSessionResult{outcome: outcome, err: runErr}
	}()
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	deadline := time.Now().Add(5 * time.Second)
	for {
		conn, dialErr := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("RunShadowCLI did not start listening")
		}
		time.Sleep(20 * time.Millisecond)
	}
	status, body, _ := shadowDo(t, shadowClient(), addr, "GET", "/cli", nil, "")
	if status != 200 || string(body) != shadowOKBody {
		t.Fatalf("relayed original = %d %q", status, body)
	}
	select {
	case result := <-results:
		if result.err != nil {
			t.Fatalf("RunShadowCLI: %v", result.err)
		}
		if result.outcome.Requests != 1 || result.outcome.Matched != 1 {
			t.Fatalf("unexpected outcome: %+v", result.outcome)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("RunShadowCLI did not stop")
	}
}
