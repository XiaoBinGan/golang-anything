package fixture

// Double is another export in the same package directory.
func Double(n int) int { return n * 2 }

// Sum has a non-scalar parameter: listed with a reason, not dropped.
func Sum(xs []int) int {
	total := 0
	for _, x := range xs {
		total += x
	}
	return total
}

// Split has two non-error results: listed with a reason.
func Split(s string) (string, string) { return s, s }

// Generic has type parameters: listed with a reason.
func Generic[T any](v T) T { return v }

type Counter struct{ N int }

// Add is a method on Counter, not a package-level free function.
func (c *Counter) Add(n int) int {
	c.N += n
	return c.N
}
