package record

import (
	"strings"
	"testing"
)

func TestCXXPreludeProtectsStandardHeadersFromUnitMacros(t *testing.T) {
	if got := CXXPrelude(false); got != "" {
		t.Errorf("C prelude = %q, want empty", got)
	}
	got := CXXPrelude(true)
	for _, want := range []string{"<string>", "<stdexcept>", "<cstring>"} {
		if !strings.Contains(got, want) {
			t.Errorf("C++ prelude lacks %s: %q", want, got)
		}
	}
}
