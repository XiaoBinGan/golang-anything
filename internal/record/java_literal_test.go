package record

import (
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
