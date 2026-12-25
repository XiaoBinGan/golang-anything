package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCaptureGeneratesFlowFixturesThatReplay(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/flow/items":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"id":"item-1","state":"open"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/flow/items/item-1":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"id":"item-1","state":"open"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	host := strings.TrimPrefix(upstream.URL, "http://")
	session := startCaptureSession(t, host, func(opts *CaptureOptions) {
		opts.SaveCases = true
		opts.Requests = 2
	})
	client := captureHTTPClient()
	base := "http://" + session.addr
	if status, _, _ := captureRequest(t, client, "POST", base+"/flow/items", nil, nil); status != http.StatusCreated {
		t.Fatalf("create status = %d", status)
	}
	if status, _, _ := captureRequest(t, client, "GET", base+"/flow/items/item-1", nil, nil); status != http.StatusOK {
		t.Fatalf("read status = %d", status)
	}
	outcome := session.finish(t)
	if outcome.Saved != 2 || outcome.Traps != 0 {
		t.Fatalf("outcome: %+v", outcome)
	}
	httpDir := filepath.Join(session.out, Dir, HTTPDir)
	first, err := os.ReadFile(filepath.Join(httpDir, "capture-0000000001.toml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`recorded_path = "/flow/items"`,
		"[flow]",
		"expect_status = 201",
		`"id" = "/id"`,
	} {
		if !strings.Contains(string(first), want) {
			t.Errorf("producer fixture lacks %q:\n%s", want, first)
		}
	}
	firstBody, err := os.ReadFile(filepath.Join(httpDir, "capture-0000000001.body"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(firstBody), `"$flow_binding":"id"`) || strings.Contains(string(firstBody), `"item-1"`) {
		t.Fatalf("producer body was not marker-rewritten: %s", firstBody)
	}
	second, err := os.ReadFile(filepath.Join(httpDir, "capture-0000000002.toml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`path = "/flow/items/{{id}}"`,
		`recorded_path = "/flow/items/item-1"`,
		"[flow]",
		"expect_status = 200",
	} {
		if !strings.Contains(string(second), want) {
			t.Errorf("consumer fixture lacks %q:\n%s", want, second)
		}
	}
	// The generated sequence replays through the ordinary HTTP replay path.
	replay, err := ReplayHTTP(session.out, HTTPReplayOptions{
		Build:        httpReplayTestBuild(t, ""),
		Timeout:      5 * time.Second,
		ReadyTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("ReplayHTTP: %v", err)
	}
	if replay.Cases != 2 || replay.Passed != 2 || len(replay.Failed) != 0 {
		t.Fatalf("replay outcome: %+v", replay)
	}
}

func TestCaptureRecordsGeneratedTrapsSeparatelyFromLiveRequests(t *testing.T) {
	var upstreamRequests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamRequests.Add(1)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if r.URL.Path == "/ok" {
			_, _ = io.WriteString(w, "ok")
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, "missing")
	}))
	defer upstream.Close()
	host := strings.TrimPrefix(upstream.URL, "http://")
	session := startCaptureSession(t, host, func(opts *CaptureOptions) {
		opts.SaveCases = true
		opts.Traps = true
		opts.Requests = 1
	})
	status, _, _ := captureRequest(t, captureHTTPClient(), "GET", "http://"+session.addr+"/ok?id=1", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	outcome := session.finish(t)
	if outcome.Requests != 1 || outcome.Saved != 1 || outcome.Traps == 0 {
		t.Fatalf("outcome: %+v", outcome)
	}
	raw, err := os.ReadFile(filepath.Join(session.out, Dir, ConfigFile))
	if err != nil {
		t.Fatal(err)
	}
	var config Config
	if err := json.Unmarshal(raw, &config); err != nil {
		t.Fatal(err)
	}
	if len(config.Recorded) != 1+outcome.Traps {
		t.Fatalf("recorded = %d, want 1 live + %d traps", len(config.Recorded), outcome.Traps)
	}
	trap, err := os.ReadFile(filepath.Join(session.out, Dir, HTTPDir, "capture-0000000002.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(trap), `path = "/rust-anything-missing"`) {
		t.Fatalf("first generated trap is not the reserved unknown route:\n%s", trap)
	}
	if int(upstreamRequests.Load()) <= 2 {
		t.Fatalf("upstream saw %d requests; expected live request plus probes", upstreamRequests.Load())
	}
	rows := readCaptureTrace(t, outcome.Trace)
	if len(rows) != 1 || rows[0].Result != "saved" {
		t.Fatalf("trace rows = %+v, want only the live exchange", rows)
	}
}
