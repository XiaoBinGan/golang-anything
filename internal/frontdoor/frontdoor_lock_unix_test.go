//go:build unix

package frontdoor

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFrontDoorFileLockContendsBetweenOpenFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wire.lock")
	first, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()

	if err := lockFrontDoorFile(first); err != nil {
		t.Fatalf("first file lock: %v", err)
	}
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		close(started)
		done <- lockFrontDoorFile(second)
	}()
	<-started
	select {
	case err := <-done:
		t.Fatalf("the second open file acquired the lock while the first held it: %v", err)
	case <-time.After(150 * time.Millisecond):
	}

	if err := unlockFrontDoorFile(first); err != nil {
		t.Fatalf("unlock first: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("second file lock after unlock: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the second open file did not acquire the lock after release")
	}
	if err := unlockFrontDoorFile(second); err != nil {
		t.Fatalf("unlock second: %v", err)
	}
}
