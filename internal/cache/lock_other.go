//go:build !darwin && !dragonfly && !freebsd && !illumos && !linux && !netbsd && !openbsd && !windows

package cache

import (
	"os"
	"sync"
)

var fallbackLocks sync.Map

// lockFile serializes goroutines in this process on platforms without an
// advisory whole-file lock in the standard library. Cache mutations there are
// not serialized across processes.
func lockFile(f *os.File) (func() error, error) {
	value, _ := fallbackLocks.LoadOrStore(f.Name(), &sync.Mutex{})
	mutex := value.(*sync.Mutex)
	mutex.Lock()
	return func() error {
		mutex.Unlock()
		return nil
	}, nil
}
