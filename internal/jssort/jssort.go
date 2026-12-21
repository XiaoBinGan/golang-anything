// Package jssort ports the comparator contract of rust-anything's src/js_sort.rs.
// Consistent comparators use a stable sort; NaN comparator results are treated as 0.
// Exact V8 TimSort order for contradictory comparators remains a migration gap.
package jssort

import "sort"

// Sort sorts items with a JS-style numeric comparator. NaN means equal (0).
func Sort[T any](items []T, compare func(a, b *T) float64) {
	sort.SliceStable(items, func(i, j int) bool {
		v := compare(&items[i], &items[j])
		if v != v {
			return false
		}
		return v < 0
	})
}
