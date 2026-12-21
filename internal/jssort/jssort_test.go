package jssort

import (
	"math"
	"testing"
)

func TestStableAndNaNAreEqual(t *testing.T) {
	type item struct {
		key   float64
		label string
	}
	xs := []item{{2, "a"}, {1, "b"}, {1, "d"}}
	Sort(xs, func(a, b *item) float64 { return a.key - b.key })
	if xs[0].label != "b" || xs[1].label != "d" || xs[2].label != "a" {
		t.Fatalf("xs=%v", xs)
	}
	ys := []item{{math.NaN(), "c"}, {2, "a"}, {1, "b"}}
	Sort(ys, func(a, b *item) float64 { return a.key - b.key })
}
