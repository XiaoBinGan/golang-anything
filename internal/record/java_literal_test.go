package record

import "testing"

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
