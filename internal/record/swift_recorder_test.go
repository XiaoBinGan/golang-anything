package record

import "strings"
import "testing"

func TestSwiftRecorderUsesExternalLabelsAndInputs(t *testing.T) {
	plan := map[string]planEntry{
		"twice": {Path: "twice", Types: []string{"int"}, Returns: "int", Labels: []string{"_"}},
		"pad":   {Path: "pad", Types: []string{"String", "int"}, Returns: "String", Labels: []string{"text", "width"}},
	}
	src := swiftRecorder(plan, map[string]bool{"twice": true}, []inputCall{
		{Fn: "twice", Args: []any{int64(5)}},
		{Fn: "pad", Args: []any{"x", int64(2)}},
	})
	if !strings.Contains(src, "twice(5)") {
		t.Errorf("extra input call twice(5) is missing:\n%s", src)
	}
	if strings.Contains(src, "pad(") {
		t.Errorf("--only twice still generated a pad() call")
	}
	src = swiftRecorder(plan, nil)
	for _, want := range []string{"pad(text: ", "width: ", "emit(\"pad\""} {
		if !strings.Contains(src, want) {
			t.Errorf("source does not contain %q:\n%s", want, src)
		}
	}
	if got := swiftQuote("a\"b"); got != `"a\"b"` {
		t.Errorf("swiftQuote = %s", got)
	}
}

func TestSwiftLiteralHandlesNarrowNumbersAndFloat32(t *testing.T) {
	cases := []struct {
		v       any
		dialect string
		want    string
	}{
		{int64(7), "long", "7"},
		{int64(7), "sbyte", "7"},
		{int64(-9223372036854775808), "long", "Int64.min"},
		{0.5, "float32", "Float(0.5)"},
		{0.5, "float", "0.5"},
	}
	for _, c := range cases {
		got, ok := SwiftLiteral(c.v, c.dialect)
		if !ok || got != c.want {
			t.Errorf("SwiftLiteral(%v, %q) = (%s, %v), want %s", c.v, c.dialect, got, ok, c.want)
		}
	}
}
