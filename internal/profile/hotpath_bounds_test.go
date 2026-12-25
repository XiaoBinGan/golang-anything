package profile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// installSleepingHotpathCommand puts a command on PATH that would touch marker after a sleep.
// A bounded invocation must return before that sleep finishes and must not run the touch.
func installSleepingHotpathCommand(t *testing.T, name string) string {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\nsleep 5\n: > \"$HOTPATH_BOUNDS_MARKER\"\n"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

func waitForNoMarker(t *testing.T, marker string) {
	t.Helper()
	time.Sleep(250 * time.Millisecond)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("bounded command still ran its post-sleep step (marker %s, err=%v)", marker, err)
	}
}

func TestHotpathCargoBuildHasContextDeadline(t *testing.T) {
	installSleepingHotpathCommand(t, "cargo")
	marker := filepath.Join(t.TempDir(), "cargo-done")
	t.Setenv("HOTPATH_BOUNDS_MARKER", marker)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err := hotpathCargoBuildContext(ctx, t.TempDir(), t.TempDir())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cargo build error = %v, want deadline exceeded", err)
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("cargo timeout took %s", elapsed)
	}
	waitForNoMarker(t, marker)
}

func TestHotpathReplayHasContextCancellation(t *testing.T) {
	dir := installSleepingHotpathCommand(t, "replay-fixture")
	marker := filepath.Join(t.TempDir(), "replay-done")
	t.Setenv("HOTPATH_BOUNDS_MARKER", marker)
	script := filepath.Join(dir, "replay-fixture")
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(150*time.Millisecond, cancel)
	started := time.Now()
	_, err := hotpathRunReplayContext(ctx, t.TempDir(), script, "cases.jsonl", t.TempDir(), "demo")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("replay error = %v, want canceled", err)
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("replay cancellation took %s", elapsed)
	}
	waitForNoMarker(t, marker)
}

func TestRunHotpathContextChecksCancellationBeforeStaging(t *testing.T) {
	crate := hotpathRunTestCrate(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := RunHotpathContext(ctx, crate); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled RunHotpathContext error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(crate, "target", "hotpath")); !os.IsNotExist(err) {
		t.Fatalf("cancelled run staged the shadow tree: %v", err)
	}
}
