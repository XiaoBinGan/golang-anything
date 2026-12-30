package analyze

import (
	"regexp"
	"sync"
)

// lazyRE defers regular-expression compilation until a whole-app check actually runs. The
// analyzer is invoked for a plain port plan far more often than for --whole-app, and these
// patterns used to be compiled during package init on every analyze invocation.
func lazyRE(pattern string) func() *regexp.Regexp {
	return sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(pattern) })
}
