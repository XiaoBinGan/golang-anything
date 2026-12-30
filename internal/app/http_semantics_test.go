package app

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHTTPWildcardMatch(t *testing.T) {
	tests := []struct {
		pattern, text string
		want          bool
	}{
		{"same", "same", true},
		{"same", "other", false},
		{"a[..]b", "ab", true},
		{"a[..]b", "axyzb", true},
		{"a[..]b[..]c", "a1b2c", true},
		{"[..]", "", true},
		{"[..]", "one line", true},
		{"[..]", "two\nlines", false},
		{"a[..]b", "a\nb", false},
		{"a\n...\nb", "a\nb", true},
		{"a\n...\nb", "a\nx\ny\nb", true},
		{"a\n...\nb", "ax\nb", false},
		{"a\n...\nb", "a\nx\ny\nbx", false},
		{"...", "x\ny", true},
		{"...", "", true},
		{"a\n...\n", "a\n", true},
		{"a\n...\n", "a\nx\n", true},
		{"value[..]", "value [..] literal", true}, // the wildcard consumes literal-looking text
	}
	for _, test := range tests {
		if got := httpWildcardMatch(test.pattern, test.text); got != test.want {
			t.Errorf("httpWildcardMatch(%q, %q) = %v, want %v", test.pattern, test.text, got, test.want)
		}
	}
}

func TestCompareHTTPReplayResponseAppliesWildcardsAndLiterals(t *testing.T) {
	headers := http.Header{
		"X-At":         {"2024-01-02T03:04:05Z"},
		"X-Fixed":      {"axb"},
		"X-Literal":    {"literal[..]"},
		"Content-Type": {"text/plain; charset=utf-8"},
	}
	fixture := &httpReplayFixture{
		status: 200,
		responseHeaders: map[string]string{
			"x-at":         "2024-01-02T03:04:05Z",
			"x-fixed":      "a[..]b",
			"x-literal":    "literal[..]",
			"content-type": "text/plain; charset=utf-8",
		},
		literals:     map[string]bool{"header x-literal": true},
		responseBody: []byte("hello [..]!\n...\nbye"),
	}
	if why := compareHTTPReplayResponse(fixture, 200, headers, []byte("hello world!\nline one\nline two\nbye")); why != "" {
		t.Fatalf("wildcard comparison reported %q", why)
	}

	// A literal body is compared byte for byte even when it looks like a pattern.
	literalBody := *fixture
	literalBody.literals = map[string]bool{"body": true, "header x-literal": true}
	if why := compareHTTPReplayResponse(&literalBody, 200, headers, []byte("hello world!\nbye")); !strings.Contains(why, "body differs") {
		t.Fatalf("literal body comparison reported %q", why)
	}

	// A binary body is also compared as bytes; wildcard-shaped text in it is data.
	binaryBody := *fixture
	binaryBody.binary = true
	if why := compareHTTPReplayResponse(&binaryBody, 200, headers, []byte("hello world!\nbye")); !strings.Contains(why, "body differs") {
		t.Fatalf("binary body comparison reported %q", why)
	}

	badHeader := http.Header{
		"X-At": {"2024-01-02T03:04:05Z"}, "X-Fixed": {"nope"},
		"X-Literal": {"literal[..]"}, "Content-Type": {"text/plain; charset=utf-8"},
	}
	if why := compareHTTPReplayResponse(fixture, 200, badHeader, []byte("hello [..]!\n...\nbye")); !strings.Contains(why, `header "x-fixed" differs`) {
		t.Fatalf("nonmatching wildcard header reported %q", why)
	}
	badLiteral := http.Header{
		"X-At": {"2024-01-02T03:04:05Z"}, "X-Fixed": {"axb"},
		"X-Literal": {"literal-value"}, "Content-Type": {"text/plain; charset=utf-8"},
	}
	if why := compareHTTPReplayResponse(fixture, 200, badLiteral, []byte("hello [..]!\n...\nbye")); !strings.Contains(why, `header "x-literal" differs`) {
		t.Fatalf("literal wildcard-shaped header reported %q", why)
	}
}

