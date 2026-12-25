package harness

import "math"

// Intify turns integral number arguments into integers, as upstream's harness::intify does.
// Python callers pass ints where floats are expected, and int-ness can leak into results, so
// every fourth generated Python call deliberately receives integers for its number parameters.
// Fractions, negative zero and values at or beyond 1e15 stay floats: converting them would lose
// the exact value the original was called with.
func Intify(types []string, args []any) {
	for i, kind := range types {
		if i >= len(args) || kind != "number" {
			continue
		}
		value, ok := args[i].(float64)
		if !ok || math.Trunc(value) != value || math.Abs(value) >= 1e15 ||
			value == 0 && math.Signbit(value) {
			continue
		}
		args[i] = int64(value)
	}
}
