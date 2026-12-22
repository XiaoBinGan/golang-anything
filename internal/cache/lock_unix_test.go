//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd

package cache

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestConcurrentTargetReservationsKeepEveryOwner(t *testing.T) {
	root := scratch(t)
	shared := filepath.Join(root, "shared")
	const count = 16
	dirs := make([]string, count)
	for i := range dirs {
		dirs[i] = filepath.Join(root, fmt.Sprintf("crate-%d", i))
		writeCrate(t, dirs[i], fmt.Sprintf("crate-%d", i), "")
	}
	start := make(chan struct{})
	errs := make(chan error, count)
	var wg sync.WaitGroup
	for _, dir := range dirs {
		wg.Add(1)
		go func(dir string) {
			defer wg.Done()
			<-start
			target, err := TargetIn(shared, dir)
			if err == nil && !target.Shared {
				err = fmt.Errorf("%s did not get the shared target", dir)
			}
			errs <- err
		}(dir)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
	owners := readOwners(t, shared)
	if len(owners) != 2*count {
		t.Fatalf("owners has %d entries, want %d: %v", len(owners), 2*count, owners)
	}
	for _, dir := range dirs {
		name := filepath.Base(dir)
		library := strings.ReplaceAll(name, "-", "_")
		for _, key := range []string{name, library} {
			if owners[key] != dir {
				t.Errorf("owner of %s=%q, want %q", key, owners[key], dir)
			}
		}
	}
}

func TestTargetInWaitsForOwnersLock(t *testing.T) {
	root := scratch(t)
	shared := filepath.Join(root, "shared")
	crate := filepath.Join(root, "crate")
	writeCrate(t, crate, "locked-rs", "")
	mustMkdirAll(t, shared)
	held, err := lockShared(shared)
	if err != nil {
		t.Fatal(err)
	}
	released := false
	defer func() {
		if !released {
			_ = held.unlock()
		}
	}()

	done := make(chan struct{})
	var target Target
	var targetErr error
	go func() {
		target, targetErr = TargetIn(shared, crate)
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("TargetIn returned while the owners lock was held")
	case <-time.After(150 * time.Millisecond):
	}
	if err := held.unlock(); err != nil {
		t.Fatal(err)
	}
	released = true
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("TargetIn did not proceed after the owners lock was released")
	}
	if targetErr != nil || !target.Shared {
		t.Fatalf("target=%+v err=%v", target, targetErr)
	}
}

func TestCleanInWaitsForOwnersLock(t *testing.T) {
	root := scratch(t)
	target := filepath.Join(root, "target")
	mustWriteFile(t, filepath.Join(target, "payload"), "payload")
	held, err := lockShared(target)
	if err != nil {
		t.Fatal(err)
	}
	released := false
	defer func() {
		if !released {
			_ = held.unlock()
		}
	}()

	type result struct {
		out Cleaned
		err error
	}
	done := make(chan result, 1)
	go func() {
		out, err := cleanIn(target, false, false, false)
		done <- result{out: out, err: err}
	}()
	select {
	case got := <-done:
		t.Fatalf("cleanIn returned while the owners lock was held: %+v err=%v", got.out, got.err)
	case <-time.After(150 * time.Millisecond):
	}
	if err := held.unlock(); err != nil {
		t.Fatal(err)
	}
	released = true
	select {
	case got := <-done:
		if got.err != nil || !got.out.Removed {
			t.Fatalf("out=%+v err=%v", got.out, got.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cleanIn did not proceed after the owners lock was released")
	}
}
