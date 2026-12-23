package frontdoor

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// frontDoorProcessLocks serializes operations inside this process before they
// contend for the same lock file. The file lock alone serializes separate
// processes; keeping an in-process mutex makes same-process callers queue too.
var frontDoorProcessLocks sync.Map

// takeFrontDoorLock waits until no other front-door mutation is running for
// dir, in this process or another one. The lock lives in the temporary
// directory, so cleaning the generated build tree does not remove it. The
// returned function releases it and is safe to call once.
func takeFrontDoorLock(dir string) (func(), error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	key := frontDoorLockKey(abs)
	value, _ := frontDoorProcessLocks.LoadOrStore(key, &sync.Mutex{})
	processLock := value.(*sync.Mutex)
	processLock.Lock()

	sum := sha256.Sum256([]byte(key))
	name := "golang-anything-wire-" + hex.EncodeToString(sum[:16]) + ".lock"
	path := filepath.Join(os.TempDir(), name)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		processLock.Unlock()
		return nil, fmt.Errorf("opening the front door lock %s: %w", path, err)
	}
	if err := lockFrontDoorFile(file); err != nil {
		_ = file.Close()
		processLock.Unlock()
		return nil, fmt.Errorf("locking the front door at %s: %w", path, err)
	}
	return func() {
		_ = unlockFrontDoorFile(file)
		_ = file.Close()
		processLock.Unlock()
	}, nil
}

// frontDoorLockKey resolves symlinks in the existing part of dir so every
// spelling of one front door waits on the same lock, even before its final
// directory exists.
func frontDoorLockKey(abs string) string {
	current := abs
	missing := make([]string, 0, 2)
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return resolved
		}
		parent := filepath.Dir(current)
		if parent == current {
			return abs
		}
		missing = append(missing, filepath.Base(current))
		current = parent
	}
}
