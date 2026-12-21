package mismatch

import "testing"

func TestHashCanonical(t *testing.T) {
	a := Hash(map[string]any{"b": 1, "a": 2})
	b := Hash(map[string]any{"a": 2, "b": 1})
	if a != b || len(a) != 16 {
		t.Fatalf("hash=%q %q", a, b)
	}
	if Hash("x") == Hash("y") {
		t.Fatal("distinct strings collided")
	}
}
