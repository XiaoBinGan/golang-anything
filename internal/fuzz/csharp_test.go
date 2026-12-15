package fuzz

import (
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
)

func TestCSharpFuzzSourceWritesCallsAndHelpers(t *testing.T) {
	src := csharpFuzzSource("MathUtils", "Newtonsoft.Json.Utilities", []cases.Case{
		{Fn: "IntLength", Args: []any{int64(5)}},
		{Fn: "ApproxEquals", Args: []any{float64(0.5), float64(0.5)}},
	}, map[string][]string{
		"IntLength": {"ulong"}, "ApproxEquals": {"float", "float"},
	})
	for _, want := range []string{
		"using Newtonsoft.Json.Utilities;",
		"MathUtils.IntLength((ulong)5)",
		"MathUtils.ApproxEquals(0.5, 0.5)",
		`catch (Exception e) { Fail("IntLength"`,
		`"$number\":\"NaN\"`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("source does not contain %q:\n%s", want, src)
		}
	}
}
