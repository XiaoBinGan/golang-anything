package app

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/httpflow"
)

func writeFormattedHTTPFixture(t *testing.T, dir, name string, fixture *httpReplayFixture) {
	t.Helper()
	raw, err := formatHTTPReplayFixture(fixture)
	if err != nil {
		t.Fatalf("formatHTTPReplayFixture(%s): %v", name, err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestFormatHTTPReplayFixtureRoundTripsFlowTables(t *testing.T) {
	fixture := &httpReplayFixture{
		method:          "POST",
		path:            "/items/{{item}}?expand=1",
		hasBody:         true,
		requestBody:     []byte("{\"name\":\"café\"}"),
		requestHeaders:  map[string]string{"X-Trace": "abc", "content-type": "application/json"},
		status:          201,
		responseHeaders: map[string]string{"Content-Type": "application/json"},
		optionalHeaders: map[string]bool{"etag": true, "last-modified": true},
		flow: &httpflow.Flow{
			ExpectStatus: 201,
			Capture:      map[string]string{"item": "/id", "note": "/note"},
			ResponseRefs: map[string]string{"/id": "item", "/note": "note"},
		},
		recordedPath: "/items/item-1?expand=1",
	}
	raw, err := formatHTTPReplayFixture(fixture)
	if err != nil {
		t.Fatalf("format: %v", err)
	}
	if !strings.HasPrefix(raw, "recorded_path = \"/items/item-1?expand=1\"\n\n[request]\n") {
		t.Fatalf("flow fixture does not lead with recorded_path:\n%s", raw)
	}
	for _, section := range []string{"[flow]\nexpect_status = 201", "[flow.capture]", "[flow.response_refs]"} {
		if !strings.Contains(raw, section) {
			t.Fatalf("fixture misses %q:\n%s", section, raw)
		}
	}
	parsed, err := parseHTTPReplayFixture("capture-0000000001.toml", raw)
	if err != nil {
		t.Fatalf("parse generated fixture: %v\n%s", err, raw)
	}
	if parsed.method != fixture.method || parsed.path != fixture.path || parsed.status != fixture.status ||
		string(parsed.requestBody) != string(fixture.requestBody) || parsed.flow == nil ||
		parsed.recordedPath != fixture.recordedPath {
		t.Fatalf("parsed fixture=%+v", parsed)
	}
	if !reflect.DeepEqual(parsed.flow.Capture, fixture.flow.Capture) ||
		!reflect.DeepEqual(parsed.flow.ResponseRefs, fixture.flow.ResponseRefs) ||
		!reflect.DeepEqual(parsed.optionalHeaders, fixture.optionalHeaders) {
		t.Fatalf("parsed flow=%+v optional=%v", parsed.flow, parsed.optionalHeaders)
	}
	again, err := formatHTTPReplayFixture(parsed)
	if err != nil {
		t.Fatalf("reformat: %v", err)
	}
	if again != raw {
		t.Fatalf("fixture format is not stable:\nfirst:\n%s\nsecond:\n%s", raw, again)
	}
}

func TestFormatHTTPReplayFixtureOmitsEmptyFlowTablesAndRecordedPath(t *testing.T) {
	raw, err := formatHTTPReplayFixture(&httpReplayFixture{
		method:       "GET",
		path:         "/health",
		status:       204,
		recordedPath: "/health?ignored=1",
	})
	if err != nil {
		t.Fatalf("format: %v", err)
	}
	if strings.Contains(raw, "recorded_path") || strings.Contains(raw, "[flow") {
		t.Fatalf("static fixture acquired flow fields:\n%s", raw)
	}
	plainFlow, err := formatHTTPReplayFixture(&httpReplayFixture{
		method:       "GET",
		path:         "/items/{{id}}",
		status:       200,
		flow:         &httpflow.Flow{ExpectStatus: 200},
		recordedPath: "/items/1",
	})
	if err != nil {
		t.Fatalf("format plain flow: %v", err)
	}
	if strings.Contains(plainFlow, "flow.capture") || strings.Contains(plainFlow, "flow.response_refs") {
		t.Fatalf("empty flow maps were written:\n%s", plainFlow)
	}
	if _, err := parseHTTPReplayFixture("capture-0000000001.toml", plainFlow); err != nil {
		t.Fatalf("parse plain flow: %v", err)
	}
}

func TestFormatHTTPReplayFixtureRejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name    string
		fixture *httpReplayFixture
		want    string
	}{
		{name: "nil", fixture: nil, want: "missing"},
		{name: "method", fixture: &httpReplayFixture{method: "BAD METHOD", path: "/x", status: 200}, want: "method"},
		{name: "path", fixture: &httpReplayFixture{method: "GET", path: "relative", status: 200}, want: "path"},
		{name: "status", fixture: &httpReplayFixture{method: "GET", path: "/x", status: 99}, want: "status"},
		{
			name: "flow without recorded path",
			fixture: &httpReplayFixture{
				method: "GET", path: "/items/{{id}}", status: 200,
				flow: &httpflow.Flow{ExpectStatus: 200},
			},
			want: "recorded_path",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := formatHTTPReplayFixture(test.fixture); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("format error=%v, want %q", err, test.want)
			}
		})
	}
}

