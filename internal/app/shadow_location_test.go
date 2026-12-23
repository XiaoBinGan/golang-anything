package app

import (
	"encoding/json"
	"strings"
	"testing"
)

func shadowBodyProblem(t *testing.T, original, build string) ShadowProblem {
	t.Helper()
	problems := compareShadowResponses(
		&wireResponse{Code: 200, Body: []byte(original)},
		&wireResponse{Code: 200, Body: []byte(build)},
	)
	if len(problems) != 1 || problems[0].Field != "body" {
		t.Fatalf("compare %q with %q = %+v, want one body problem", original, build, problems)
	}
	if problems[0].FirstDifferentByte == nil || problems[0].OriginalLength == nil || problems[0].BuildLength == nil {
		t.Fatalf("body problem lost its byte/length attribution: %+v", problems[0])
	}
	return problems[0]
}

func TestShadowBodyLocatesNestedJSONPathKindAndCause(t *testing.T) {
	const quotedKeyPath = `$["#9b486fc1ad24b5ac"].plan`
	for _, tc := range []struct {
		name     string
		original string
		build    string
		path     string
		kind     string
		cause    string
	}{
		{
			name:     "nested array value",
			original: `{"items":[{"name":"abc"},{"name":"abcdef"}]}`,
			build:    `{"items":[{"name":"abc"},{"name":"abXdef"}]}`,
			path:     "$.items[1].name",
			kind:     "value",
		},
		{
			name:     "quoted key is redacted",
			original: `{"alice@example.com":{"plan":"pro"}}`,
			build:    `{"alice@example.com":{"plan":"free"}}`,
			path:     quotedKeyPath,
			kind:     "value",
		},
		{
			name:     "letter case cause",
			original: `{"user":{"name":"Hello"}}`,
			build:    `{"user":{"name":"hello"}}`,
			path:     "$.user.name",
			kind:     "value",
			cause:    "letter case",
		},
		{
			name:     "whitespace cause",
			original: `{"text":"a  b"}`,
			build:    `{"text":"a b"}`,
			path:     "$.text",
			kind:     "value",
			cause:    "whitespace",
		},
		{
			name:     "unicode cause",
			original: `{"text":"café"}`,
			build:    `{"text":"cafe"}`,
			path:     "$.text",
			kind:     "value",
			cause:    "unicode",
		},
		{
			name:     "int versus float cause",
			original: `{"count":1}`,
			build:    `{"count":1.0}`,
			path:     "$.count",
			kind:     "value",
			cause:    "int vs float",
		},
		{
			name:     "float rounding cause",
			original: `{"ratio":0.30000000000000004}`,
			build:    `{"ratio":0.3}`,
			path:     "$.ratio",
			kind:     "value",
			cause:    "float rounding",
		},
		{
			name:     "number as text is a type difference",
			original: `{"count":1}`,
			build:    `{"count":"1"}`,
			path:     "$.count",
			kind:     "type",
			cause:    "number as text",
		},
		{
			name:     "wire number marker is a type and cause",
			original: `{"count":1}`,
			build:    `{"count":{"$float":"1.0"}}`,
			path:     "$.count",
			kind:     "type",
			cause:    "int vs float",
		},
		{
			name:     "missing key",
			original: `{"a":1,"b":2}`,
			build:    `{"a":1}`,
			path:     "$.b",
			kind:     "missing key",
		},
		{
			name:     "missing undefined key",
			original: `{"a":{"$undefined":true},"b":1}`,
			build:    `{"b":1}`,
			path:     "$.a",
			kind:     "missing key",
			cause:    "undefined vs missing",
		},
		{
			name:     "extra quoted key",
			original: `{"a":1}`,
			build:    `{"a":1,"my key":2}`,
			path:     `$["#1eb81f5c157135e6"]`,
			kind:     "extra key",
		},
		{
			name:     "array length",
			original: `{"items":[1,2,3]}`,
			build:    `{"items":[1,2]}`,
			path:     "$.items",
			kind:     "length",
		},
		{
			name:     "root array index",
			original: `[1,2]`,
			build:    `[1,3]`,
			path:     "$[1]",
			kind:     "value",
		},
		{
			name:     "null versus undefined",
			original: `{"value":null}`,
			build:    `{"value":{"$undefined":true}}`,
			path:     "$.value",
			kind:     "type",
			cause:    "null vs undefined",
		},
		{
			name:     "same JSON formatting only",
			original: `{"a":1}`,
			build:    `{ "a": 1 }`,
			kind:     "formatting",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			problem := shadowBodyProblem(t, tc.original, tc.build)
			if problem.Path != tc.path || problem.Shape != tc.kind || problem.Cause != tc.cause {
				t.Fatalf("problem = %+v, want path=%q shape=%q cause=%q", problem, tc.path, tc.kind, tc.cause)
			}
			raw, err := json.Marshal(problem)
			if err != nil {
				t.Fatal(err)
			}
			for _, secret := range []string{"alice", "my key", "café", "abcdef"} {
				if strings.Contains(string(raw), secret) {
					t.Fatalf("body problem leaked %q: %s", secret, raw)
				}
			}
		})
	}
}

func TestShadowBodyFallbackKeepsTextShape(t *testing.T) {
	for _, tc := range []struct{ name, original, build string }{
		{"plain text", "hello", "hallo"},
		{"scalar JSON", "12", "13"},
		{"JSON versus text", `{"a":1}`, "text"},
		{"invalid JSON", `{"a":`, `{"b":`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			problem := shadowBodyProblem(t, tc.original, tc.build)
			if problem.Shape != "differs" || problem.Path != "" || problem.Cause != "" {
				t.Fatalf("fallback problem = %+v, want the pathless differs shape", problem)
			}
		})
	}
}

func TestShadowPathAndKeyAttributionHelpers(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"$.items[2].name", "$.items[].name"},
		{"$[0].a[12]", "$[].a[]"},
		{"$.a", "$.a"},
		{`$["a[3]"]`, `$["a[3]"]`},
		{`$["a[3]"].b[1]`, `$["a[3]"].b[]`},
		{`$["a\"[7]"][0]`, `$["a\"[7]"][]`},
	} {
		if got := shadowWithoutIndices(tc.in); got != tc.want {
			t.Errorf("shadowWithoutIndices(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	for _, tc := range []struct{ path, key, want string }{
		{"$", "name", "$.name"},
		{"$", "_x", "$._x"},
		{"$", "$ref", "$.$ref"},
		{"$.items[0]", "name", "$.items[0].name"},
		{"$", "1x", `$["1x"]`},
		{"$", "a b", `$["a b"]`},
		{"$", "", `$[""]`},
		{"$", `a"b`, `$["a\"b"]`},
	} {
		if got := shadowKeyPath(tc.path, tc.key); got != tc.want {
			t.Errorf("shadowKeyPath(%q, %q) = %q, want %q", tc.path, tc.key, got, tc.want)
		}
	}
	for _, tc := range []struct{ in, want string }{
		{`$.rows[0]["a b"]`, `$.rows[0]["#e0bf0bb6699bfcd0"]`},
		{`$["a\"b"].x`, `$["#aea405f405787fda"].x`},
		{`$["alice@example.com"].plan`, `$["#9b486fc1ad24b5ac"].plan`},
		{`$.plain`, `$.plain`},
	} {
		got := shadowRedactPath(tc.in)
		if got != tc.want {
			t.Errorf("shadowRedactPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
