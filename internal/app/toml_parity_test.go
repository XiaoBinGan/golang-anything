package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseSavedFixtureAcceptsCompleteTOMLSyntax(t *testing.T) {
	doc := "# saved by a newer recorder\r\n" +
		"[ request ] # inline comment\r\n" +
		"method = 'POST' # literal string with a comment marker\r\n" +
		"path = \"/items\"\r\n" +
		"\r\n" +
		"[response]\r\n" +
		"status = 2_01\r\n" +
		"optional_headers = [\r\n" +
		"  'x-trace', # one item per line\r\n" +
		"  \"x-request-id\",\r\n" +
		"]\r\n" +
		"binary = false\r\n" +
		"literal = [\"body\"]\r\n"
	method, status, ok := parseSavedFixture(doc)
	if !ok || method != "POST" || status != 201 {
		t.Fatalf("parseSavedFixture = %q, %d, %v; want POST, 201, true", method, status, ok)
	}
}

func TestParseSavedFixtureRefusesInvalidTOML(t *testing.T) {
	for _, doc := range []string{
		"[request]\nmethod = \"GET\"\n[response]\nstatus = \"200\"\n",
		"[request]\nmethod = \"GET\"\n[response]\nstatus = 200\nstatus = 201\n",
		"[request]\nmethod = \"GET\"\n[response\nstatus = 200\n",
		"[request]\nmethod = \"GET\"\n",
	} {
		if method, status, ok := parseSavedFixture(doc); ok {
			t.Fatalf("parseSavedFixture(%q) = %q, %d, true", doc, method, status)
		}
	}
}

func TestParseHTTPReplayFixtureReadsLiteralTOML(t *testing.T) {
	doc := `# hand-written or recorded by a newer build
[request] # a comment after the table
method = "POST" # the method
path = '/echo-body?x=1' # literal string with a hash
[request.headers]
"X-Custom-Key" = "a#b, c"

[response]
status = 2_01
binary = true # the body is compared as bytes
literal = [
  "body", # a literal wildcard-shaped body
  'effects',
  "Header X-Stable",
]
optional_headers = [
  'x-trace', # one header per line
  "x-request-id",
]
[response.headers]
"Content-Type" = "text/plain; charset=utf-8"
`
	fixture, err := parseHTTPReplayFixture("capture-0000000001.toml", doc)
	if err != nil {
		t.Fatalf("parseHTTPReplayFixture: %v", err)
	}
	if fixture.method != "POST" || fixture.path != "/echo-body?x=1" || fixture.status != 201 || !fixture.binary {
		t.Fatalf("fixture = %+v", fixture)
	}
	if fixture.requestHeaders["x-custom-key"] != "a#b, c" {
		t.Fatalf("request headers = %#v", fixture.requestHeaders)
	}
	if fixture.responseHeaders["content-type"] != "text/plain; charset=utf-8" {
		t.Fatalf("response headers = %#v", fixture.responseHeaders)
	}
	for _, header := range []string{"x-trace", "x-request-id"} {
		if !fixture.optionalHeaders[header] {
			t.Fatalf("optional header %q missing: %#v", header, fixture.optionalHeaders)
		}
	}
	for _, field := range []string{"body", "effects", "header x-stable"} {
		if !fixture.literals[field] {
			t.Fatalf("literal field %q missing: %#v", field, fixture.literals)
		}
	}
}

func TestParseHTTPReplayFixtureRefusesMultipleBodyForms(t *testing.T) {
	doc := "[request]\nmethod = \"POST\"\npath = \"/x\"\nbody = \"a\"\nbody_base64 = \"YQ==\"\n[response]\nstatus = 200\n"
	if _, err := parseHTTPReplayFixture("capture-0000000001.toml", doc); err == nil || !strings.Contains(err.Error(), "at most one") {
		t.Fatalf("parse error = %v", err)
	}
}

func TestParseHTTPReplayFixtureDefaultsMethodAndAcceptsCustomStatus(t *testing.T) {
	doc := "[request]\npath = \"/x\"\n[response]\nstatus = 0\n"
	fixture, err := parseHTTPReplayFixture("capture-0000000001.toml", doc)
	if err != nil {
		t.Fatalf("parseHTTPReplayFixture: %v", err)
	}
	if fixture.method != "GET" || fixture.status != 0 {
		t.Fatalf("fixture method=%q status=%d", fixture.method, fixture.status)
	}
	if _, err := parseHTTPReplayFixture("capture-0000000001.toml", "[request]\npath = \"/x\"\n[response]\nstatus = 70000\n"); err == nil {
		t.Fatal("status above u16 was accepted")
	}
}

