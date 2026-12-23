package gotypes

import (
	"go/parser"
	"testing"
)

// Fixed arrays share one bounded grammar across analyze, record, scaffold and synth. Float
// elements use the same widths as scalar parameters, while complex, named and nested elements
// remain outside the chunk.
func TestFixedArrayTypeFloatElements(t *testing.T) {
	for expr, want := range map[string]string{
		"[3]float64": "[3]float64",
		"[2]float32": "[2]float32",
		"[0]float64": "[0]float64",
	} {
		parsed, err := parser.ParseExpr(expr)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := FixedArrayType(parsed)
		if !ok || got != want {
			t.Errorf("FixedArrayType(%q) = %q, %v; want %q, true", expr, got, ok, want)
		}
		if n, elem, ok := SplitFixedArray(want); !ok || n < 0 || elem == "" {
			t.Errorf("SplitFixedArray(%q) = %d, %q, %v", want, n, elem, ok)
		}
	}
	for _, expr := range []string{"[2]complex128", "[2]Ratio", "[2][]float64", "[9]float64", "[N]float64", "[0x3]float64"} {
		parsed, err := parser.ParseExpr(expr)
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := FixedArrayType(parsed); ok {
			t.Errorf("FixedArrayType(%q) accepted the unsupported array as %q", expr, got)
		}
	}
}
