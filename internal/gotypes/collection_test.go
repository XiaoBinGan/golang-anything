package gotypes

import "testing"

// Direct nested collections share the two-layer field grammar. Three layers, nested byte slices,
// floats, arrays, named leaves and non-string map keys stay outside it.
func TestNestedCollectionGrammar(t *testing.T) {
	for _, typ := range []string{
		"[][]int", "map[string][]int", "[]map[string]int", "map[string]map[string]int",
		"[][]int64", "[]map[string]byte", "map[string]map[string]bool",
		"[][]string", "[]map[string]string",
	} {
		if !NestedCollection(typ) {
			t.Errorf("NestedCollection(%q) = false, want a bounded two-layer collection", typ)
		}
	}
	for _, typ := range []string{
		"int", "[]int", "map[string]int", "[2]int", "[]float64", "map[string]byte",
		"[][]float64", "map[string][]float64", "[][]byte", "map[string][]byte",
		"[]map[string][]uint8", "[][][]int", "map[string]map[string]map[string]int",
		"[]map[string]map[string]int", "map[int][]int", "[]Ratio", "[]any", "[][2]int",
		"[][]int8", "map[string][]string ", "[] map[string]int",
	} {
		if NestedCollection(typ) {
			t.Errorf("NestedCollection(%q) = true, want an explicit blocker", typ)
		}
	}
}