func TestDecodeHTTPReplayBase64Strict(t *testing.T) {
	got, err := decodeHTTPReplayBase64Strict("cGF5 bG9hZA==\n")
	if err != nil || string(got) != "payload" {
		t.Fatalf("decode = %q, %v", got, err)
	}
	if got, err := decodeHTTPReplayBase64Strict(" \n"); err != nil || len(got) != 0 {
		t.Fatalf("whitespace-only decode = %q, %v", got, err)
	}
	for _, bad := range []string{"cGF5bG9hZA", "cGF5bG9hZA=", "cGF5bG9hZA====", "cGF5bG9hZA=A", "!!!!"} {
		if _, err := decodeHTTPReplayBase64Strict(bad); err == nil {
			t.Fatalf("decode(%q) succeeded", bad)
		}
	}
}

func writeReplayParityFixture(t *testing.T, repo, name, toml string, body []byte) {
	t.Helper()
	dir := filepath.Join(CasesDir(repo), HTTPDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".toml"), []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	if body != nil {
		if err := os.WriteFile(filepath.Join(dir, name+".body"), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func writeReplayParityManifest(t *testing.T, repo string, fixtures []string, extra map[string]any) {
	t.Helper()
	root := map[string]any{"http": map[string]any{"fixtures": fixtures}}
	for key, value := range extra {
		root[key] = value
	}
	raw, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(CasesDir(repo), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ConfigPath(repo), append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReplayHTTPBase64AndBodyFileRequests(t *testing.T) {
	for _, tc := range []struct {
		name string
		form string
	}{
		{"base64", "body_base64 = \"cGF5bG9hZApsaW5lMg==\""},
		{"file", "body_file = \"request-body.bin\""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := t.TempDir()
			name := "capture-0000000001"
			writeReplayParityManifest(t, repo, []string{"http/" + name + ".toml"}, nil)
			doc := "[request]\nmethod = \"POST\"\npath = \"/echo-body\"\n" + tc.form + "\n" +
				"[response]\nstatus = 200\n[response.headers]\ncontent-type = \"text/plain; charset=utf-8\"\n"
			writeReplayParityFixture(t, repo, name, doc, []byte("payload\nline2"))
			if tc.name == "file" {
				if err := os.WriteFile(filepath.Join(CasesDir(repo), HTTPDir, "request-body.bin"), []byte("payload\nline2"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			outcome, err := ReplayHTTP(repo, HTTPReplayOptions{
				Build: httpReplayTestBuild(t, ""), Timeout: 5 * time.Second, ReadyTimeout: 5 * time.Second,
			})
			if err != nil {
				t.Fatalf("ReplayHTTP: %v", err)
			}
			if outcome.Passed != 1 || len(outcome.Failed) != 0 {
				t.Fatalf("outcome = %+v", outcome)
			}
		})
	}
}

func TestReplayHTTPRefusesBodyFileOutsideHTTPDir(t *testing.T) {
	repo := t.TempDir()
	writeReplayParityManifest(t, repo, []string{"http/capture-0000000001.toml"}, nil)
	doc := "[request]\nmethod = \"POST\"\npath = \"/echo-body\"\nbody_file = \"../outside.bin\"\n[response]\nstatus = 200\n"
	writeReplayParityFixture(t, repo, "capture-0000000001", doc, []byte("ok"))
	if err := os.WriteFile(filepath.Join(CasesDir(repo), "outside.bin"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	outcome, err := ReplayHTTP(repo, HTTPReplayOptions{
		Build: httpReplayTestBuild(t, ""), Timeout: 5 * time.Second, ReadyTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("ReplayHTTP: %v", err)
	}
	if outcome.Passed != 0 || len(outcome.Failed) != 1 || !strings.Contains(outcome.Failed[0], "must not contain ..") {
		t.Fatalf("outcome = %+v", outcome)
	}
}

func TestReplayHTTPMissingHandWrittenBodyIsNotCompared(t *testing.T) {
	repo := t.TempDir()
	name := "capture-0000000001"
	writeReplayParityManifest(t, repo, []string{"http/" + name + ".toml"}, nil)
	writeReplayParityFixture(t, repo, name, "[request]\nmethod = \"GET\"\npath = \"/no-body\"\n[response]\nstatus = 204\n", nil)
	outcome, err := ReplayHTTP(repo, HTTPReplayOptions{
		Build: httpReplayTestBuild(t, ""), Timeout: 5 * time.Second, ReadyTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("ReplayHTTP: %v", err)
	}
	if outcome.Passed != 1 || len(outcome.Failed) != 0 {
		t.Fatalf("outcome = %+v", outcome)
	}
}

func TestReplayHTTPComparesRecordedEffects(t *testing.T) {
	const effectsText = "http GET http://example.test/effect\n"
	for _, tc := range []struct {
		name, expected string
		passed         int
		wantFailure    string
	}{
		{"match", effectsText, 1, ""},
		{"differ", "http GET http://example.test/other\n", 0, "effects differs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := t.TempDir()
			name := "capture-0000000001"
			writeReplayParityManifest(t, repo, []string{"http/" + name + ".toml"}, map[string]any{
				"effects": map[string]any{"http": true},
			})
			doc := "[request]\nmethod = \"GET\"\npath = \"/outbound\"\n[response]\nstatus = 204\n"
			writeReplayParityFixture(t, repo, name, doc, []byte{})
			if err := os.WriteFile(filepath.Join(CasesDir(repo), HTTPDir, name+".effects"), []byte(tc.expected), 0o600); err != nil {
				t.Fatal(err)
			}
			outcome, err := ReplayHTTP(repo, HTTPReplayOptions{
				Build: httpReplayTestBuild(t, ""), Timeout: 5 * time.Second, ReadyTimeout: 5 * time.Second,
			})
			if err != nil {
				t.Fatalf("ReplayHTTP: %v", err)
			}
			if outcome.Passed != tc.passed || (tc.wantFailure == "" && len(outcome.Failed) != 0) ||
				(tc.wantFailure != "" && (len(outcome.Failed) != 1 || !strings.Contains(outcome.Failed[0], tc.wantFailure))) {
				t.Fatalf("outcome = %+v", outcome)
			}
		})
	}
}

func TestLoadHTTPReplayFixtureMissingBodyLeavesBytesEmpty(t *testing.T) {
	repo := t.TempDir()
	writeReplayParityFixture(t, repo, "capture-0000000001", "[request]\nmethod = \"GET\"\npath = \"/x\"\n[response]\nstatus = 200\n", nil)
	fixture, err := loadHTTPReplayFixture(CasesDir(repo), "capture-0000000001.toml")
	if err != nil {
		t.Fatal(err)
	}
	if !fixture.bodyMissing || len(fixture.responseBody) != 0 || fixture.hasEffects {
		t.Fatalf("fixture = %+v", fixture)
	}
	if outcome := compareHTTPReplayResponse(fixture, 200, nil, []byte("anything")); outcome != "" {
		t.Fatalf("missing body compared: %q", outcome)
	}
}

func TestShadowHeaderRulesUseFullTOML(t *testing.T) {
	repo := t.TempDir()
	doc := `# a valid TOML case with inline and multiline syntax
[request]
method = "GET"
path = "/items" # the raw target

[response]
status = 200
optional_headers = [
  "x-trace", # optional in the recording
  'x-request-id',
]
literal = ["header x-fixed"]
[response.headers]
"X-Stable" = "same"
` + "x-at = \"2024-[..]\" # a noisy value\n" + "x-fixed = \"literal[..]\" # literal wildcard-shaped text\n"
	writeReplayParityFixture(t, repo, "capture-0000000001", doc, []byte("ok"))
	rules := loadShadowHeaderRules(repo).forRequest("GET", "/items")
	if !rules.optional["x-trace"] || !rules.optional["x-request-id"] {
		t.Fatalf("optional rules = %#v", rules.optional)
	}
	if !rules.noisy["x-at"] || rules.noisy["x-fixed"] {
		t.Fatalf("noisy rules = %#v", rules.noisy)
	}
}

func TestReadHTTPReplayBodyFileRejectsSymlinkEscape(t *testing.T) {
	repo := t.TempDir()
	httpDir := filepath.Join(CasesDir(repo), HTTPDir)
	if err := os.MkdirAll(httpDir, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(repo, "outside.bin")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(httpDir, "link.bin")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := readHTTPReplayBodyFile(CasesDir(repo), "link.bin"); err == nil || !strings.Contains(err.Error(), "escapes") {
		t.Fatalf("body file error = %v", err)
	}
}

func TestCompareHTTPReplayResponseStillComparesBytesByDefault(t *testing.T) {
	fixture := &httpReplayFixture{status: 200, responseBody: []byte("one")}
	if got := compareHTTPReplayResponse(fixture, 200, nil, []byte("one")); got != "" {
		t.Fatalf("matching body reported %q", got)
	}
	if got := compareHTTPReplayResponse(fixture, 200, nil, []byte("two")); !strings.Contains(got, "body differs") {
		t.Fatalf("different body reported %q", got)
	}
}

func TestReplayParityFixtureFormatStillMatchesParser(t *testing.T) {
	fixture := &httpReplayFixture{
		method: "GET", path: "/x", status: 200,
		requestHeaders:  map[string]string{"x-key": "v"},
		responseHeaders: map[string]string{"content-type": "text/plain"},
		optionalHeaders: map[string]bool{"x-trace": true},
		flow:            nil,
	}
	doc, err := formatHTTPReplayFixture(fixture)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := parseHTTPReplayFixture("capture-0000000001.toml", doc)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.method != fixture.method || parsed.path != fixture.path || parsed.status != fixture.status ||
		!bytes.Equal([]byte(parsed.requestHeaders["x-key"]), []byte("v")) ||
		!parsed.optionalHeaders["x-trace"] {
		t.Fatalf("round trip = %+v", parsed)
	}
}

func TestShadowUpstreamAcceptsResolvedNonLoopbackAddress(t *testing.T) {
	cli, err := ParseShadowFlags([]string{"--build", "true", "--upstream", "192.0.2.10:3000"})
	if err != nil {
		t.Fatalf("ParseShadowFlags: %v", err)
	}
	if cli.Upstream != "192.0.2.10:3000" || !cli.UpstreamSet {
		t.Fatalf("cli = %+v", cli)
	}
	if addr, err := shadowUpstreamAddr(cli.Upstream); err != nil || addr != "192.0.2.10:3000" {
		t.Fatalf("shadowUpstreamAddr = %q, %v", addr, err)
	}
	for _, text := range []string{":3000", "192.0.2.10", "192.0.2.10:0", "192.0.2.10:70000"} {
		if validShadowUpstreamSyntax(text) {
			t.Fatalf("validShadowUpstreamSyntax(%q) = true", text)
		}
	}
}

func TestCaptureSkipIgnoresHostHeader(t *testing.T) {
	req := &wireRequest{
		Method: "GET", Target: "/items", Version: "HTTP/1.1",
		Headers: []httpHeader{{Name: "Host", Value: "token.example.test"}, {Name: "Accept", Value: "text/plain"}},
	}
	resp := &wireResponse{Code: 200, Headers: []httpHeader{{Name: "Content-Type", Value: "text/plain"}}}
	if reason := captureSkipReason(req, resp); reason != "" {
		t.Fatalf("host header caused skip %q", reason)
	}
	req.Headers = append(req.Headers, httpHeader{Name: "Authorization", Value: "Bearer secret"})
	if reason := captureSkipReason(req, resp); reason != "sensitive" {
		t.Fatalf("authorization skip = %q", reason)
	}
}

func TestFormatHTTPReplayFixturePreservesNewCaptureFields(t *testing.T) {
	for _, tc := range []struct {
		name          string
		fixture       *httpReplayFixture
		wantBody      string
		wantBodyValue string
	}{
		{
			name: "base64",
			fixture: &httpReplayFixture{
				method: "POST", path: "/x", status: 200, hasBody: true, hasBodyBase64: true,
				bodyBase64: "YQ==", requestBody: []byte("a"),
			},
			wantBody: "body_base64", wantBodyValue: "YQ==",
		},
		{
			name: "file",
			fixture: &httpReplayFixture{
				method: "POST", path: "/x", status: 200, hasBody: true, hasBodyFile: true,
				bodyFile: "body.bin",
			},
			wantBody: "body_file", wantBodyValue: "body.bin",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.fixture.binary = true
			tc.fixture.literals = map[string]bool{"body": true, "header x-fixed": true, "effects": false}
			doc, err := formatHTTPReplayFixture(tc.fixture)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(doc, tc.wantBody+" = "+tomlQuote(tc.wantBodyValue)) {
				t.Fatalf("formatted fixture lacks %s:\n%s", tc.wantBody, doc)
			}
			parsed, err := parseHTTPReplayFixture("capture-0000000001.toml", doc)
			if err != nil {
				t.Fatalf("round trip parse: %v\n%s", err, doc)
			}
			if !parsed.binary || !parsed.literals["body"] || !parsed.literals["header x-fixed"] || parsed.literals["effects"] {
				t.Fatalf("round trip literals/binary = %+v", parsed)
			}
			switch tc.name {
			case "base64":
				if !parsed.hasBodyBase64 || parsed.bodyBase64 != "YQ==" || !parsed.hasBody {
					t.Fatalf("round trip body form = %+v", parsed)
				}
			case "file":
				if !parsed.hasBodyFile || parsed.bodyFile != "body.bin" || !parsed.hasBody {
					t.Fatalf("round trip body form = %+v", parsed)
				}
			}
		})
	}
}
