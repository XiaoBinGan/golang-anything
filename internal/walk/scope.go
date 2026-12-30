package walk

import (
	"bytes"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
)

// Scopes are keyed by goroutine, the Go equivalent of the Rust crate's
// thread-local RULES_OFF. Parallel workers inherit the flag through the walk
// state created on the goroutine that called the builder.
var (
	ignoreRulesScopesMu sync.Mutex
	ignoreRulesScopes   map[uint64]int
	activeIgnoreScopes  atomic.Int32
)

// WithoutIgnoreRules runs f with every walk created on this goroutine ignoring
// no files: .ignore, .gitignore, .git/info/exclude, Git's global excludes and
// the surrounding repository are disabled. The dependency, build-output and
// VCS folders in NEVER are skipped instead, below the walk root; the root itself
// is still walked. Generated bridge crates and rust-anything's port folder
// remain excluded, and hidden-file and custom filters still apply.
//
// The state follows Rust's thread-local override: a goroutine started by f
// does not inherit it, while the workers of a parallel walk created inside f
// do. Nested scopes restore to the enclosing state when they return.
func WithoutIgnoreRules[T any](f func() T) T {
	goroutine := currentGoroutine()
	activeIgnoreScopes.Add(1)
	ignoreRulesScopesMu.Lock()
	if ignoreRulesScopes == nil {
		ignoreRulesScopes = map[uint64]int{}
	}
	ignoreRulesScopes[goroutine]++
	ignoreRulesScopesMu.Unlock()
	defer func() {
		ignoreRulesScopesMu.Lock()
		if ignoreRulesScopes[goroutine] <= 1 {
			delete(ignoreRulesScopes, goroutine)
		} else {
			ignoreRulesScopes[goroutine]--
		}
		ignoreRulesScopesMu.Unlock()
		activeIgnoreScopes.Add(-1)
	}()
	return f()
}

func ignoreRulesDisabled() bool {
	if activeIgnoreScopes.Load() == 0 {
		return false
	}
	goroutine := currentGoroutine()
	ignoreRulesScopesMu.Lock()
	defer ignoreRulesScopesMu.Unlock()
	return ignoreRulesScopes[goroutine] > 0
}

// currentGoroutine reads the runtime-assigned id from the first line of the
// current stack ("goroutine 123 [running]:"). Go deliberately has no
// goroutine-local API; this is bounded to scoped walk configuration and is
// only consulted while at least one WithoutIgnoreRules scope is active.
func currentGoroutine() uint64 {
	var buf [64]byte
	n := runtime.Stack(buf[:], false)
	fields := bytes.Fields(buf[:n])
	if len(fields) < 2 {
		return 0
	}
	id, err := strconv.ParseUint(string(fields[1]), 10, 64)
	if err != nil {
		return 0
	}
	return id
}
