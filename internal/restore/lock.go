package restore

import (
	"fmt"
	"os"
	"path/filepath"
)

// recordingLock acquires the exclusive lock that serializes writers of a
// crate's recording. A folder without a crate manifest has no recording to
// protect: the returned release is a no-op and nothing is written there.
func recordingLock(crateDir string, wait bool) (unlock func(), held bool, err error) {
	dir, err := filepath.Abs(crateDir)
	if err != nil {
		return nil, false, err
	}
	info, err := os.Stat(filepath.Join(dir, "golang-anything.json"))
	if err != nil || !info.Mode().IsRegular() {
		return nil, false, nil
	}
	state := filepath.Join(dir, ".golang-anything")
	if err := os.MkdirAll(state, 0o755); err != nil {
		return nil, false, err
	}
	path := filepath.Join(state, "recording.lock")
	if wait {
		unlock, err := lockRecordingFile(path)
		if err != nil {
			return nil, false, err
		}
		return unlock, true, nil
	}
	return tryLockRecordingFile(path)
}

// tryLockRecovery takes the recording lock without waiting for a folder that
// already has a restore copy. Recovery must be able to read that copy even
// when the crate manifest is gone; the public TryLockRecording keeps the
// non-crate no-op contract for ordinary callers.
func tryLockRecovery(crateDir string) (func(), bool, error) {
	dir, err := filepath.Abs(crateDir)
	if err != nil {
		return nil, false, err
	}
	state := filepath.Join(dir, ".golang-anything")
	if err := os.MkdirAll(state, 0o755); err != nil {
		return nil, false, err
	}
	return tryLockRecordingFile(filepath.Join(state, "recording.lock"))
}

// LockRecording waits for the exclusive recording lock of a crate.
func LockRecording(crateDir string) (func(), error) {
	unlock, held, err := recordingLock(crateDir, true)
	if err != nil {
		return nil, err
	}
	if !held {
		return func() {}, nil
	}
	return unlock, nil
}

// TryLockRecording takes the recording lock without waiting. taken is false
// when another run holds it; a folder without a crate manifest also has
// nothing to lock and returns a no-op release.
func TryLockRecording(crateDir string) (unlock func(), taken bool, err error) {
	unlock, held, err := recordingLock(crateDir, false)
	if err != nil {
		return nil, false, err
	}
	if !held {
		return func() {}, false, nil
	}
	return unlock, true, nil
}

// TakeRecovered waits for the recording lock and, once it has it, puts back
// what an interrupted fuzz or held-out round left in the recording. The
// returned release must be called when the caller's work is done.
func TakeRecovered(crateDir string) (func(), error) {
	dir, err := filepath.Abs(crateDir)
	if err != nil {
		return nil, err
	}
	unlock, held, err := recordingLock(dir, true)
	if err != nil {
		return nil, err
	}
	if !held {
		return func() {}, nil
	}
	msg, err := PutBackLocked(dir)
	if err != nil {
		unlock()
		return nil, err
	}
	if msg != "" {
		fmt.Fprintln(os.Stderr, msg)
	}
	return unlock, nil
}
