package diff

import (
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
)

func TestMessagesComparesFullError(t *testing.T) {
	want := cases.Case{Fn: "f", Err: "RangeError: one"}
	got := cases.Case{Fn: "f", Err: "RangeError: two"}
	if why := sameWith(want, got, 0, false); why != "" {
		t.Fatalf("class-only comparison failed: %s", why)
	}
	if why := sameWith(want, got, 0, true); why == "" {
		t.Fatal("full message comparison accepted a different message")
	}
}
