package app

import (
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestHTTPReplayReplaysOnlySelectedCase(t *testing.T) {
	repo := t.TempDir()
	writeHTTPReplayTestManifest(t, repo, []string{
		"http/capture-0000000001.toml",
		"http/capture-0000000002.toml",
	})
	writeHTTPReplayTestFixture(t, repo, "capture-0000000001", httpReplayTestFixture{
		method: "GET",
		path:   "/equiv",
		status: http.StatusOK,
		responseHeaders: map[string]string{
			"content-type":  "text/plain; charset=UTF-8",
			"etag":          "[..]",
			"last-modified": "[..]",
			"x-stable":      "yes",
		},
		responseBody: "hello",
	})
	// The second case would fail (the helper answers the wrong body). Selecting
	// the first must neither replay nor count it.
	writeHTTPReplayTestFixture(t, repo, "capture-0000000002", httpReplayTestFixture{
		method: "GET",
		path:   "/bad-body",
		status: http.StatusOK,
		responseHeaders: map[string]string{
			"content-type": "text/plain; charset=utf-8",
			"x-stable":     "yes",
		},
		responseBody: "expected",
	})
	outcome, err := ReplayHTTP(repo, HTTPReplayOptions{
		Build:        httpReplayTestBuild(t, ""),
		Timeout:      5 * time.Second,
		ReadyTimeout: 5 * time.Second,
		Case:         "capture-0000000001",
	})
	if err != nil {
		t.Fatalf("ReplayHTTP: %v", err)
	}
	if outcome.Cases != 1 || outcome.Passed != 1 || len(outcome.Failed) != 0 {
		t.Fatalf("outcome: %+v", outcome)
	}
}

func TestHTTPReplayUnknownCaseListsAvailable(t *testing.T) {
	repo := t.TempDir()
	writeHTTPReplayTestManifest(t, repo, []string{
		"http/capture-0000000001.toml",
		"http/capture-0000000002.toml",
	})
	_, err := ReplayHTTP(repo, HTTPReplayOptions{
		Build: httpReplayTestBuild(t, ""),
		Case:  "capture-nope",
	})
	if err == nil {
		t.Fatal("ReplayHTTP succeeded with an unknown case")
	}
	for _, want := range []string{
		`no HTTP replay case named "capture-nope"`,
		"capture-0000000001",
		"capture-0000000002",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not contain %q", err, want)
		}
	}
}

func freeHTTPReplayTestPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

func TestHTTPReplayUsesFixedPort(t *testing.T) {
	repo := t.TempDir()
	writeHTTPReplayTestManifest(t, repo, []string{"http/capture-0000000001.toml"})
	writeHTTPReplayTestFixture(t, repo, "capture-0000000001", httpReplayTestFixture{
		method: "GET",
		path:   "/equiv",
		status: http.StatusOK,
		responseHeaders: map[string]string{
			"content-type":  "text/plain; charset=UTF-8",
			"etag":          "[..]",
			"last-modified": "[..]",
			"x-stable":      "yes",
		},
		responseBody: "hello",
	})
	port := freeHTTPReplayTestPort(t)
	outcome, err := ReplayHTTP(repo, HTTPReplayOptions{
		Build:        httpReplayTestBuild(t, ""),
		Timeout:      5 * time.Second,
		ReadyTimeout: 5 * time.Second,
		Port:         uint16(port),
	})
	if err != nil {
		t.Fatalf("ReplayHTTP: %v", err)
	}
	if outcome.Cases != 1 || outcome.Passed != 1 || len(outcome.Failed) != 0 {
		t.Fatalf("outcome: %+v", outcome)
	}
}

func TestHTTPReplayRefusesBusyFixedPort(t *testing.T) {
	repo := t.TempDir()
	writeHTTPReplayTestManifest(t, repo, []string{"http/capture-0000000001.toml"})
	writeHTTPReplayTestFixture(t, repo, "capture-0000000001", httpReplayTestFixture{
		method:          "GET",
		path:            "/equiv",
		status:          http.StatusOK,
		responseHeaders: map[string]string{"content-type": "text/plain; charset=UTF-8", "x-stable": "yes"},
		responseBody:    "hello",
	})
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	_, err = ReplayHTTP(repo, HTTPReplayOptions{
		Build: httpReplayTestBuild(t, "exit"),
		Port:  uint16(port),
	})
	if err == nil {
		t.Fatal("ReplayHTTP accepted a busy fixed port")
	}
	if !strings.Contains(err.Error(), "already in use") || !strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("error %q does not report the busy loopback port", err)
	}
}
