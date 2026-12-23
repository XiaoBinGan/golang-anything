package harness

import (
	"reflect"
	"testing"
)

func TestAfterLinesKeepsOnlyTheRemainder(t *testing.T) {
	text := "a\nb\nc"
	if got := AfterLines(text, 0); got != text {
		t.Fatalf("AfterLines(0) = %q", got)
	}
	for _, tc := range []struct {
		n    int
		want string
	}{{1, "b\nc"}, {2, "c"}, {3, ""}, {4, ""}} {
		if got := AfterLines(text, tc.n); got != tc.want {
			t.Fatalf("AfterLines(%d) = %q, want %q", tc.n, got, tc.want)
		}
	}
	if got := AfterLines("a\n", 1); got != "" {
		t.Fatalf("line after a trailing newline = %q", got)
	}
}

func TestProgressCountsShiftsInvalidInputsAndSortsThem(t *testing.T) {
	progress := "0\n1 invalid\n2\n2 invalid\n4\n5 invalid\nnot-a-number\n"
	last, started, reached, invalid := ProgressCounts(progress, 2)
	if !started || last != 5 || reached != 4 {
		t.Fatalf("last=%d started=%v reached=%d invalid=%v", last, started, reached, invalid)
	}
	// The duplicate marker at input 2 lands at relative index 0; input 5 is at
	// relative index 3. Markers before skip 2 are not part of this attempt.
	want := []int{0, 3}
	if !reflect.DeepEqual(invalid, want) {
		t.Fatalf("invalid = %v, want %v", invalid, want)
	}
}

func TestProgressCountsKeepsAllInvalidMarkersInSortedOrder(t *testing.T) {
	progress := "8 invalid\n4\n7 invalid\n4 invalid\n2 invalid\n"
	last, started, reached, invalid := ProgressCounts(progress, 3)
	if !started || last != 8 || reached != 6 {
		t.Fatalf("last=%d started=%v reached=%d invalid=%v", last, started, reached, invalid)
	}
	want := []int{1, 4, 5}
	if !reflect.DeepEqual(invalid, want) {
		t.Fatalf("invalid = %v, want %v", invalid, want)
	}
}

func TestProgressCountsBeforeSkipReachesNothing(t *testing.T) {
	last, started, reached, invalid := ProgressCounts("1\n2 invalid\n", 10)
	if !started || last != 2 || reached != 0 || len(invalid) != 0 {
		t.Fatalf("last=%d started=%v reached=%d invalid=%v", last, started, reached, invalid)
	}
	if last, started, reached, invalid := ProgressCounts("nonsense\n\n", 0); started || last != 0 || reached != 0 || len(invalid) != 0 {
		t.Fatalf("invalid progress parsed: %d, %v, %d, %v", last, started, reached, invalid)
	}
}
