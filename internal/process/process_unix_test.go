//go:build unix

package process

import (
	"bytes"
	"strconv"
	"testing"
	"time"
)

// TestRunOutputKillsDescendantHoldingPipes covers the bounded grace after the
// command exits: its child still owns the pipe write ends, so only the
// process-group kill after captureExitGrace lets the drains reach EOF.
func TestRunOutputKillsDescendantHoldingPipes(t *testing.T) {
	clearTimeoutEnv(t)
	start := time.Now()
	out, err := RunOutput(helperCommand(t, "descendant"), 30*time.Second)
	if err != nil {
		t.Fatalf("RunOutput: %v", err)
	}
	elapsed := time.Since(start)
	if elapsed < captureExitGrace {
		t.Fatalf("capture returned after %s, before the exit grace ended", elapsed)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("capture waited %s for a descendant holding the pipes", elapsed)
	}
	if got := string(out.Stdout); got != "parent-done" {
		t.Fatalf("stdout = %q, want %q", got, "parent-done")
	}
	if len(out.Stderr) != 0 {
		t.Fatalf("stderr = %q, want empty", out.Stderr)
	}
	if !out.Success() {
		t.Fatal("parent helper did not exit successfully")
	}
}

// TestRunOutputLargeOutputHasExactTail checks the ordinary path where the
// stream closes on its own: no kill is needed and the retained tail is exact
// at the default one-MiB boundary.
func TestRunOutputLargeOutputHasExactTail(t *testing.T) {
	clearTimeoutEnv(t)
	const n = 1 << 20
	out, err := RunOutput(helperCommand(t, "flood", "PROCESS_HELPER_BYTES="+strconv.Itoa(n)), 30*time.Second)
	if err != nil {
		t.Fatalf("RunOutput: %v", err)
	}
	if len(out.Stdout) != Keep {
		t.Fatalf("stdout retained %d bytes, want %d", len(out.Stdout), Keep)
	}
	if want := expectedTail(n, Keep); !bytes.Equal(out.Stdout, want) {
		t.Fatal("stdout tail is wrong at exactly one MiB of input")
	}
	if len(out.Stderr) != n/2 {
		t.Fatalf("stderr retained %d bytes, want %d", len(out.Stderr), n/2)
	}
}
