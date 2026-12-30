package effects

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseHTTPRuleForms(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "fixtures"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fixtures/charge.json"), []byte(`{"id":"ch_123","ok":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	rule, err := ParseHTTPResponseRule("POST /v1/charges=201 @fixtures/charge.json", dir)
	if err != nil {
		t.Fatal(err)
	}
	if rule.Method != "POST" || rule.Path != "/v1/charges" || rule.Status != 201 || rule.Body != `{"id":"ch_123","ok":true}` || *rule.ContentType != "application/json" {
		t.Fatalf("fixture rule: %#v", rule)
	}
	rule, err = ParseHTTPResponseRule("POST /hooks/ok=202 accepted", dir)
	if err != nil || rule.Body != "accepted" || *rule.ContentType != "text/plain; charset=utf-8" {
		t.Fatalf("inline rule: %#v, %v", rule, err)
	}
	rule, err = ParseHTTPResponseRule("/any=203 {}", dir)
	if err != nil || rule.Method != "*" || rule.Body != "{}" {
		t.Fatalf("wildcard method rule: %#v, %v", rule, err)
	}
	rule, err = ParseHTTPResponseRule("GET /token=200 {\"token\":\"abc\"}", dir)
	if err != nil || rule.Body != `{"token":"abc"}` || *rule.ContentType != "application/json" {
		t.Fatalf("inline JSON rule: %#v, %v", rule, err)
	}
	// Rust's u16 parse accepts a leading plus sign, so the command line does too.
	plus, err := ParseHTTPResponseRule("GET /plus=+200 ok", dir)
	if err != nil || plus.Status != 200 || plus.Body != "ok" {
		t.Fatalf("plus status rule: %#v, %v", plus, err)
	}
	for _, spec := range []string{
		"no-equals", "POST relative=200", "POST /x=103", "POST /x=999",
		"POST /x=200 @fixtures/missing.json", "BAD METHOD /x=200", "POST /x=200 @",
	} {
		if _, err := ParseHTTPResponseRule(spec, dir); err == nil {
			t.Fatalf("accepted malformed spec %q", spec)
		}
	}
}

func TestHTTPRuleMatchingAndBodies(t *testing.T) {
	q, err := ParseHTTPResponseRule("GET /items?mode=full=201 {\"ok\":true}", ".")
	if err != nil || q.Path != "/items?mode=full" || q.Status != 201 || q.Body != `{"ok":true}` {
		t.Fatalf("query rule: %#v, %v", q, err)
	}
	if !q.Matches("GET", "/items?mode=full") || q.Matches("GET", "/items?mode=short") {
		t.Fatal("query pattern matching is wrong")
	}
	upper, _ := ParseHTTPResponseRule("POST /x=201", ".")
	lower, _ := ParseHTTPResponseRule("post /x=410", ".")
	if !upper.Matches("POST", "/x") || upper.Matches("post", "/x") || !lower.Matches("post", "/x") {
		t.Fatal("HTTP methods are not case-sensitive tokens")
	}
	msearch, err := ParseHTTPResponseRule("M-SEARCH /devices=201 ok", ".")
	if err != nil || !msearch.Matches("M-SEARCH", "/devices") {
		t.Fatalf("M-SEARCH: %#v, %v", msearch, err)
	}
	star, _ := ParseHTTPResponseRule("GET /a*b=201", ".")
	if !star.Matches("GET", "/axb") || !star.Matches("GET", "/a*xb") {
		t.Fatal("wildcard with literal star failed")
	}
	abs, _ := ParseHTTPResponseRule("GET /?next/*=201", ".")
	if !abs.Matches("GET", "/?next/foo") || !abs.Matches("GET", "http://example.test?next/foo") {
		t.Fatal("absolute URI with query failed")
	}
	for _, tc := range []struct{ spec, reason string }{
		{"GET /x=204", "HTTP/1.1 204 No Content\r\n"},
		{"GET /x=304 stale", "HTTP/1.1 304 Not Modified\r\n"},
		{"GET /x=205 reset", "HTTP/1.1 205 Status\r\n"},
	} {
		rule, _ := ParseHTTPResponseRule(tc.spec, ".")
		got := string(rule.ResponseBytes("GET"))
		if !strings.HasPrefix(got, tc.reason) || strings.Contains(got, "Content-Length") || !strings.HasSuffix(got, "\r\n\r\n") {
			t.Fatalf("%s response: %q", tc.spec, got)
		}
	}
	headRule, _ := ParseHTTPResponseRule("HEAD /x=200 sample", ".")
	head := string(headRule.ResponseBytes("HEAD"))
	if strings.Contains(head, "Content-Length") || strings.Contains(head, "sample") || !strings.HasSuffix(head, "\r\n\r\n") {
		t.Fatalf("HEAD response: %q", head)
	}
	plain, _ := ParseHTTPResponseRule("GET /x=500", ".")
	got := string(plain.ResponseBytes("GET"))
	if !strings.HasPrefix(got, "HTTP/1.1 500 Internal Server Error\r\n") || !strings.Contains(got, "Content-Length: 0\r\n") {
		t.Fatalf("status-only response: %q", got)
	}
	nl, _ := ParseHTTPResponseRule("GET /x=200 ready\n", ".")
	if nl.Body != "ready\n" || !nl.Matches("GET", "HTTP://example.test/x") || !nl.Matches("GET", "HTTPS://example.test/x") {
		t.Fatalf("case-insensitive scheme or trailing body: %#v", nl)
	}
}

