package record

import (
	"strings"
	"testing"
)

func TestCRecorderOnlyAndInputs(t *testing.T) {
	plan := map[string]planEntry{
		"twice":  {Path: "twice", Types: []string{"int"}, Returns: "int"},
		"triple": {Path: "triple", Types: []string{"int"}, Returns: "int"},
	}
	src := cRecorder(plan, false, map[string]bool{"twice": true}, []inputCall{
		{Fn: "twice", Args: []any{int64(5)}},
		{Fn: "triple", Args: []any{int64(5)}},
	})
	if !strings.Contains(src, "twice(5L)") {
		t.Errorf("the --inputs call twice(5L) is missing from the C harness")
	}
	if strings.Contains(src, "triple(") {
		t.Errorf("--only twice still emitted a triple() call")
	}
}

func TestKotlinRecorderOnlyAndInputs(t *testing.T) {
	plan := map[string]planEntry{
		"twice":  {Path: "twice", Types: []string{"int"}, Returns: "int"},
		"triple": {Path: "triple", Types: []string{"int"}, Returns: "int"},
	}
	src := kotlinRecorder(plan, "", "", map[string]bool{"twice": true}, []inputCall{
		{Fn: "twice", Args: []any{int64(5)}},
		{Fn: "triple", Args: []any{int64(5)}},
	})
	if !strings.Contains(src, "twice(5)") {
		t.Errorf("the --inputs call twice(5) is missing from Recorder.kt")
	}
	if strings.Contains(src, "triple(") {
		t.Errorf("--only twice still emitted a triple() call")
	}
}
