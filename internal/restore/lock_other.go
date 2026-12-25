//go:build !unix

package restore

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"time"
)

// lockRecordingFile emulates an exclusive lock with an O_EXCL lock file on
// platforms without flock. The file is removed on release.
func lockRecordingFile(path string) (func(), error) {
	for {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			_ = file.Close()
			var once sync.Once
			return func() { once.Do(func() { _ = os.Remove(path) }) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("locking %s: %w", path, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// tryLockRecordingFile takes the lock file without waiting. An existing file
// means someone else holds the lock; held=false is not an error.
func tryLockRecordingFile(path string) (func(), bool, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err == nil {
		_ = file.Close()
		var once sync.Once
		return func() { once.Do(func() { _ = os.Remove(path) }) }, true, nil
	}
	if errors.Is(err, os.ErrExist) {
		return nil, false, nil
	}
	return nil, false, fmt.Errorf("locking %s: %w", path, err)
}
