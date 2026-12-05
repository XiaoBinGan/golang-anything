package analyze

import (
	"os"
	"path/filepath"
	"testing"
)

// An empty plan answers with empty lists, not with `null`. Half the languages reading this JSON turn null into a type
// error, and `null` says the same thing as "no such field". This is checked here rather than in the smoke suite because
// the smoke case it was first written into never managed to fail: the assertion passed against a binary that answered
// `null`, which is the definition of a check that proves nothing.
func TestAnEmptyPlanAnswersWithEmptyLists(t *testing.T) {
	dir := t.TempDir()
	// A language on the roadmap, so the walk has a source file it cannot read: the case where a plan comes back empty
	// and a JSON consumer asks `units` whether it is empty.
	if err := os.WriteFile(filepath.Join(dir, "lib.swift"), []byte("public func twice(_ n: Int) -> Int { n * 2 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := Run(dir)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Units == nil {
		t.Errorf("units is nil, so the JSON says null")
	}
	if rep.StartHere == nil {
		t.Errorf("start_here is nil, so the JSON says null")
	}
	if len(rep.Units) != 0 {
		t.Errorf("units: %d", len(rep.Units))
	}
}
