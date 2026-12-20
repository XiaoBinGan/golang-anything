package junit

import (
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/diff"
)

func TestFromDiff(t *testing.T) {
	out := diff.Outcome{PerFn: map[string]int{"f": 2, "g": 1}, Mismatch: []diff.Mismatch{{Fn: "g", Why: "wrong"}}}
	raw := string(FromDiff(out))
	if !strings.Contains(raw, `tests="2"`) || !strings.Contains(raw, `failures="1"`) || !strings.Contains(raw, `name="g"`) {
		t.Fatalf("junit = %s", raw)
	}
}
