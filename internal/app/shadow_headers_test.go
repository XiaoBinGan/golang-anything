package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeShadowHeaderCase(t *testing.T, repo, name, content string) {
	t.Helper()
	dir := filepath.Join(CasesDir(repo), HTTPDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("create HTTP cases directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatalf("write HTTP case %s: %v", name, err)
	}
}

func TestLoadShadowHeaderRulesScopesOptionalAndNoisyHeaders(t *testing.T) {
	repo := t.TempDir()
	writeShadowHeaderCase(t, repo, "get.toml", `
[request]
method = "GET"
path = "/v1/users?active=1"

[response]
status = 200
literal = ["header X-Literal"]
optional_headers = ["X-Debug"]

[response.headers]
set-cookie = "id=[..]"
x-literal = "[..]"
x-stable = "same"
`)
	writeShadowHeaderCase(t, repo, "post.toml", `
[request]
method = "POST"
path = "/v1/users?active=1"

[response]
status = 200

[response.headers]
x-post-id = "post-[..]"
`)

	index := loadShadowHeaderRules(repo)
	if index == nil {
		t.Fatal("loadShadowHeaderRules returned no index")
	}
	get := index.forRequest("GET", "/v1/users?active=1")
	if !get.optional["x-debug"] || !get.noisy["set-cookie"] {
		t.Fatalf("GET rules = %+v, want optional x-debug and noisy set-cookie", get)
	}
	if get.noisy["x-literal"] {
		t.Fatalf("literal header was marked noisy: %+v", get)
	}
	if get.noisy["x-stable"] || len(get.noisy) != 1 || len(get.optional) != 1 {
		t.Fatalf("GET rules picked up unrelated headers: %+v", get)
	}
	post := index.forRequest("POST", "/v1/users?active=1")
	if len(post.optional) != 0 || len(post.noisy) != 1 || !post.noisy["x-post-id"] {
		t.Fatalf("POST rules = %+v, want only noisy x-post-id", post)
	}
	for _, request := range []struct {
		method string
		target string
	}{
		{"GET", "/v1/users"},
		{"GET", "/v1/users?active=2"},
		{"get", "/v1/users?active=1"},
		{"POST", "/v10/users?active=1"},
	} {
		rules := index.forRequest(request.method, request.target)
		if len(rules.optional) != 0 || len(rules.noisy) != 0 {
			t.Errorf("%s %s inherited another request's header rules: %+v", request.method, request.target, rules)
		}
	}
}

func TestShadowHeaderRulesPreservePresenceAndCompareOtherValues(t *testing.T) {
	rules := shadowHeaderRules{
		optional: map[string]bool{"x-debug": true},
		noisy:    map[string]bool{"set-cookie": true},
	}
	response := func(headers ...httpHeader) *wireResponse {
		return &wireResponse{Code: 200, Headers: headers, Body: []byte(`{"ok":true}`)}
	}
	contentType := httpHeader{Name: "Content-Type", Value: "application/json"}

	original := response(
		contentType,
		httpHeader{Name: "Set-Cookie", Value: "id=one"},
		httpHeader{Name: "X-Debug", Value: "debug-one"},
		httpHeader{Name: "ETag", Value: `"one"`},
	)
	build := response(
		contentType,
		httpHeader{Name: "Set-Cookie", Value: "id=two"},
		httpHeader{Name: "ETag", Value: `"two"`},
	)
	if problems := compareShadowResponsesWithNormalizerAndRules(original, build, nil, rules); len(problems) != 0 {
		t.Fatalf("optional absence, noisy value and presence-only tag = %+v, want no differences", problems)
	}

	missingNoisy := response(
		contentType,
		httpHeader{Name: "X-Debug", Value: "debug-one"},
		httpHeader{Name: "ETag", Value: `"one"`},
	)
	if problems := compareShadowResponsesWithNormalizerAndRules(original, missingNoisy, nil, rules); len(problems) != 1 ||
		problems[0].Field != "header set-cookie" || problems[0].Shape != "missing" {
		t.Fatalf("missing noisy header = %+v, want header set-cookie missing", problems)
	}

	extraNoisy := response(
		contentType,
		httpHeader{Name: "Set-Cookie", Value: "id=two"},
		httpHeader{Name: "X-Debug", Value: "debug-one"},
		httpHeader{Name: "ETag", Value: `"two"`},
	)
	withoutCookie := response(
		contentType,
		httpHeader{Name: "X-Debug", Value: "debug-one"},
		httpHeader{Name: "ETag", Value: `"one"`},
	)
	if problems := compareShadowResponsesWithNormalizerAndRules(withoutCookie, extraNoisy, nil, rules); len(problems) != 1 ||
		problems[0].Field != "header set-cookie" || problems[0].Shape != "extra" {
		t.Fatalf("extra noisy header = %+v, want header set-cookie extra", problems)
	}

	changedDebug := response(
		contentType,
		httpHeader{Name: "Set-Cookie", Value: "id=two"},
		httpHeader{Name: "X-Debug", Value: "debug-two"},
		httpHeader{Name: "ETag", Value: `"two"`},
	)
	if problems := compareShadowResponsesWithNormalizerAndRules(original, changedDebug, nil, rules); len(problems) != 0 {
		t.Fatalf("optional header present with another value = %+v, want no difference", problems)
	}

	if problems := compareShadowResponsesWithNormalizerAndRules(original, build, nil, shadowHeaderRules{}); len(problems) != 2 ||
		problems[0].Field != "header set-cookie" || problems[0].Shape != "differs" ||
		problems[1].Field != "header x-debug" || problems[1].Shape != "missing" {
		t.Fatalf("without recorded rules = %+v, want set-cookie and x-debug differences", problems)
	}
}

func TestLoadShadowHeaderRulesMalformedCaseDisablesRules(t *testing.T) {
	repo := t.TempDir()
	writeShadowHeaderCase(t, repo, "good.toml", `
[request]
method = "GET"
path = "/good"

[response]
status = 200
optional_headers = ["x-debug"]
`)
	writeShadowHeaderCase(t, repo, "bad.toml", `
[request]
method = "GET"

[response]
status = 200
optional_headers = ["x-debug"]
`)
	if index := loadShadowHeaderRules(repo); index != nil {
		t.Fatalf("malformed HTTP case left header rules enabled: %+v", index)
	}
}

func TestShadowAppliesRecordedHeaderRulesToExactRequest(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Set-Cookie", "id=original")
		w.Header().Set("X-Debug", "debug=original")
		w.WriteHeader(200)
		_, _ = io.WriteString(w, shadowOKBody)
	}))
	defer upstream.Close()

	repo := t.TempDir()
	writeShadowHeaderCase(t, repo, "capture-0000000001.toml", `
[request]
method = "GET"
path = "/users?active=1"

[response]
status = 200
optional_headers = ["x-debug"]

[response.headers]
content-type = "application/json"
set-cookie = "id=[..]"
`)
	session := startShadowSession(t, ShadowOptions{
		Repo:     repo,
		Build:    shadowBuild(t, "headerrules"),
		Upstream: strings.TrimPrefix(upstream.URL, "http://"),
		Requests: 2,
		Timeout:  5 * time.Second,
	})
	for _, target := range []string{"/users?active=1", "/users?active=2"} {
		if status, body, _ := shadowDo(t, shadowClient(), session.addr, "GET", target, nil, ""); status != 200 || string(body) != shadowOKBody {
			t.Fatalf("relayed %s = %d %q", target, status, body)
		}
	}
	outcome := session.finish(t)
	if outcome.Requests != 2 || outcome.Compared != 2 || outcome.Matched != 1 || len(outcome.Mismatches) != 1 {
		t.Fatalf("unexpected outcome: %+v", outcome)
	}
	failure := outcome.Mismatches[0]
	if failure.Case != "GET "+shadowHash("/users?active=2") {
		t.Fatalf("mismatch case = %q, want the unrecorded query", failure.Case)
	}
	fields := make([]string, 0, len(failure.Problems))
	for _, problem := range failure.Problems {
		fields = append(fields, problem.Field)
	}
	if strings.Join(fields, ",") != "header set-cookie,header x-debug" {
		t.Fatalf("unrecorded query differences = %v, want set-cookie and x-debug", fields)
	}
}
