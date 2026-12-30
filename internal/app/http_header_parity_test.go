package app

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func writeHTTPReplayLegacyFixture(t *testing.T, repo, name, method, path string, status int, headers map[string]string, body string) {
	t.Helper()
	httpDir := filepath.Join(repo, Dir, HTTPDir)
	if err := os.MkdirAll(httpDir, 0o700); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString("[request]\n")
	b.WriteString("method = " + tomlQuote(method) + "\n")
	b.WriteString("path = " + tomlQuote(path) + "\n")
	b.WriteString("\n[response]\n")
	b.WriteString("status = " + strconv.Itoa(status) + "\n")
	if len(headers) > 0 {
		b.WriteString("\n[response.headers]\n")
		for _, key := range sortedHTTPReplayTestKeys(headers) {
			b.WriteString(tomlQuote(strings.ToLower(key)) + " = " + tomlQuote(headers[key]) + "\n")
		}
	}
	if err := os.WriteFile(filepath.Join(httpDir, name+".toml"), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(httpDir, name+".body"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func replayHTTPHeaderFixture(t *testing.T, repo, mode string) *Outcome {
	t.Helper()
	outcome, err := ReplayHTTP(repo, HTTPReplayOptions{
		Build:        httpReplayTestBuild(t, mode),
		Timeout:      5 * time.Second,
		ReadyTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("ReplayHTTP: %v", err)
	}
	return &outcome
}

func TestHTTPReplayChecksUnexpectedHeadersOnlyForRecordedCases(t *testing.T) {
	repo := t.TempDir()
	writeHTTPReplayTestManifest(t, repo, []string{"http/capture-0000000001.toml"})
	writeHTTPReplayTestFixture(t, repo, "capture-0000000001", httpReplayTestFixture{
		method: "GET",
		path:   "/extra-header",
		status: 200,
		responseHeaders: map[string]string{
			"content-type": "text/plain; charset=utf-8",
			"x-stable":     "yes",
		},
		responseBody: "hello",
	})
	outcome := replayHTTPHeaderFixture(t, repo, "")
	if outcome.Passed != 1 || len(outcome.Failed) != 0 {
		t.Fatalf("a hand-written case must compare only the headers it lists: %+v", outcome)
	}
}

func TestHTTPReplayReportsTraceHeadersAddedToARecordedCase(t *testing.T) {
	repo := t.TempDir()
	writeHTTPReplayCaptureManifest(t, repo, []string{"capture-0000000001.toml"}, 5)
	writeHTTPReplayTestFixture(t, repo, "capture-0000000001", httpReplayTestFixture{
		method: "GET",
		path:   "/equiv",
		status: 200,
		responseHeaders: map[string]string{
			"content-type": "text/plain; charset=UTF-8",
			"x-stable":     "yes",
		},
		optionalHeaders: []string{"etag", "last-modified", "x-request-id"},
		responseBody:    "hello",
	})
	outcome := replayHTTPHeaderFixture(t, repo, "trace")
	if outcome.Passed != 0 || len(outcome.Failed) != 1 {
		t.Fatalf("added trace headers must fail: %+v", outcome)
	}
	for _, name := range []string{"traceparent", "tracestate"} {
		if !strings.Contains(outcome.Failed[0], `unexpected header "`+name+`"`) {
			t.Fatalf("failure %q does not name header %s", outcome.Failed[0], name)
		}
	}
}

func TestHTTPReplayLegacyRecordingSkipsOnlyTheOldHeaderList(t *testing.T) {
	repo := t.TempDir()
	writeHTTPReplayCaptureManifest(t, repo, []string{"capture-0000000001.toml"}, 5)
	writeHTTPReplayLegacyFixture(t, repo, "capture-0000000001", "GET", "/equiv", 200,
		map[string]string{"content-type": "text/plain; charset=UTF-8", "x-stable": "yes"}, "hello")
	outcome := replayHTTPHeaderFixture(t, repo, "trace")
	if outcome.Passed != 0 || len(outcome.Failed) != 1 {
		t.Fatalf("legacy recording outcome: %+v", outcome)
	}
	failure := outcome.Failed[0]
	if !strings.Contains(failure, `unexpected header "x-request-id"`) {
		t.Fatalf("failure %q does not report x-request-id", failure)
	}
	if strings.Contains(failure, "etag") || strings.Contains(failure, "last-modified") {
		t.Fatalf("failure %q reports a header the legacy recording skipped", failure)
	}
}
