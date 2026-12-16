package fuzz

import (
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
)

func TestSwiftFuzzSourceUsesLabelsAndLiteralHelpers(t *testing.T) {
	src := swiftFuzzSource([]cases.Case{
		{Fn: "twice", Args: []any{int64(3)}},
		{Fn: "pad", Args: []any{"x", int64(2)}},
	}, map[string]string{"twice": "twice", "pad": "pad"},
		map[string][]string{"twice": {"int"}, "pad": {"String", "int"}},
		map[string][]string{"twice": {"_"}, "pad": {"text", "width"}},
		map[string]string{"twice": "int", "pad": "String"})
	for _, want := range []string{
		"let r0 = twice(3)",
		`let r1 = pad(text: "x", width: 2)`,
		`emit("pad", "[\"x\",2]", jq(String(r1)))`,
		`func jd(`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("source does not contain %q:\n%s", want, src)
		}
	}
}
