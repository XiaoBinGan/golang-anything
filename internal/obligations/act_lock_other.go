//go:build !darwin && !dragonfly && !freebsd && !illumos && !linux && !netbsd && !openbsd && !windows

package obligations

import (
	"os"
	"sync"
)

var decisionFallbackLocks sync.Map

// lockDecisionFile serializes goroutines in this process on platforms without an advisory
// whole-file lock in the standard library. Decision updates there are not serialized across
// processes, as with cache's fallback lock.
func lockDecisionFile(file *os.File) (func() error, error) {
	value, _ := decisionFallbackLocks.LoadOrStore(file.Name(), &sync.Mutex{})
	mutex := value.(*sync.Mutex)
	mutex.Lock()
	return func() error {
		mutex.Unlock()
		return nil
	}, nil
}
