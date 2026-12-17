package record

import (
	"fmt"
	"strings"
	"testing"
)

func TestKotlinInvocationCallsExtensionOnReceiver(t *testing.T) {
	if got := kotlinInvocation("escaped", []string{`"x"`}, true); got != `"x".escaped()` {
		t.Errorf("extension invocation = %s, want \"x\".escaped()", got)
	}
	if got := kotlinInvocation("twice", []string{"3"}, false); got != "twice(3)" {
		t.Errorf("normal invocation = %s, want twice(3)", got)
	}
}

func TestKotlinRecorderSplitsLargeInputSetsIntoPartFunctions(t *testing.T) {
	plan := map[string]planEntry{"escaped": {Path: "escaped", Types: []string{"String"}, Extension: true}}
	extras := make([]inputCall, 2300)
	for i := range extras {
		extras[i] = inputCall{Fn: "escaped", Args: []any{fmt.Sprintf("s%d", i)}}
	}
	src := kotlinRecorder(plan, "", "arrow.core", map[string]bool{"escaped": true}, extras)
	if !strings.Contains(src, "import arrow.core.*") {
		t.Error("recorder does not import the unit package")
	}
	if !strings.Contains(src, ".escaped()") {
		t.Error("extension call is not generated as receiver.escaped()")
	}
	if strings.Count(src, "fun gaCalls") < 20 {
		t.Errorf("expected 2300 calls split into parts, got %d gaCalls functions", strings.Count(src, "fun gaCalls"))
	}
}
