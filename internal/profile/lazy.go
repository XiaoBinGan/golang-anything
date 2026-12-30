package profile

import (
	"regexp"
	"sync"
)

// lazyRE defers regular-expression compilation until a rule that uses it runs, so
// command startup does not pay for patterns a given run never matches.
func lazyRE(pattern string) func() *regexp.Regexp {
	return sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(pattern) })
}
