//go:build !ignore

package fixture

import "errors"

// Add adds two integers.
func Add(a, b int) int { return a + b }

// Greet returns a greeting, with an error path.
func Greet(name string) (string, error) {
	if name == "" {
		return "", errors.New("empty name")
	}
	return "hi " + name, nil
}

// Tick has no result.
func Tick() {}

// Fail has only an error result.
func Fail() error { return nil }

func hidden(x int) int { return x }