func TestCompareHTTPReplayResponseAppliesNormalizer(t *testing.T) {
	normalize, err := NewOutputNormalizer(&Config{Normalize: []string{"timestamps"}})
	if err != nil {
		t.Fatal(err)
	}
	fixture := &httpReplayFixture{
		status:          200,
		responseHeaders: map[string]string{"x-at": "2024-01-02T03:04:05Z"},
		responseBody:    []byte("at 2024-01-02T03:04:05Z"),
	}
	headers := http.Header{"X-At": {"2026-12-25T11:00:00+08:00"}}
	body := []byte("at 2026-12-25T11:00:00+08:00")
	if why := compareHTTPReplayResponse(fixture, 200, headers, body); why == "" {
		t.Fatal("un-normalized comparison unexpectedly matched")
	}
	if why := compareHTTPReplayResponseNormalized(fixture, 200, headers, body, normalize); why != "" {
		t.Fatalf("normalized comparison reported %q", why)
	}
}

func TestHTTPReplayFieldMatchesEffectsSemantics(t *testing.T) {
	normalize, err := NewOutputNormalizer(&Config{Normalize: []string{"timestamps"}})
	if err != nil {
		t.Fatal(err)
	}
	fixture := &httpReplayFixture{}
	expected := []byte("GET http://example.test/at/2024-01-02T03:04:05Z\n[..]\n...\n")
	actual := []byte("GET http://example.test/at/2026-12-25T11:00:00+08:00\nextra\nlines\n")
	if !httpReplayFieldMatches(fixture, "effects", expected, actual, normalize) {
		t.Fatal("effects wildcard and normalizer did not match")
	}
	fixture.literals = map[string]bool{"effects": true}
	if httpReplayFieldMatches(fixture, "effects", []byte("one[..]"), []byte("one-two"), nil) {
		t.Fatal("literal effects were matched as a wildcard")
	}
}

func TestHTTPReplayManifestCarriesNormalizers(t *testing.T) {
	repo := t.TempDir()
	casesDir := filepath.Join(repo, Dir)
	if err := os.MkdirAll(casesDir, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest, err := json.Marshal(map[string]any{
		"http":      map[string]any{"fixtures": []string{"http/capture-0000000001.toml"}},
		"normalize": []string{"timestamps"},
	})
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(casesDir, ConfigFile)
	if err := os.WriteFile(configPath, manifest, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := loadHTTPReplayManifest(configPath)
	if err != nil {
		t.Fatalf("loadHTTPReplayManifest: %v", err)
	}
	if loaded.normalize == nil || loaded.normalize.Apply("2024-01-02T03:04:05Z") != "<timestamp>" {
		t.Fatalf("manifest normalizer = %#v", loaded.normalize)
	}
	bad, err := json.Marshal(map[string]any{
		"http":      map[string]any{"fixtures": []string{"http/capture-0000000001.toml"}},
		"normalize": []string{"missing"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, bad, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadHTTPReplayManifest(configPath); err == nil || !strings.Contains(err.Error(), `unknown normalizer "missing"`) {
		t.Fatalf("bad normalizer error = %v", err)
	}
}

func TestReplayHTTPAppliesManifestNormalizer(t *testing.T) {
	repo := t.TempDir()
	casesDir := filepath.Join(repo, Dir)
	if err := os.MkdirAll(casesDir, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest, err := json.Marshal(map[string]any{
		"http":      map[string]any{"fixtures": []string{"http/capture-0000000001.toml"}},
		"normalize": []string{"timestamps"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(casesDir, ConfigFile), manifest, 0o600); err != nil {
		t.Fatal(err)
	}
	writeHTTPReplayTestFixture(t, repo, "capture-0000000001", httpReplayTestFixture{
		method:          "GET",
		path:            "/dynamic",
		status:          http.StatusOK,
		responseHeaders: map[string]string{"content-type": "text/plain; charset=utf-8", "x-at": "2024-01-02T03:04:05Z"},
		responseBody:    "at 2024-01-02T03:04:05Z",
	})
	outcome, err := ReplayHTTP(repo, HTTPReplayOptions{
		Build:        httpReplayTestBuild(t, "dynamic"),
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
