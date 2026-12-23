package app

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestShadowBodyLocationClassifiesNestedPathAndCause(t *testing.T) {
	emailPath := `$["#9b486fc1ad24b5ac"].plan`
	for _, tc := range []struct {
		name, expected, actual, path, cause string
	}{
		{
			name:     "quoted key with letter case cause",
			expected: `{"alice@example.com":{"plan":"HunterSecret"}}`,
			actual:   `{"alice@example.com":{"plan":"hunterSecret"}}`,
			path:     emailPath,
			cause:    "letter case",
		},
		{
			name:     "array element with whitespace cause",
			expected: `{"items":[{"name":"a b"}]}`,
			actual:   `{"items":[{"name":"a  b"}]}`,
			path:     `$.items[0].name`,
			cause:    "whitespace",
		},
		{
			name:     "non-ASCII first difference",
			expected: `{"name":"café-secret"}`,
			actual:   `{"name":"cafe-secret"}`,
			path:     `$.name`,
			cause:    "unicode",
		},
		{
			name:     "integer against equal float",
			expected: `{"n":1}`,
			actual:   `{"n":1.0}`,
			path:     `$.n`,
			cause:    "int vs float",
		},
		{
			name:     "float differing in last digits",
			expected: `{"n":0.30000000000000004}`,
			actual:   `{"n":0.3}`,
			path:     `$.n`,
			cause:    "float rounding",
		},
		{
			name:     "number written as text",
			expected: `{"n":12}`,
			actual:   `{"n":"12"}`,
			path:     `$.n`,
			cause:    "number as text",
		},
		{
			name:     "missing nested key",
			expected: `{"alice@example.com":{"plan":1}}`,
			actual:   `{"alice@example.com":{}}`,
			path:     emailPath,
		},
		{
			name:     "extra nested key",
			expected: `{"alice@example.com":{}}`,
			actual:   `{"alice@example.com":{"plan":1}}`,
			path:     emailPath,
		},
		{
			name:     "different array length",
			expected: `{"items":[1,2]}`,
			actual:   `{"items":[1]}`,
			path:     `$.items`,
		},
		{
			name:     "same structured value written differently",
			expected: "{\"a\":1,\"b\":2}",
			actual:   "{\n \"b\": 2, \"a\": 1\n}",
			path:     "$",
		},
		{
			name:     "different root types",
			expected: `{}`,
			actual:   `[]`,
			path:     "$",
		},
		{
			name:     "plain text stays shape-only",
			expected: "alpha secret",
			actual:   "beta secret",
		},
		{
			name:     "JSON scalar stays shape-only",
			expected: `"secret"`,
			actual:   `"other"`,
		},
		{
			name:     "one non-JSON body",
			expected: `{"a":1}`,
			actual:   `not json`,
		},
		{
			name:     "trailing JSON value",
			expected: `{"a":1}`,
			actual:   `{"a":2} {}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, cause := shadowBodyLocation([]byte(tc.expected), []byte(tc.actual))
			if path != tc.path || cause != tc.cause {
				t.Fatalf("shadowBodyLocation() = (%q, %q), want (%q, %q)", path, cause, tc.path, tc.cause)
			}
		})
	}
}

func TestShadowBodyProblemKeepsPathAndCauseWithoutValues(t *testing.T) {
	problems := compareShadowResponses(
		&wireResponse{Code: 200, Body: []byte(`{"alice@example.com":{"plan":"hunter2-value"}}`)},
		&wireResponse{Code: 200, Body: []byte(`{"alice@example.com":{"plan":"Hunter2-value"}}`)},
	)
	if len(problems) != 1 || problems[0].Field != "body" || problems[0].Shape != "differs" {
		t.Fatalf("problems = %+v, want one body difference", problems)
	}
	emailPath := `$["#9b486fc1ad24b5ac"].plan`
	if problems[0].Path != emailPath || problems[0].Cause != "letter case" {
		t.Fatalf("body path/cause = (%q, %q), want (%q, letter case)", problems[0].Path, problems[0].Cause, emailPath)
	}
	raw, err := json.Marshal(problems)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"alice@example.com", "hunter2-value", "Hunter2-value"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("problem JSON leaked %q: %s", secret, raw)
		}
	}
}

func TestShadowNestedBodyDifferencesGroupByIndexFreeShape(t *testing.T) {
	failure := func(caseName, expected, actual string) ShadowFailure {
		return ShadowFailure{
			Case: caseName,
			Problems: compareShadowResponses(
				&wireResponse{Code: 200, Body: []byte(expected)},
				&wireResponse{Code: 200, Body: []byte(actual)},
			),
		}
	}
	groups := groupShadowMismatches([]ShadowFailure{
		failure("GET first", `{"items":[{"name":"Al"}]}`, `{"items":[{"name":"al"}]}`),
		failure("GET second", `{"items":[{"id":0},{"id":1},{"name":"Bo"}]}`, `{"items":[{"id":0},{"id":1},{"name":"bo"}]}`),
		failure("GET plain", `{"items":[{"name":"Al"}]}`, `{"items":[{"name":"Bl"}]}`),
	})
	want := []ShadowGroup{
		{ID: "4cab0ff0", Channel: "body", Path: "$.items[].name", Kind: "differs", Cause: "letter case", Cases: 2, Example: "GET first"},
		{ID: "06ec56d4", Channel: "body", Path: "$.items[].name", Kind: "differs", Cases: 1, Example: "GET plain"},
	}
	if len(groups) != len(want) {
		t.Fatalf("groups = %+v, want %d groups", groups, len(want))
	}
	for i := range want {
		if groups[i] != want[i] {
			t.Errorf("groups[%d] = %+v, want %+v", i, groups[i], want[i])
		}
	}
}
