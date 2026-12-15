package fuzz

import (
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
)

func TestJavaFuzzSourceWritesTheCallsAndTheHelpers(t *testing.T) {
	calls := []cases.Case{
		{Fn: "isAscii", Args: []any{"a"}},
		{Fn: "compare", Args: []any{"a", "b"}},
	}
	src := javaFuzzSource("CharUtils", "org.apache.commons.lang3", calls, map[string][]string{
		"isAscii": {"char"}, "compare": {"char", "char"},
	})
	for _, want := range []string{
		"import org.apache.commons.lang3.CharUtils;",
		`CharUtils.isAscii('a')`,
		`CharUtils.compare('a', 'b')`,
		`catch (Throwable t) { fail("isAscii", `,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("source does not contain %q:\n%s", want, src)
		}
	}
}
