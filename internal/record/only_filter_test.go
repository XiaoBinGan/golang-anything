package record

import (
	"strings"
	"testing"
)

// TestTheGeneratedRecordersHonourOnly: `record --only` is a filter on the plan for the drivers that read it at
// run time, but the Java and C# recorders are generated source — the filter has to happen when the source is
// written. Both ignored it once: `record --only isAsciiPrintable` still recorded all 411 cases of all 16
// functions, and the mismatch only showed up as CS1503 while compiling.
func TestTheGeneratedRecordersHonourOnly(t *testing.T) {
	plan := map[string]planEntry{
		"wanted":   {Path: "Owner.wanted", Types: []string{"int"}},
		"unwanted": {Path: "Owner.unwanted", Types: []string{"int"}},
	}
	only := map[string]bool{"wanted": true}

	java := javaRecorder(plan, "Owner", "org.example", only)
	if !strings.Contains(java, "Owner.wanted(") {
		t.Errorf("the java recorder does not call the wanted export")
	}
	if strings.Contains(java, "unwanted") {
		t.Errorf("the java recorder still calls the filtered export")
	}

	cs := csharpRecorder(plan, "Owner", "Example", only)
	if !strings.Contains(cs, "Owner.wanted(") {
		t.Errorf("the c# recorder does not call the wanted export")
	}
	if strings.Contains(cs, "unwanted") {
		t.Errorf("the c# recorder still calls the filtered export")
	}
}
