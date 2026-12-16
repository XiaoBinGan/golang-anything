package record

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestJavaLiteralUsesTheDialectForOneRuneStrings(t *testing.T) {
	cases := []struct {
		value   string
		dialect []string
		want    string
	}{
		{"a", nil, "'a'"},
		{"a", []string{"char"}, "'a'"},
		{"a", []string{"String"}, `"a"`},
		{"abc", []string{"String"}, `"abc"`},
		{"abc", []string{"String"}, `"abc"`},
	}
	for _, c := range cases {
		if got := JavaLiteral(c.value, c.dialect...); got != c.want {
			t.Errorf("JavaLiteral(%q, %v) = %s, want %s", c.value, c.dialect, got, c.want)
		}
	}
}

func TestCRecorderCppHasAStringOverloadForStdString(t *testing.T) {
	plan := map[string]planEntry{
		"echo": {Path: "echo", Types: []string{"String"}, Returns: "String"},
	}
	src := cRecorder(plan, true, nil)
	if !strings.Contains(src, "static void emit_str(const char *fn, const char *args, const std::string &v)") {
		t.Errorf("the C++ harness has no std::string overload of emit_str")
	}
}

func TestStringJSONKeepsAstralRunesValid(t *testing.T) {
	const emoji = "😀"
	got := stringJSON(emoji)
	if !strings.Contains(got, emoji) {
		t.Errorf("stringJSON(%q) = %s, want the rune kept as UTF-8", emoji, got)
	}
	var back string
	if err := json.Unmarshal([]byte(got), &back); err != nil {
		t.Fatalf("stringJSON produced invalid JSON: %v (%s)", err, got)
	}
	if back != emoji {
		t.Errorf("round trip = %q, want %q", back, emoji)
	}
}

func TestJavaLiteralWritesNarrowIntegerLiterals(t *testing.T) {
	cases := []struct {
		n       int64
		dialect string
		want    string
	}{
		{7, "short", "(short)7"},
		{7, "byte", "(byte)7"},
		{7, "long", "7L"},
		{-9223372036854775808, "long", "Long.MIN_VALUE"},
	}
	for _, c := range cases {
		if got := JavaLiteral(c.n, c.dialect); got != c.want {
			t.Errorf("JavaLiteral(%d, %q) = %s, want %s", c.n, c.dialect, got, c.want)
		}
	}
}
