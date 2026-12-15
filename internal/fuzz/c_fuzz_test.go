package fuzz

import (
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
)

func TestCFuzzSourceIncludesTheUnitAndCalls(t *testing.T) {
	src := cFuzzSource("/tmp/m.c", false, []cases.Case{
		{Fn: "twice", Args: []any{int64(3)}},
	}, map[string][]string{"twice": {"int"}}, map[string]string{"twice": "int"})
	for _, want := range []string{
		`#include "/tmp/m.c"`,
		`emit_int("twice", "[3]", twice(3L));`,
		`static void emit_float(`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("source does not contain %q:\n%s", want, src)
		}
	}
}