func TestHTTPRuleFileContentTypesAndBase64(t *testing.T) {
	dir := t.TempDir()
	files := map[string][]byte{
		"DATA.JSON": []byte("ok"), "PAGE.HTM": []byte("{}"),
		"FEED.XML": {0xff, 0xfe, '<'}, "BLOB.BIN": {0xff},
		// A name that starts with a dot and has no other dot has no extension in Rust.
		".JSON": []byte("ok"), ".RAW": {0xff, 0xfe},
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for spec, want := range map[string]string{
		"GET /a=200 @DATA.JSON": "application/json",
		"GET /a=200 @PAGE.HTM":  "text/html; charset=utf-8",
		"GET /a=200 @FEED.XML":  "application/xml",
		"GET /a=200 @BLOB.BIN":  "application/octet-stream",
		"GET /a=200 @.JSON":     "text/plain; charset=utf-8",
		"GET /a=200 @.RAW":      "application/octet-stream",
	} {
		rule, err := ParseHTTPResponseRule(spec, dir)
		if err != nil || *rule.ContentType != want {
			t.Fatalf("%s: %#v, %v", spec, rule, err)
		}
	}
	binary, _ := ParseHTTPResponseRule("GET /a=200 @BLOB.BIN", dir)
	if !binary.BodyBase64 || binary.Body != "/w==" {
		t.Fatalf("binary rule: %#v", binary)
	}
	if got := binary.ResponseBytes("GET"); string(got[len(got)-1:]) != "\xff" {
		t.Fatalf("base64 body was not decoded: %q", got)
	}
	// Lenient decoding matches upstream: line breaks and padding are skipped.
	if got := string(decodeBase64Lenient([]byte("aGVs\nbG8="))); got != "hello" {
		t.Fatalf("lenient base64 = %q", got)
	}
}

func TestHTTPRuleHelpers(t *testing.T) {
	for input, want := range map[string]string{
		"http://host/a": "host/a", "https://host": "host", "HTTPS://Host/x": "Host/x",
		"Http://h": "h", "ftp://host": "", "/a": "", "http:/": "",
	} {
		got, ok := stripHTTPScheme(input)
		if got != want || ok != (want != "") {
			t.Fatalf("stripHTTPScheme(%q) = %q, %v", input, got, ok)
		}
	}
	for input, want := range map[string]string{
		"http://host/a?b": "/a?b", "http://host?x": "/?x", "http://host": "/",
		"HTTPS://host/p": "/p", "?x": "/?x", "/a": "/a",
	} {
		if got := requestPath(input); got != want {
			t.Fatalf("requestPath(%q) = %q, want %q", input, got, want)
		}
	}
	for _, tc := range []struct {
		pattern, text string
		want          bool
	}{
		{"/api/*", "/api/users", true}, {"*", "", true}, {"/a/*/b/*", "/a/x/b/y/z", true},
		{"*.json", "data.json", true}, {"/exact", "/exact/more", false},
		{"/api/*/b", "/api/x/c", false}, {"/a", "", false}, {"/a/*", "/aaaaaé", false},
	} {
		if got := globMatch(tc.pattern, tc.text); got != tc.want {
			t.Fatalf("globMatch(%q, %q) = %v", tc.pattern, tc.text, got)
		}
	}
	for _, tc := range []struct{ ext, text, want string }{
		{"json", "ok", "application/json"}, {"xml", "{}", "application/xml"},
		{"html", "{}", "text/html; charset=utf-8"}, {"htm", "[]", "text/html; charset=utf-8"},
		{"txt", `{"a": 1}`, "text/plain; charset=utf-8"}, {"", ` {"a": 1}`, "application/json"},
		{"", " \n\t[1, 2]", "application/json"}, {"", "ok", "text/plain; charset=utf-8"},
		{"csv", `["a", "b"]`, "application/json"}, {"JSON", "ok", "text/plain; charset=utf-8"},
	} {
		if got := inferContentType(tc.ext, tc.text); got != tc.want {
			t.Fatalf("inferContentType(%q, %q) = %q, want %q", tc.ext, tc.text, got, tc.want)
		}
	}
	for status, want := range map[uint16]string{
		200: "OK", 204: "No Content", 404: "Not Found", 429: "Too Many Requests",
		503: "Service Unavailable", 418: "Status", 207: "Status",
	} {
		if got := statusReason(status); got != want {
			t.Fatalf("statusReason(%d) = %q, want %q", status, got, want)
		}
	}
}
