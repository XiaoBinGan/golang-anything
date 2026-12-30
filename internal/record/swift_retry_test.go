package record

import (
	"os/exec"
	"testing"
	"time"
)

// A Swift call that loops must be stopped at the per-case limit and the recorder resumed after it,
// the way the other compiled recorders are. recordSpin drives the real recording path; the int
// table includes 1<<20, which is the value this source spins on.
func TestSwiftRecorderRetriesAfterALoopingInput(t *testing.T) {
	if _, err := exec.LookPath("swiftc"); err != nil {
		t.Skip("swiftc is not on PATH")
	}
	sum, list, _ := recordSpin(t, "swiftc", "swift", "Spin.swift",
		"import Foundation\npublic func spin(_ n: Int) -> Int {\n"+
			"    if n == 1048576 { while true { Thread.sleep(forTimeInterval: 0.01) } }\n"+
			"    return n + 1\n}\n", "int", "int", 120*time.Second)
	if sum.TimedOut != 1 {
		t.Fatalf("timed-out inputs = %d, want 1", sum.TimedOut)
	}
	early, loop, late := spinValues(list)
	if loop {
		t.Fatalf("the looping input was recorded: %+v", list)
	}
	if !early || !late {
		t.Fatalf("expected lines before and after the looping input: early=%v late=%v cases=%d", early, late, len(list))
	}
	if len(list) < 15 {
		t.Fatalf("earlier lines did not survive: only %d cases recorded", len(list))
	}
	if sum.Dropped == 0 {
		t.Fatalf("summary = %+v, want the timed-out input accounted as dropped", sum)
	}
}

// The positive control: with no looping input the same source records every case and reports no
// timeout, so the retry machinery does not itself lose lines.
func TestSwiftRecorderRecordsNormallyWithoutALoop(t *testing.T) {
	if _, err := exec.LookPath("swiftc"); err != nil {
		t.Skip("swiftc is not on PATH")
	}
	sum, list, _ := recordSpin(t, "swiftc", "swift", "Spin.swift",
		"public func spin(_ n: Int) -> Int { return n + 1 }\n", "int", "int", 120*time.Second)
	if sum.TimedOut != 0 {
		t.Fatalf("timed-out inputs = %d, want 0", sum.TimedOut)
	}
	early, loop, late := spinValues(list)
	if !early || !loop || !late || len(list) < 15 {
		t.Fatalf("normal recording lost cases: early=%v loop=%v late=%v cases=%d", early, loop, late, len(list))
	}
}
