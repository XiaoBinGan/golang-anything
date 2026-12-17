package fuzz

import (
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
)

func TestKotlinFuzzSourceWritesCallsAndEscapes(t *testing.T) {
	src := kotlinFuzzSource([]cases.Case{
		{Fn: "twice", Args: []any{int64(3)}},
		{Fn: "twice", Args: []any{int64(4)}},
	}, map[string]string{"twice": "Timer.twice"}, map[string][]string{"twice": {"int"}}, nil, "")
	for _, want := range []string{
		`Timer.twice(3)`,
		`Timer.twice(4)`,
		`emit("twice", "[3]", Timer.twice(3))`,
		`catch (t: Throwable) { fail("twice"`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("source does not contain %q:\n%s", want, src)
		}
	}
	if got := kotlinQuote("a$b"); got != `"a\$b"` {
		t.Errorf("kotlinQuote escaped template: %s", got)
	}
}
