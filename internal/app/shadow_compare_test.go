package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSameShadowMediaType(t *testing.T) {
	for _, tc := range []struct {
		name string
		a    string
		b    string
		want bool
	}{
		{"identical values", "text/plain; a=1", "text/plain; a=1", true},
		{"json charset is optional", "application/json; charset=utf-8", "application/json", true},
		{"json charset case and parameter order", "application/json; charset=UTF-8; version=1", "application/json; version=1", true},
		{"json suffix charset is optional", "application/problem+json; charset=utf-8", "application/problem+json", true},
		{"json other charset is compared", "application/json; charset=latin-1", "application/json", false},
		{"plain charset is compared", "text/plain; charset=utf-8", "text/plain", false},
		{"charset value case is ignored", "text/plain; charset=UTF-8", "text/plain; charset=utf-8", true},
		{"parameter order is ignored", "text/plain; b=2; a=1", "text/plain; a=1; b=2", true},
		{"quoted parameter keeps its semicolon", `text/plain; a="x;y"; b=2`, `text/plain; b=2; a="x;y"`, true},
		{"quoted and unquoted values differ", `text/plain; a="x;y"`, `text/plain; a=x`, false},
		{"parameter names ignore case", "text/plain; A=1", "text/plain; a=1", true},
		{"parameter values keep case", "text/plain; a=X", "text/plain; a=x", false},
		{"media types differ", "text/plain", "application/json", false},
		{"empty parameters are ignored", "text/plain;", "text/plain", true},
		{"repeated parameter name is ambiguous", "text/plain; a=1; a=1", "text/plain; a=1", false},
	} {
		if got := sameShadowMediaType(tc.a, tc.b); got != tc.want {
			t.Errorf("%s: sameShadowMediaType(%q, %q) = %v, want %v", tc.name, tc.a, tc.b, got, tc.want)
		}
	}
}

func TestCompareShadowResponsesUsesRecordingNormalizers(t *testing.T) {
	normalize, err := NewOutputNormalizer(&Config{Normalize: []string{"timestamps"}})
	if err != nil {
		t.Fatalf("NewOutputNormalizer: %v", err)
	}
	original := &wireResponse{
		Code: 200,
		Headers: []httpHeader{
			{Name: "Content-Type", Value: "application/json; charset=utf-8"},
			{Name: "X-At", Value: "2024-01-02T03:04:05Z"},
			{Name: "X-Stable", Value: "same"},
		},
		Body: []byte(`{"at":"2024-01-02T03:04:05Z","value":"same"}`),
	}
	build := &wireResponse{
		Code: 200,
		Headers: []httpHeader{
			{Name: "Content-Type", Value: "application/json"},
			{Name: "X-At", Value: "2025-06-07T08:09:10Z"},
			{Name: "X-Stable", Value: "same"},
		},
		Body: []byte(`{"at":"2025-06-07T08:09:10Z","value":"same"}`),
	}
	if problems := compareShadowResponses(original, build); len(problems) != 2 ||
		problems[0].Field != "header x-at" || problems[1].Field != "body" {
		t.Fatalf("literal comparison = %+v, want the timestamp header and body", problems)
	}
	if problems := compareShadowResponsesWithNormalizer(original, build, normalize); len(problems) != 0 {
		t.Fatalf("normalized comparison = %+v, want no differences", problems)
	}

	build.Headers[2].Value = "different"
	problems := compareShadowResponsesWithNormalizer(original, build, normalize)
	if len(problems) != 1 || problems[0].Field != "header x-stable" || problems[0].Shape != "differs" {
		t.Fatalf("changed stable header = %+v, want only header x-stable", problems)
	}
}

func TestCompareShadowResponsesNormalizesJSONBeforeComparing(t *testing.T) {
	normalize, err := NewOutputNormalizer(&Config{Normalize: []string{"json"}})
	if err != nil {
		t.Fatalf("NewOutputNormalizer: %v", err)
	}
	original := &wireResponse{Code: 200, Headers: []httpHeader{{Name: "Content-Type", Value: "application/json"}}, Body: []byte(`{"b":2, "a":1}`)}
	build := &wireResponse{Code: 200, Headers: []httpHeader{{Name: "Content-Type", Value: "application/json"}}, Body: []byte(`{"a":1,"b":2}`)}
	if problems := compareShadowResponsesWithNormalizer(original, build, normalize); len(problems) != 0 {
		t.Fatalf("json-normalized comparison = %+v, want no differences", problems)
	}
	build.Body = []byte(`{"a":1,"b":3}`)
	problems := compareShadowResponsesWithNormalizer(original, build, normalize)
	if len(problems) != 1 || problems[0].Field != "body" || problems[0].FirstDifferentByte == nil {
		t.Fatalf("changed json body = %+v, want one body difference", problems)
	}
}

func TestShadowLoadsRecordingNormalizers(t *testing.T) {
	repo := t.TempDir()
	config := Config{Schema: ConfigSchema, Name: "server", Run: []string{"unused"}, Normalize: []string{"timestamps"}}
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := os.MkdirAll(CasesDir(repo), 0o700); err != nil {
		t.Fatalf("create cases directory: %v", err)
	}
	if err := os.WriteFile(ConfigPath(repo), raw, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("X-At", "2024-01-02T03:04:05Z")
		_, _ = io.WriteString(w, `{"at":"2024-01-02T03:04:05Z","value":"same"}`)
	}))
	defer upstream.Close()

	session := startShadowSession(t, ShadowOptions{
		Repo:     repo,
		Build:    shadowBuild(t, "normalized"),
		Upstream: strings.TrimPrefix(upstream.URL, "http://"),
		Requests: 1,
		Timeout:  5 * time.Second,
	})
	status, body, _ := shadowDo(t, shadowClient(), session.addr, "GET", "/normalized", nil, "")
	if status != 200 || !strings.Contains(string(body), "2024-01-02T03:04:05Z") {
		t.Fatalf("relayed original = %d %q", status, body)
	}
	outcome := session.finish(t)
	if outcome.Requests != 1 || outcome.Compared != 1 || outcome.Matched != 1 || len(outcome.Mismatches) != 0 {
		t.Fatalf("normalized shadow outcome = %+v, want one match", outcome)
	}
}

func TestShadowRejectsInvalidRecordingNormalizer(t *testing.T) {
	repo := t.TempDir()
	config := Config{Schema: ConfigSchema, Name: "server", Run: []string{"unused"}, Normalize: []string{"missing"}}
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := os.MkdirAll(CasesDir(repo), 0o700); err != nil {
		t.Fatalf("create cases directory: %v", err)
	}
	if err := os.WriteFile(ConfigPath(repo), raw, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	_, err = Shadow(ShadowOptions{
		Repo:     repo,
		Build:    shadowBuild(t, "ok"),
		Upstream: "127.0.0.1:1",
		Requests: 1,
		Timeout:  time.Second,
	}, nil)
	if err == nil || !strings.Contains(err.Error(), `unknown normalizer "missing"`) {
		t.Fatalf("Shadow error = %v, want the invalid normalizer", err)
	}
}