func TestRecordedHTTPRoutesUsesRecordedPathAndDeduplicates(t *testing.T) {
	repo := t.TempDir()
	httpDir := filepath.Join(CasesDir(repo), HTTPDir)
	writeFormattedHTTPFixture(t, httpDir, "capture-0000000001.toml", &httpReplayFixture{
		method: "POST",
		path:   "/items?draft=1",
		status: 201,
	})
	flow := &httpflow.Flow{ExpectStatus: 200}
	writeFormattedHTTPFixture(t, httpDir, "capture-0000000002.toml", &httpReplayFixture{
		method:       "GET",
		path:         "/items/{{id}}",
		status:       200,
		flow:         flow,
		recordedPath: "/items/1?expand=1",
	})
	writeFormattedHTTPFixture(t, httpDir, "capture-0000000003.toml", &httpReplayFixture{
		method:       "GET",
		path:         "/items/{{id}}",
		status:       200,
		flow:         flow,
		recordedPath: "/items/1?expand=2",
	})
	writeFormattedHTTPFixture(t, httpDir, "capture-0000000004.toml", &httpReplayFixture{
		method:       "POST",
		path:         "/items",
		status:       200,
		flow:         &httpflow.Flow{ExpectStatus: 200},
		recordedPath: "/items?retry=1",
	})
	routes, err := RecordedHTTPRoutes(repo)
	if err != nil {
		t.Fatalf("RecordedHTTPRoutes: %v", err)
	}
	want := []string{"POST /items", "GET /items/1"}
	if !reflect.DeepEqual(routes, want) {
		t.Fatalf("routes=%v, want %v", routes, want)
	}
}

func TestRecordedHTTPRoutesOrdersByCaseStem(t *testing.T) {
	repo := t.TempDir()
	httpDir := filepath.Join(CasesDir(repo), HTTPDir)
	writeFormattedHTTPFixture(t, httpDir, "add.toml", &httpReplayFixture{method: "POST", path: "/add", status: 200})
	writeFormattedHTTPFixture(t, httpDir, "add-again.toml", &httpReplayFixture{method: "POST", path: "/add-again", status: 200})
	writeFormattedHTTPFixture(t, httpDir, "notes.txt", &httpReplayFixture{method: "GET", path: "/ignored", status: 200})
	routes, err := RecordedHTTPRoutes(repo)
	if err != nil {
		t.Fatalf("RecordedHTTPRoutes: %v", err)
	}
	want := []string{"POST /add", "POST /add-again"}
	if !reflect.DeepEqual(routes, want) {
		t.Fatalf("routes=%v, want %v", routes, want)
	}
}

func TestRecordedHTTPRoutesReadsNewAppCaseDirectory(t *testing.T) {
	repo := t.TempDir()
	newDir := filepath.Join(repo, filepath.FromSlash(NewAppDir))
	if err := os.MkdirAll(filepath.Join(newDir, HTTPDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(newDir, ConfigFile), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeFormattedHTTPFixture(t, filepath.Join(newDir, HTTPDir), "get-health.toml", &httpReplayFixture{
		method: "GET", path: "/health?v=1", status: 200,
	})
	routes, err := RecordedHTTPRoutes(repo)
	if err != nil {
		t.Fatalf("RecordedHTTPRoutes: %v", err)
	}
	if want := []string{"GET /health"}; !reflect.DeepEqual(routes, want) {
		t.Fatalf("routes=%v, want %v", routes, want)
	}
}

func TestRecordedHTTPRoutesReportsMissingAndMalformedCases(t *testing.T) {
	repo := t.TempDir()
	if _, err := RecordedHTTPRoutes(repo); err == nil || !strings.Contains(err.Error(), "no HTTP cases") {
		t.Fatalf("missing directory error=%v", err)
	}
	httpDir := filepath.Join(CasesDir(repo), HTTPDir)
	if err := os.MkdirAll(httpDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := RecordedHTTPRoutes(repo); err == nil || !strings.Contains(err.Error(), "no HTTP cases") {
		t.Fatalf("empty directory error=%v", err)
	}
	if err := os.WriteFile(filepath.Join(httpDir, "broken.toml"), []byte("not a fixture\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RecordedHTTPRoutes(repo); err == nil || !strings.Contains(err.Error(), "broken.toml") {
		t.Fatalf("malformed fixture error=%v", err)
	}
}
