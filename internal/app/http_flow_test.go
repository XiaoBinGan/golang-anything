package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/httpflow"
)

func writeHTTPReplayFlowFixture(t *testing.T, repo, name string, fixture httpReplayTestFixture, flow *httpflow.Flow, recordedPath string) {
	t.Helper()
	name = strings.TrimSuffix(name, ".toml")
	httpDir := filepath.Join(repo, Dir, HTTPDir)
	if err := os.MkdirAll(httpDir, 0o700); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	if flow != nil {
		fmt.Fprintf(&b, "recorded_path = %s\n\n", tomlQuote(recordedPath))
	}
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
	if flow != nil {
		fmt.Fprintf(&b, "\n[flow]\nexpect_status = %d\n", flow.ExpectStatus)
		if len(flow.Capture) > 0 {
			b.WriteString("\n[flow.capture]\n")
			for _, key := range sortedHTTPReplayTestKeys(flow.Capture) {
				fmt.Fprintf(&b, "%s = %s\n", tomlQuote(key), tomlQuote(flow.Capture[key]))
			}
		}
		if len(flow.ResponseRefs) > 0 {
			b.WriteString("\n[flow.response_refs]\n")
			for _, key := range sortedHTTPReplayTestKeys(flow.ResponseRefs) {
				fmt.Fprintf(&b, "%s = %s\n", tomlQuote(key), tomlQuote(flow.ResponseRefs[key]))
			}
		}
	}
	if err := os.WriteFile(filepath.Join(httpDir, name+".toml"), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(httpDir, name+".body"), []byte(fixture.responseBody), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeHTTPReplayFlowSequence(t *testing.T, repo string) []string {
	t.Helper()
	names := []string{
		"capture-0000000001.toml",
		"capture-0000000002.toml",
		"capture-0000000003.toml",
		"capture-0000000004.toml",
	}
	manifest := []string{"http/" + names[0], "http/" + names[1], "http/" + names[2], "http/" + names[3]}
	writeHTTPReplayTestManifest(t, repo, manifest)
	jsonHeaders := httpReplayTestResponseHeaders("application/json")
	boundItem := `{"id":{"$flow_binding":"item","type":"string"},"state":"open"}`
	writeHTTPReplayFlowFixture(t, repo, "capture-0000000001", httpReplayTestFixture{
		method:          "POST",
		path:            "/flow/items",
		status:          201,
		responseHeaders: jsonHeaders,
		responseBody:    boundItem,
	}, &httpflow.Flow{ExpectStatus: 201, Capture: map[string]string{"item": "/id"}}, "/flow/items")
	writeHTTPReplayFlowFixture(t, repo, "capture-0000000002", httpReplayTestFixture{
		method:          "GET",
		path:            "/flow/items/{{item}}",
		status:          200,
		responseHeaders: jsonHeaders,
		responseBody:    boundItem,
	}, &httpflow.Flow{ExpectStatus: 200, ResponseRefs: map[string]string{"/id": "item"}}, "/flow/items/item-1")
	writeHTTPReplayFlowFixture(t, repo, "capture-0000000003", httpReplayTestFixture{
		method:          "POST",
		path:            "/flow/items/{{item}}/close",
		status:          200,
		responseHeaders: jsonHeaders,
		responseBody:    `{"accepted":true}`,
	}, &httpflow.Flow{ExpectStatus: 200}, "/flow/items/item-1/close")
	writeHTTPReplayFlowFixture(t, repo, "capture-0000000004", httpReplayTestFixture{
		method:          "POST",
		path:            "/flow/items/{{item}}/delete",
		status:          200,
		responseHeaders: jsonHeaders,
		responseBody:    `{"deleted":true}`,
	}, &httpflow.Flow{ExpectStatus: 200}, "/flow/items/item-1/delete")
	return names
}

func TestHTTPReplayFlowCapturesBindsAndDeletes(t *testing.T) {
	repo := t.TempDir()
	writeHTTPReplayFlowSequence(t, repo)
	outcome, err := ReplayHTTP(repo, HTTPReplayOptions{
		Build:        httpReplayTestBuild(t, "flow"),
		Timeout:      5 * time.Second,
		ReadyTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("ReplayHTTP: %v", err)
	}
	if outcome.Cases != 4 || outcome.Passed != 4 || len(outcome.Failed) != 0 {
		t.Fatalf("outcome: %+v", outcome)
	}
	if _, err := os.Stat(filepath.Join(repo, "flow-started")); err != nil {
		t.Fatalf("flow server did not start: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, "flow-deleted")); err != nil {
		t.Fatalf("bound delete path did not execute: %v", err)
	}
}

func TestHTTPReplayFlowSelectionRunsItsCapturePrefix(t *testing.T) {
	repo := t.TempDir()
	writeHTTPReplayFlowSequence(t, repo)
	outcome, err := ReplayHTTP(repo, HTTPReplayOptions{
		Build:        httpReplayTestBuild(t, "flow"),
		Timeout:      5 * time.Second,
		ReadyTimeout: 5 * time.Second,
		Case:         "capture-0000000002",
	})
	if err != nil {
		t.Fatalf("ReplayHTTP: %v", err)
	}
	if outcome.Cases != 2 || outcome.Passed != 2 || len(outcome.Failed) != 0 {
		t.Fatalf("outcome: %+v", outcome)
	}
	if _, err := os.Stat(filepath.Join(repo, "flow-deleted")); !os.IsNotExist(err) {
		t.Fatalf("prefix replay executed a later write: %v", err)
	}
}

func TestHTTPReplayFlowFailuresStopLaterWrites(t *testing.T) {
	tests := []struct {
		mode string
		want string
	}{
		{mode: "flow-wrong-ref", want: "does not match binding item"},
		{mode: "flow-wrong-status", want: "expected flow status 200, got 500"},
	}
	for _, test := range tests {
		t.Run(test.mode, func(t *testing.T) {
			repo := t.TempDir()
			writeHTTPReplayFlowSequence(t, repo)
			outcome, err := ReplayHTTP(repo, HTTPReplayOptions{
				Build:        httpReplayTestBuild(t, test.mode),
				Timeout:      5 * time.Second,
				ReadyTimeout: 5 * time.Second,
			})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("ReplayHTTP error=%v, want %q", err, test.want)
			}
			if outcome.Passed != 1 {
				t.Fatalf("outcome: %+v", outcome)
			}
			if _, statErr := os.Stat(filepath.Join(repo, "flow-started")); statErr != nil {
				t.Fatalf("flow server did not start: %v", statErr)
			}
			if _, statErr := os.Stat(filepath.Join(repo, "flow-deleted")); !os.IsNotExist(statErr) {
				t.Fatalf("flow failure executed a later write: %v", statErr)
			}
		})
	}
}

func TestHTTPReplayInvalidFlowDependenciesStartNothing(t *testing.T) {
	repo := t.TempDir()
	names := []string{"capture-0000000001.toml", "capture-0000000002.toml"}
	writeHTTPReplayTestManifest(t, repo, []string{"http/" + names[0], "http/" + names[1]})
	writeHTTPReplayFlowFixture(t, repo, names[0], httpReplayTestFixture{
		method:          "GET",
		path:            "/flow/items/{{missing}}",
		status:          200,
		responseHeaders: httpReplayTestResponseHeaders("application/json"),
		responseBody:    `{}`,
	}, &httpflow.Flow{ExpectStatus: 200}, "/flow/items/missing")
	writeHTTPReplayFlowFixture(t, repo, names[1], httpReplayTestFixture{
		method:          "POST",
		path:            "/flow/items",
		status:          201,
		responseHeaders: httpReplayTestResponseHeaders("application/json"),
		responseBody:    `{"id":{"$flow_binding":"item","type":"string"}}`,
	}, &httpflow.Flow{ExpectStatus: 201, Capture: map[string]string{"item": "/id"}}, "/flow/items")
	outcome, err := ReplayHTTP(repo, HTTPReplayOptions{
		Build:        httpReplayTestBuild(t, "flow"),
		Timeout:      5 * time.Second,
		ReadyTimeout: 5 * time.Second,
	})
	if err == nil || !strings.Contains(err.Error(), "no earlier capture") {
		t.Fatalf("ReplayHTTP error=%v", err)
	}
	if outcome.Passed != 0 {
		t.Fatalf("outcome: %+v", outcome)
	}
	for _, marker := range []string{"flow-started", "flow-deleted"} {
		if _, statErr := os.Stat(filepath.Join(repo, marker)); !os.IsNotExist(statErr) {
			t.Fatalf("invalid flow created %s: %v", marker, statErr)
		}
	}
}

func TestParseHTTPReplayFixtureFlowSections(t *testing.T) {
	doc := `recorded_path = "/items"

[request]
method = "POST"
path = "/items"

[response]
status = 201

[flow]
expect_status = 201

[flow.capture]
item = "/id"
Item = "/meta/id"

[flow.response_refs]
"/state" = "state"
`
	fixture, err := parseHTTPReplayFixture("capture-0000000001.toml", doc)
	if err != nil {
		t.Fatalf("parseHTTPReplayFixture: %v", err)
	}
	if fixture.flow == nil || fixture.flow.ExpectStatus != 201 {
		t.Fatalf("flow=%+v", fixture.flow)
	}
	if fixture.flow.Capture["item"] != "/id" || fixture.flow.Capture["Item"] != "/meta/id" {
		t.Fatalf("capture names are not case-sensitive: %+v", fixture.flow.Capture)
	}
	if fixture.flow.ResponseRefs["/state"] != "state" {
		t.Fatalf("response_refs=%+v", fixture.flow.ResponseRefs)
	}
	if fixture.recordedPath != "/items" {
		t.Fatalf("recorded_path=%q", fixture.recordedPath)
	}
}

func TestParseHTTPReplayFixtureRejectsMalformedFlows(t *testing.T) {
	base := func(recorded, flow string) string {
		return recorded + `
[request]
method = "POST"
path = "/items"

[response]
status = 201
` + flow
	}
	tests := []struct {
		name string
		doc  string
		want string
	}{
		{
			name: "missing recorded path",
			doc:  base("", "[flow]\nexpect_status = 201\n"),
			want: "must include its recorded_path",
		},
		{
			name: "missing expect status",
			doc:  base("recorded_path = \"/items\"\n", "[flow.capture]\nitem = \"/id\"\n"),
			want: "missing flow.expect_status",
		},
		{
			name: "non-integer expect status",
			doc:  base("recorded_path = \"/items\"\n", "[flow]\nexpect_status = \"201\"\n"),
			want: "flow.expect_status must be an integer",
		},
		{
			name: "unknown flow field",
			doc:  base("recorded_path = \"/items\"\n", "[flow]\nexpect_status = 201\nother = 1\n"),
			want: "unknown flow field",
		},
		{
			name: "unknown flow section",
			doc:  base("recorded_path = \"/items\"\n", "[flow]\nexpect_status = 201\n[flow.extra]\nx = \"/id\"\n"),
			want: "unknown section",
		},
		{
			name: "non-string capture pointer",
			doc:  base("recorded_path = \"/items\"\n", "[flow]\nexpect_status = 201\n[flow.capture]\nitem = 7\n"),
			want: "flow.capture values must be strings",
		},
		{
			name: "duplicate capture key",
			doc:  base("recorded_path = \"/items\"\n", "[flow]\nexpect_status = 201\n[flow.capture]\nitem = \"/id\"\n\"item\" = \"/other\"\n"),
			want: "duplicate field",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if fixture, err := parseHTTPReplayFixture("capture-0000000001.toml", test.doc); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("fixture=%+v err=%v, want %q", fixture, err, test.want)
			}
		})
	}
}
