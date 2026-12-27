// Package port is the benchmark fixture's Go port of src/calc.ts.
package port

import "fmt"

// Fn is one callable unit function: arguments in, answer out.
type Fn func(args []any) (any, error)

// Registry is what the driver and bridge dispatch on.
var Registry = map[string]Fn{
	"add":    add,
	"spaces": spaces,
	"ratio":  ratio,
}

func add(args []any) (any, error) {
	a, ok := args[0].(float64)
	if !ok {
		return nil, fmt.Errorf("TypeError: expected a number, got %T", args[0])
	}
	b, ok := args[1].(float64)
	if !ok {
		return nil, fmt.Errorf("TypeError: expected a number, got %T", args[1])
	}
	return Add(a, b)
}

// Add is the typed entry point and port of add.
func Add(a, b float64) (float64, error) {
	return a + b, nil
}

func spaces(args []any) (any, error) {
	text, ok := args[0].(string)
	if !ok {
		return nil, fmt.Errorf("TypeError: expected a string, got %T", args[0])
	}
	return Spaces(text)
}

// Spaces is the typed entry point and port of spaces.
func Spaces(text string) (float64, error) {
	n := 0
	for _, r := range text {
		if r == ' ' {
			n++
		}
	}
	return float64(n), nil
}

func ratio(args []any) (any, error) {
	part, ok := args[0].(float64)
	if !ok {
		return nil, fmt.Errorf("TypeError: expected a number, got %T", args[0])
	}
	whole, ok := args[1].(float64)
	if !ok {
		return nil, fmt.Errorf("TypeError: expected a number, got %T", args[1])
	}
	return Ratio(part, whole)
}

// Ratio is the typed entry point and port of ratio.
func Ratio(part, whole float64) (float64, error) {
	if whole == 0 {
		return 0, fmt.Errorf("RangeError: ratio: whole must not be zero")
	}
	return part / whole, nil
}
