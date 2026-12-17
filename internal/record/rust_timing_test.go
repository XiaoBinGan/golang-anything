package record

import (
	"strings"
	"testing"
)

func TestRustTimingSourceCatchesPanicsInTimedCalls(t *testing.T) {
	src, err := RustTimingSource("/tmp/unit.rs", "distance", "distance", []string{"&str", "&str"}, "usize", 3)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"std::panic::catch_unwind", "std::panic::set_hook", "for _ in 0..3"} {
		if !strings.Contains(src, want) {
			t.Errorf("timing source does not contain %q:\n%s", want, src)
		}
	}
}
