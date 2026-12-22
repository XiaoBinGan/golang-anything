package obligations

import (
	"reflect"
	"testing"
)

func TestDedupeLastNamedKeepsFirstPositionAndTakesLastValue(t *testing.T) {
	detail := "commonjs"
	out := dedupeLast([]Named{
		NewNamed("f", 1, nil),
		NewNamed("g", 2, nil),
		NewNamed("f", 9, &detail),
	})
	want := []Named{NewNamed("f", 9, &detail), NewNamed("g", 2, nil)}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("dedupeLast = %+v, want %+v", out, want)
	}

	out = dedupeLast([]Named{
		NewNamed("f", 1, nil),
		NewNamed("g", 2, nil),
		NewNamed("f", 9, nil),
		NewNamed("g", 10, nil),
	})
	want = []Named{NewNamed("f", 9, nil), NewNamed("g", 10, nil)}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("dedupeLast with repeated reassignment = %+v, want %+v", out, want)
	}
}

func TestNewNamedCopiesOptionalDetail(t *testing.T) {
	detail := "static method"
	named := NewNamed("Stack.push", 4, &detail)
	detail = "changed"
	if named.Name != "Stack.push" || named.Line != 4 || named.Detail == nil || *named.Detail != "static method" {
		t.Fatalf("NewNamed = %+v", named)
	}
	if got := NewNamed("f", 1, nil); got.Detail != nil {
		t.Fatalf("NewNamed without detail = %#v", got.Detail)
	}
}

func TestLinesAtTracksOneBasedLinesAtByteOffsets(t *testing.T) {
	lines := NewLines("a\nb\r\nc\nd")
	for _, tc := range []struct {
		offset uint32
		want   uint32
	}{
		{0, 1},
		{1, 1}, // the newline still belongs to the line it ends
		{2, 2},
		{3, 2}, // CR of CRLF stays on line 2
		{4, 2}, // LF ends line 2; the next line starts at offset 5
		{5, 3},
		{7, 4},
		{99, 4}, // offsets beyond the source stay on its last line
	} {
		if got := lines.At(tc.offset); got != tc.want {
			t.Fatalf("Lines.At(%d) = %d, want %d", tc.offset, got, tc.want)
		}
	}

	if got := NewLines("").At(0); got != 1 {
		t.Fatalf("empty source At(0) = %d, want 1", got)
	}
	trailing := NewLines("a\n")
	if got := trailing.At(1); got != 1 {
		t.Fatalf("trailing newline At(1) = %d, want 1", got)
	}
	if got := trailing.At(2); got != 2 {
		t.Fatalf("trailing newline At(2) = %d, want 2", got)
	}

	// Offsets are bytes, not runes: é occupies two bytes before the newline.
	unicode := NewLines("é\nx")
	if got := unicode.At(2); got != 1 {
		t.Fatalf("unicode At(2) = %d, want 1", got)
	}
	if got := unicode.At(3); got != 2 {
		t.Fatalf("unicode At(3) = %d, want 2", got)
	}
}
