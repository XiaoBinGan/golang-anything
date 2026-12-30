package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type httpReplayTestFixture struct {
	method          string
	path            string
	requestBody     string
	requestHeaders  map[string]string
	status          int
	responseHeaders map[string]string
	optionalHeaders []string
	responseBody    string
}

func writeHTTPReplayTestManifest(t *testing.T, repo string, fixtures []string) {
	t.Helper()
	casesDir := filepath.Join(repo, Dir)
	if err := os.MkdirAll(casesDir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.MarshalIndent(map[string]any{
		"http": map[string]any{"fixtures": fixtures},
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(casesDir, "golang-anything.json"), append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeHTTPReplayTestFixture(t *testing.T, repo, name string, fixture httpReplayTestFixture) {
	t.Helper()
	httpDir := filepath.Join(repo, Dir, HTTPDir)
	if err := os.MkdirAll(httpDir, 0o700); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString("[request]\n")
	fmt.Fprintf(&b, "method = %s\n", tomlQuote(fixture.method))
	fmt.Fprintf(&b, "path = %s\n", tomlQuote(fixture.path))
	if fixture.requestBody != "" {
		fmt.Fprintf(&b, "body = %s\n", tomlQuote(fixture.requestBody))
	}
	if len(fixture.requestHeaders) > 0 {
		b.WriteString("\n[request.headers]\n")
		for _, key := range sortedHTTPReplayTestKeys(fixture.requestHeaders) {
			fmt.Fprintf(&b, "%s = %s\n", tomlQuote(strings.ToLower(key)), tomlQuote(fixture.requestHeaders[key]))
		}
	}
	b.WriteString("\n[response]\n")
	fmt.Fprintf(&b, "status = %d\n", fixture.status)
	optional := fixture.optionalHeaders
	if optional == nil {
		optional = []string{}
	}
	quotedOptional := make([]string, 0, len(optional))
	for _, header := range optional {
		quotedOptional = append(quotedOptional, tomlQuote(strings.ToLower(header)))
	}
	fmt.Fprintf(&b, "optional_headers = [%s]\n", strings.Join(quotedOptional, ", "))
	if len(fixture.responseHeaders) > 0 {
		b.WriteString("\n[response.headers]\n")
		for _, key := range sortedHTTPReplayTestKeys(fixture.responseHeaders) {
			fmt.Fprintf(&b, "%s = %s\n", tomlQuote(strings.ToLower(key)), tomlQuote(fixture.responseHeaders[key]))
		}
	}
	if err := os.WriteFile(filepath.Join(httpDir, name+".toml"), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(httpDir, name+".body"), []byte(fixture.responseBody), 0o600); err != nil {
		t.Fatal(err)
	}
}

func sortedHTTPReplayTestKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func httpReplayTestBuild(t *testing.T, mode string) string {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"env", "GA_HTTP_REPLAY_HELPER=1"}
	if mode == "journal" {
		args = append(args, "GA_HTTP_REPLAY_HELPER_JOURNAL=1")
	} else if mode != "" {
		args = append(args, "GA_HTTP_REPLAY_HELPER_MODE="+mode)
	}
	args = append(args, httpReplayTestQuote(executable), "-test.run=^TestHTTPReplayHelperProcess$")
	return strings.Join(args, " ")
}

func httpReplayTestQuote(value string) string {
	if value != "" && !strings.ContainsAny(value, " \t'\"\\#|&;<>`") {
		return value
	}
	return strconv.Quote(value)
}

func httpReplayTestResponseHeaders(contentType string) map[string]string {
	return map[string]string{"content-type": contentType}
}

func writeHTTPReplayCaptureManifest(t *testing.T, repo string, recorded []string, timeoutSecs int) {
	t.Helper()
	casesDir := filepath.Join(repo, Dir)
	if err := os.MkdirAll(casesDir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.MarshalIndent(map[string]any{
		"schema":       "golang-anything.config.v1",
		"name":         "capture",
		"timeout_secs": timeoutSecs,
		"http":         map[string]any{},
		"recorded":     recorded,
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(casesDir, "golang-anything.json"), append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestHTTPReplayManifestReadsCaptureMetadata(t *testing.T) {
	repo := t.TempDir()
	writeHTTPReplayCaptureManifest(t, repo, []string{
		"capture-0000000002",
		"http/capture-0000000001.toml",
	}, 7)
	manifest, err := loadHTTPReplayManifest(ConfigPath(repo))
	if err != nil {
		t.Fatal(err)
	}
	if manifest.timeout != 7*time.Second {
		t.Fatalf("timeout=%v, want 7s", manifest.timeout)
	}
	want := []string{"capture-0000000002.toml", "capture-0000000001.toml"}
	if names, err := httpReplayFixtureNames(CasesDir(repo), manifest); err != nil ||
		!reflect.DeepEqual(names, want) {
		t.Fatalf("fixture names=%v err=%v, want %v", names, err, want)
	}

	// The HTTP-specific timeout field remains the more precise override.
	casesDir := filepath.Join(repo, Dir)
	raw, err := json.Marshal(map[string]any{
		"timeout_secs": 7,
		"timeout":      "1500ms",
		"http":         map[string]any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(casesDir, "explicit.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	manifest, err = loadHTTPReplayManifest(path)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.timeout != 1500*time.Millisecond {
		t.Fatalf("explicit timeout=%v, want 1500ms", manifest.timeout)
	}

	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"null timeout", `{"timeout_secs":null}`},
		{"negative timeout", `{"timeout_secs":-1}`},
		{"fractional timeout", `{"timeout_secs":1.5}`},
		{"overflowing timeout", `{"timeout_secs":18446744073709551615}`},
		{"null recorded", `{"recorded":null}`},
		{"recorded is not a list", `{"recorded":"capture-0000000001"}`},
		{"recorded path escapes", `{"recorded":["../capture-0000000001"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "golang-anything.json")
			if err := os.WriteFile(path, []byte(tc.raw), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := loadHTTPReplayManifest(path); err == nil {
				t.Fatalf("manifest %s loaded", tc.raw)
			}
		})
	}
}

func TestHTTPReplayUsesCapturedRecordedList(t *testing.T) {
	repo := t.TempDir()
	writeHTTPReplayCaptureManifest(t, repo, []string{"capture-0000000002"}, 5)
	writeHTTPReplayTestFixture(t, repo, "capture-0000000001", httpReplayTestFixture{
		method: "GET",
		path:   "/bad-body",
		status: http.StatusOK,
		responseHeaders: map[string]string{
			"content-type": "text/plain; charset=utf-8",
			"x-stable":     "yes",
		},
		responseBody: "expected",
	})
	writeHTTPReplayTestFixture(t, repo, "capture-0000000002", httpReplayTestFixture{
		method: "GET",
		path:   "/equiv",
		status: http.StatusOK,
		responseHeaders: map[string]string{
			"content-type":  "text/plain; charset=UTF-8",
			"x-stable":      "yes",
			"etag":          "[..]",
			"last-modified": "[..]",
		},
		optionalHeaders: []string{"x-request-id"},
		responseBody:    "hello",
	})
	outcome, err := ReplayHTTP(repo, HTTPReplayOptions{
		Build:        httpReplayTestBuild(t, ""),
		ReadyTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("ReplayHTTP: %v", err)
	}
	if outcome.Cases != 1 || outcome.Passed != 1 || len(outcome.Failed) != 0 {
		t.Fatalf("outcome: %+v", outcome)
	}
}

func TestHTTPReplayUsesCapturedTimeoutSecs(t *testing.T) {
	repo := t.TempDir()
	writeHTTPReplayCaptureManifest(t, repo, []string{"capture-0000000001"}, 1)
	writeHTTPReplayTestFixture(t, repo, "capture-0000000001", httpReplayTestFixture{
		method:       "GET",
		path:         "/slow",
		status:       http.StatusOK,
		responseBody: "late",
	})
	outcome, err := ReplayHTTP(repo, HTTPReplayOptions{
		Build:        httpReplayTestBuild(t, ""),
		ReadyTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("ReplayHTTP: %v", err)
	}
	if outcome.Cases != 1 || outcome.Passed != 0 || len(outcome.Failed) != 1 ||
		!strings.Contains(outcome.Failed[0], "timeout") {
		t.Fatalf("outcome: %+v", outcome)
	}
}

func TestHTTPReplayHTTPSuccessInOrder(t *testing.T) {
	repo := t.TempDir()
	writeHTTPReplayTestManifest(t, repo, []string{
		"http/capture-0000000001.toml",
		"http/capture-0000000002.toml",
	})
	writeHTTPReplayTestFixture(t, repo, "capture-0000000001", httpReplayTestFixture{
		method: "GET",
		path:   "/step1",
		status: http.StatusNoContent,
	})
	writeHTTPReplayTestFixture(t, repo, "capture-0000000002", httpReplayTestFixture{
		method:          "POST",
		path:            "/create",
		requestBody:     "payload\nline2",
		requestHeaders:  map[string]string{"X-Test": "yes"},
		status:          http.StatusCreated,
		responseHeaders: map[string]string{"content-type": "text/plain; charset=utf-8", "x-echo": "yes"},
		responseBody:    "created",
	})
	outcome, err := ReplayHTTP(repo, HTTPReplayOptions{
		Build:        httpReplayTestBuild(t, ""),
		Timeout:      5 * time.Second,
		ReadyTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("ReplayHTTP: %v", err)
	}
	if outcome.Cases != 2 || outcome.Passed != 2 || len(outcome.Failed) != 0 {
		t.Fatalf("outcome: %+v", outcome)
	}
	if outcome.Dir != filepath.Join(repo, Dir) {
		t.Fatalf("outcome dir: %q", outcome.Dir)
	}
}

func TestHTTPReplayHTTPHeaderEquivalence(t *testing.T) {
	repo := t.TempDir()
	writeHTTPReplayTestManifest(t, repo, []string{"http/capture-0000000001.toml"})
	writeHTTPReplayTestFixture(t, repo, "capture-0000000001", httpReplayTestFixture{
		method: "GET",
		path:   "/equiv",
		status: http.StatusOK,
		responseHeaders: map[string]string{
			"content-type":  "Text/Plain; Charset=UTF-8",
			"etag":          "[..]",
			"last-modified": "[..]",
			"x-stable":      "yes",
		},
		responseBody: "hello",
	})
	outcome, err := ReplayHTTP(repo, HTTPReplayOptions{
		Build:        httpReplayTestBuild(t, ""),
		Timeout:      5 * time.Second,
		ReadyTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("ReplayHTTP: %v", err)
	}
	if outcome.Cases != 1 || outcome.Passed != 1 || len(outcome.Failed) != 0 {
		t.Fatalf("outcome: %+v", outcome)
	}
}

func TestHTTPReplayHTTPDifferences(t *testing.T) {
	baseFixture := func(path string) httpReplayTestFixture {
		return httpReplayTestFixture{
			method:          "GET",
			path:            path,
			status:          http.StatusOK,
			responseHeaders: map[string]string{"content-type": "text/plain; charset=utf-8", "x-stable": "yes"},
			responseBody:    "hello",
		}
	}
	tests := []struct {
		name    string
		fixture httpReplayTestFixture
		want    string
	}{
		{
			name: "body",
			fixture: func() httpReplayTestFixture {
				f := baseFixture("/bad-body")
				f.responseBody = "expected"
				return f
			}(),
			want: "body differs",
		},
		{
			name: "status",
			fixture: func() httpReplayTestFixture {
				f := baseFixture("/bad-status")
				f.responseBody = "hello"
				return f
			}(),
			want: "status: got 503, want 200",
		},
		{
			name:    "header value",
			fixture: baseFixture("/bad-header"),
			want:    `header "x-stable" differs`,
		},
		{
			name: "unexpected header",
			fixture: func() httpReplayTestFixture {
				f := baseFixture("/extra-header")
				delete(f.responseHeaders, "x-stable")
				return f
			}(),
			want: `unexpected header "x-extra"`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			repo := t.TempDir()
			if test.name == "unexpected header" {
				// Extra response headers are only checked for cases app record wrote.
				writeHTTPReplayCaptureManifest(t, repo, []string{"capture-0000000001.toml"}, 5)
			} else {
				writeHTTPReplayTestManifest(t, repo, []string{"http/capture-0000000001.toml"})
			}
			writeHTTPReplayTestFixture(t, repo, "capture-0000000001", test.fixture)
			outcome, err := ReplayHTTP(repo, HTTPReplayOptions{
				Build:        httpReplayTestBuild(t, ""),
				Timeout:      5 * time.Second,
				ReadyTimeout: 5 * time.Second,
			})
			if err != nil {
				t.Fatalf("ReplayHTTP: %v", err)
			}
			if outcome.Cases != 1 || outcome.Passed != 0 || len(outcome.Failed) != 1 {
				t.Fatalf("outcome: %+v", outcome)
			}
			if !strings.Contains(outcome.Failed[0], test.want) {
				t.Fatalf("failure %q does not contain %q", outcome.Failed[0], test.want)
			}
		})
	}
}

func TestHTTPReplayContentTypeMediaTypeEquivalence(t *testing.T) {
	same := []struct {
		expected string
		actual   string
	}{
		{"application/json; charset=utf-8", "application/json"},
		{"application/json", "application/json;charset=UTF-8"},
		{"Text/HTML;Charset=UTF-8", "text/html; charset=utf-8"},
		{`text/plain; charset="utf-8"`, "text/plain;charset=utf-8"},
		{"multipart/form-data; boundary=x; charset=utf-8", "multipart/form-data; charset=utf-8; boundary=x"},
		{"application/problem+json; charset=utf-8", "application/problem+json"},
		{`text/plain; profile="a\"b"; charset=utf-8`, `text/plain;charset=UTF-8;profile="a\"b"`},
		{`text/plain; profile="a\\b"`, `text/plain; profile="a\\b" `},
		{`text/plain; profile="a\b"`, `text/plain; profile=ab`},
		{`text/plain; profile="a\\b"`, `text/plain; profile=a\b`},
	}
	for _, tc := range same {
		if got := equivalentHTTPContentType(tc.expected, tc.actual); !got {
			t.Errorf("equivalentHTTPContentType(%q, %q) = false, want true", tc.expected, tc.actual)
		}
	}
	different := []struct {
		expected string
		actual   string
	}{
		{"text/html; charset=utf-8", "text/plain; charset=utf-8"},
		{"text/plain; charset=utf-8", "text/plain"},
		{"text/plain; charset=utf-8", "text/plain; charset=latin1"},
		{"multipart/form-data; boundary=X", "multipart/form-data; boundary=x"},
		{"application/json; charset=latin1", "application/json"},
		{`text/plain; profile="a; charset=utf-8"`, `text/plain; profile="a"; charset=utf-8`},
		{`text/plain; profile="a\"; charset=utf-8"`, `text/plain; profile="a\\"; charset=utf-8`},
		{`text/plain; profile="a\b"`, `text/plain; profile="a\\b"`},
	}
	for _, tc := range different {
		if got := equivalentHTTPContentType(tc.expected, tc.actual); got {
			t.Errorf("equivalentHTTPContentType(%q, %q) = true, want false", tc.expected, tc.actual)
		}
	}
}

func TestHTTPReplayPreservesAsteriskFormOptionsTarget(t *testing.T) {
	repo := t.TempDir()
	writeHTTPReplayTestManifest(t, repo, []string{"http/capture-0000000001.toml"})
	writeHTTPReplayTestFixture(t, repo, "capture-0000000001", httpReplayTestFixture{
		method: "OPTIONS",
		path:   "*",
		status: http.StatusOK,
	})
	outcome, err := ReplayHTTP(repo, HTTPReplayOptions{
		Build:        httpReplayTestBuild(t, ""),
		Timeout:      5 * time.Second,
		ReadyTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("ReplayHTTP: %v", err)
	}
	if outcome.Cases != 1 || outcome.Passed != 1 || len(outcome.Failed) != 0 {
		t.Fatalf("outcome: %+v", outcome)
	}
}

func TestHTTPReplayMissingFixture(t *testing.T) {
	tests := []struct {
		name      string
		writeTOML bool
		want      string
	}{
		{name: "toml", writeTOML: false, want: "missing fixture"},
		{name: "body", writeTOML: true, want: "recording"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			repo := t.TempDir()
			if test.writeTOML {
				writeHTTPReplayCaptureManifest(t, repo, []string{"capture-0000000001"}, 5)
			} else {
				writeHTTPReplayTestManifest(t, repo, []string{"http/capture-0000000001.toml"})
			}
			if test.writeTOML {
				writeHTTPReplayTestFixture(t, repo, "capture-0000000001", httpReplayTestFixture{
					method:       "GET",
					path:         "/ok",
					status:       http.StatusOK,
					responseBody: "hello",
				})
				bodyPath := filepath.Join(repo, Dir, HTTPDir, "capture-0000000001.body")
				if err := os.Remove(bodyPath); err != nil {
					t.Fatal(err)
				}
			}
			outcome, err := ReplayHTTP(repo, HTTPReplayOptions{
				Build:        httpReplayTestBuild(t, ""),
				Timeout:      5 * time.Second,
				ReadyTimeout: 5 * time.Second,
			})
			if err != nil {
				t.Fatalf("ReplayHTTP: %v", err)
			}
			if outcome.Cases != 1 || outcome.Passed != 0 || len(outcome.Failed) != 1 {
				t.Fatalf("outcome: %+v", outcome)
			}
			if !strings.Contains(outcome.Failed[0], test.want) {
				t.Fatalf("failure %q does not contain %q", outcome.Failed[0], test.want)
			}
		})
	}
}

func TestHTTPReplayBuildFailure(t *testing.T) {
	repo := t.TempDir()
	writeHTTPReplayTestManifest(t, repo, []string{"http/capture-0000000001.toml"})
	writeHTTPReplayTestFixture(t, repo, "capture-0000000001", httpReplayTestFixture{
		method:       "GET",
		path:         "/ok",
		status:       http.StatusOK,
		responseBody: "hello",
	})
	outcome, err := ReplayHTTP(repo, HTTPReplayOptions{
		Build:        httpReplayTestBuild(t, "exit"),
		Timeout:      5 * time.Second,
		ReadyTimeout: 5 * time.Second,
	})
	if err == nil {
		t.Fatal("ReplayHTTP succeeded with a failing build command")
	}
	if !strings.Contains(err.Error(), "build command exited before listening") {
		t.Fatalf("unexpected build error: %v", err)
	}
	if !strings.Contains(err.Error(), "build boom") {
		t.Fatalf("build stderr missing from error: %v", err)
	}
	if outcome.Passed != 0 {
		t.Fatalf("outcome: %+v", outcome)
	}
}

func TestHTTPReplayRequestTimeout(t *testing.T) {
	repo := t.TempDir()
	writeHTTPReplayTestManifest(t, repo, []string{"http/capture-0000000001.toml"})
	writeHTTPReplayTestFixture(t, repo, "capture-0000000001", httpReplayTestFixture{
		method:       "GET",
		path:         "/slow",
		status:       http.StatusOK,
		responseBody: "late",
	})
	outcome, err := ReplayHTTP(repo, HTTPReplayOptions{
		Build:        httpReplayTestBuild(t, ""),
		Timeout:      150 * time.Millisecond,
		ReadyTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("ReplayHTTP: %v", err)
	}
	if outcome.Cases != 1 || outcome.Passed != 0 || len(outcome.Failed) != 1 {
		t.Fatalf("outcome: %+v", outcome)
	}
	if !strings.Contains(outcome.Failed[0], "timeout") {
		t.Fatalf("failure %q does not mention timeout", outcome.Failed[0])
	}
}

// TestHTTPReplayHelperProcess is both a normal no-op test and the local server
// process launched by ReplayHTTP's build command in these tests.
func TestHTTPReplayHelperProcess(t *testing.T) {
	if os.Getenv("GA_HTTP_REPLAY_HELPER") != "1" {
		return
	}
	mode := os.Getenv("GA_HTTP_REPLAY_HELPER_MODE")
	if mode == "exit" {
		fmt.Fprintln(os.Stderr, "build boom")
		os.Exit(7)
	}
	if strings.HasPrefix(mode, "flow") {
		if err := os.WriteFile("flow-started", []byte("started\n"), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	}
	port := os.Getenv("PORT")
	if port == "" {
		fmt.Fprintln(os.Stderr, "PORT was not injected")
		os.Exit(2)
	}
	journalPath := os.Getenv("GOLANG_ANYTHING_FALLBACK_JOURNAL")
	if os.Getenv("GA_HTTP_REPLAY_HELPER_JOURNAL") == "1" {
		if journalPath == "" {
			fmt.Fprintln(os.Stderr, "fallback journal was not injected")
			os.Exit(2)
		}
		if err := os.WriteFile(journalPath, nil, 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	}
	var step atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/step1", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		step.Store(1)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/create", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if step.Load() != 1 || r.Method != http.MethodPost || string(body) != "payload\nline2" || r.Header.Get("X-Test") != "yes" {
			w.WriteHeader(http.StatusConflict)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Echo", "yes")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, "created")
	})
	mux.HandleFunc("/equiv", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=UTF-8")
		w.Header().Set("ETag", fmt.Sprintf(`"etag-%d"`, time.Now().UnixNano()))
		w.Header().Set("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
		w.Header().Set("X-Stable", "yes")
		w.Header().Set("X-Request-ID", fmt.Sprintf("request-%d", time.Now().UnixNano()))
		if mode == "trace" {
			w.Header().Set("Traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
			w.Header().Set("Tracestate", "vendor=value")
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "hello")
	})
	writeBody := func(status int, contentType, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("X-Stable", "yes")
			if status == http.StatusBadGateway {
				w.WriteHeader(status)
				return
			}
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}
	}
	mux.HandleFunc("/dynamic", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-At", "2026-12-25T11:00:00+08:00")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "at 2026-12-25T11:00:00+08:00")
	})
	mux.HandleFunc("/journal-ok", writeBody(http.StatusOK, "text/plain; charset=utf-8", "ok"))
	mux.HandleFunc("/echo-body", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	})
	mux.HandleFunc("/no-body", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/outbound", func(w http.ResponseWriter, r *http.Request) {
		response, err := http.Get("http://example.test/effect")
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/journal-fallback", func(w http.ResponseWriter, r *http.Request) {
		file, err := os.OpenFile(journalPath, os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = file.WriteString("{\"kind\":\"http\"}\n")
		_ = file.Close()
		writeBody(http.StatusOK, "text/plain; charset=utf-8", "fallback")(w, r)
	})
	mux.HandleFunc("/bad-body", writeBody(http.StatusOK, "text/plain; charset=utf-8", "wrong"))
	mux.HandleFunc("/bad-status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Stable", "yes")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, "hello")
	})
	mux.HandleFunc("/bad-header", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Stable", "no")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "hello")
	})
	mux.HandleFunc("/extra-header", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Stable", "yes")
		w.Header().Set("X-Extra", "new")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "hello")
	})
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "late")
		}
	})
	writeFlowJSON := func(w http.ResponseWriter, status int, body string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
	mux.HandleFunc("/flow/items", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeFlowJSON(w, http.StatusMethodNotAllowed, `{}`)
			return
		}
		writeFlowJSON(w, http.StatusCreated, `{"id":"item-1","state":"open"}`)
	})
	mux.HandleFunc("/flow/items/", func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/flow/items/")
		switch rest {
		case "item-1":
			if r.Method != http.MethodGet {
				writeFlowJSON(w, http.StatusMethodNotAllowed, `{}`)
				return
			}
			id := "item-1"
			status := http.StatusOK
			if mode == "flow-wrong-ref" {
				id = "another-item"
			}
			if mode == "flow-wrong-status" {
				status = http.StatusInternalServerError
			}
			writeFlowJSON(w, status, fmt.Sprintf(`{"id":%q,"state":"open"}`, id))
		case "item-1/close":
			if r.Method != http.MethodPost {
				writeFlowJSON(w, http.StatusMethodNotAllowed, `{}`)
				return
			}
			writeFlowJSON(w, http.StatusOK, `{"accepted":true}`)
		case "item-1/delete":
			if r.Method != http.MethodPost {
				writeFlowJSON(w, http.StatusMethodNotAllowed, `{}`)
				return
			}
			if err := os.WriteFile("flow-deleted", []byte("deleted\n"), 0o600); err != nil {
				writeFlowJSON(w, http.StatusInternalServerError, `{}`)
				return
			}
			writeFlowJSON(w, http.StatusOK, `{"deleted":true}`)
		default:
			writeFlowJSON(w, http.StatusNotFound, `{}`)
		}
	})
	server := &http.Server{
		Addr:    net.JoinHostPort("127.0.0.1", port),
		Handler: mux,
	}
	if err := server.ListenAndServe(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func TestHTTPReplayReportsFallbackJournalEvidence(t *testing.T) {
	repo := t.TempDir()
	writeHTTPReplayTestManifest(t, repo, []string{
		"http/capture-0000000001.toml",
		"http/capture-0000000002.toml",
	})
	for _, tc := range []struct {
		name, path, body string
	}{
		{"capture-0000000001", "/journal-ok", "ok"},
		{"capture-0000000002", "/journal-fallback", "fallback"},
	} {
		writeHTTPReplayTestFixture(t, repo, tc.name, httpReplayTestFixture{
			method:          "GET",
			path:            tc.path,
			status:          http.StatusOK,
			responseHeaders: map[string]string{"content-type": "text/plain; charset=utf-8", "x-stable": "yes"},
			responseBody:    tc.body,
		})
	}
	inherited := filepath.Join(t.TempDir(), "inherited.log")
	t.Setenv("GOLANG_ANYTHING_FALLBACK_JOURNAL", inherited)
	outcome, err := ReplayHTTP(repo, HTTPReplayOptions{
		Build:        httpReplayTestBuild(t, "journal"),
		Timeout:      5 * time.Second,
		ReadyTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("ReplayHTTP: %v", err)
	}
	if outcome.Cases != 2 || outcome.Passed != 2 || len(outcome.Failed) != 0 {
		t.Fatalf("outcome: %+v", outcome)
	}
	if len(outcome.Notes) != 1 || !strings.Contains(outcome.Notes[0], "http/capture-0000000002.toml: fell back to the original") {
		t.Fatalf("fallback notes = %v", outcome.Notes)
	}
	if strings.Contains(strings.Join(outcome.Notes, "\n"), "capture-0000000001") {
		t.Fatalf("a non-fallback case was reported: %v", outcome.Notes)
	}
	if _, err := os.Stat(inherited); !os.IsNotExist(err) {
		t.Fatalf("inherited journal path was used: %v", err)
	}
}
