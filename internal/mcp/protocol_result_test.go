//go:build cgo

package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNumericToolSchemasAndArgumentValidation(t *testing.T) {
	want := map[string]map[string]string{
		"diff":    {"shown": "integer"},
		"record":  {"count": "integer"},
		"fuzz":    {"count": "integer", "seed": "integer"},
		"profile": {"top": "integer"},
	}
	for name, fields := range want {
		spec, ok := toolNamed(name)
		if !ok {
			t.Fatalf("missing tool %q", name)
		}
		properties := spec.InputSchema["properties"].(map[string]any)
		for field, typ := range fields {
			property, ok := properties[field].(map[string]any)
			if !ok {
				t.Fatalf("%s has no %q property", name, field)
			}
			if property["type"] != typ || property["minimum"] != 0 {
				t.Errorf("%s.%s schema = %+v, want %s with minimum 0", name, field, property, typ)
			}
		}
	}

	dir := t.TempDir()
	fuzz, _ := toolNamed("fuzz")
	if err := validateToolArguments("fuzz", map[string]any{"crate": dir, "count": float64(2), "seed": float64(0)}, fuzz); err != nil {
		t.Errorf("valid fuzz arguments rejected: %v", err)
	}
	replies := run(t,
		frame(t, 1, "tools/call", map[string]any{"name": "fuzz", "arguments": map[string]any{"crate": dir, "count": 1.5}}),
		frame(t, 2, "tools/call", map[string]any{"name": "fuzz", "arguments": map[string]any{"crate": dir, "count": -1}}),
		frame(t, 3, "tools/call", map[string]any{"name": "fuzz", "arguments": map[string]any{"crate": dir, "seed": "7"}}),
		frame(t, 4, "tools/call", map[string]any{"name": "record", "arguments": map[string]any{"crate": dir}}),
		frame(t, 5, "tools/call", map[string]any{"name": "enable", "arguments": map[string]any{}}),
		frame(t, 6, "tools/call", map[string]any{"name": "analyze", "arguments": []any{}}),
	)
	if len(replies) != 6 {
		t.Fatalf("want 6 replies, got %d: %+v", len(replies), replies)
	}
	for i := range replies {
		result := resultAt(t, replies, i)
		if result["isError"] != true {
			t.Errorf("reply %d should be an error: %+v", i+1, result)
			continue
		}
		structured, ok := result["structuredContent"].(map[string]any)
		if !ok {
			t.Errorf("reply %d has no structured failure: %+v", i+1, result)
			continue
		}
		if structured["code"] != "invalid_arguments" {
			t.Errorf("reply %d code = %v, want invalid_arguments: %+v", i+1, structured["code"], structured)
		}
		if structured["retryable"] != false {
			t.Errorf("reply %d should not be retryable: %+v", i+1, structured)
		}
		message, _ := structured["message"].(string)
		if message == "" {
			t.Errorf("reply %d has no diagnostic: %+v", i+1, structured)
		}
	}
}

func TestJSONToolResultsAreStructuredOnWire(t *testing.T) {
	repo := filepath.Join("..", "..", "testdata", "waves")
	if _, err := os.Stat(repo); err != nil {
		t.Skip("fixture moved")
	}
	abs, err := filepath.Abs(repo)
	if err != nil {
		t.Fatal(err)
	}
	replies := run(t, frame(t, 1, "tools/call", map[string]any{
		"name":      "analyze",
		"arguments": map[string]any{"repo": filepath.ToSlash(abs)},
	}))
	result := resultAt(t, replies, 0)
	if _, isError := result["isError"]; isError {
		t.Errorf("a successful analyze set isError: %+v", result)
	}
	structured, ok := result["structuredContent"].(map[string]any)
	if !ok {
		t.Fatalf("analyze result has no structuredContent: %+v", result)
	}
	if _, ok := structured["units"].([]any); !ok {
		t.Errorf("structuredContent does not carry the analyze plan: %+v", structured)
	}
	text := result["content"].([]any)[0].(map[string]any)["text"].(string)
	var fromText map[string]any
	if err := json.Unmarshal([]byte(text), &fromText); err != nil {
		t.Fatalf("analyze content is not JSON: %v", err)
	}
	if fromText["units"] == nil {
		t.Errorf("text content lost the analyze plan: %s", text)
	}
}

func TestNotificationsNeverReceiveAResponse(t *testing.T) {
	replies := run(t,
		`{"jsonrpc":"2.0","method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"ping"}`,
		`{"jsonrpc":"2.0","method":"tools/list"}`,
		`{"jsonrpc":"2.0","method":"prompts/list"}`,
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":99}}`,
		`{"jsonrpc":"2.0","method":"unknown/notification"}`,
	)
	if len(replies) != 0 {
		t.Fatalf("notifications must not be answered, got %d: %+v", len(replies), replies)
	}
}

func TestToolResultsCarryStructuredContentAndVerdict(t *testing.T) {
	tests := []struct {
		name, text     string
		wantVerdict    string
		wantError      any
		wantStructured bool
	}{
		{"gate", `{"passed":false,"reasons":["cases differ"]}`, "fail", true, true},
		{"gate", `{"passed":true,"reasons":[]}`, "pass", false, true},
		{"diff", `{"cases":2,"matched":1,"passed":false}`, "fail", true, true},
		{"fuzz", `{"calls":1,"matched":0,"mismatches":[{"fn":"slug"}]}`, "fail", true, true},
		{"fuzz", `{"calls":1,"matched":1,"mismatches":[]}`, "pass", false, true},
		{"analyze", `{"units":[]}`, "", nil, true},
		{"map", "PORT-MAP.md\n# Port map", "", nil, false},
	}
	for _, tt := range tests {
		result := toolResult(tt.name, tt.text)
		if tt.wantStructured {
			if _, ok := result["structuredContent"].(map[string]any); !ok {
				t.Errorf("%s: JSON output has no structuredContent: %+v", tt.name, result)
				continue
			}
		} else if _, ok := result["structuredContent"]; ok {
			t.Errorf("%s: plain text grew structuredContent: %+v", tt.name, result)
		}
		gotError, hasError := result["isError"]
		if tt.wantVerdict == "" {
			if hasError {
				t.Errorf("%s: a tool without a verdict should not set isError: %+v", tt.name, result)
			}
			continue
		}
		if !hasError || gotError != tt.wantError {
			t.Errorf("%s: isError = %v (present %v), want %v", tt.name, gotError, hasError, tt.wantError)
		}
		structured := result["structuredContent"].(map[string]any)
		if structured["verdict"] != tt.wantVerdict || structured["ok"] != (tt.wantVerdict == "pass") {
			t.Errorf("%s: verdict/ok = %v/%v, want %s", tt.name, structured["verdict"], structured["ok"], tt.wantVerdict)
		}
		text := result["content"].([]map[string]any)[0]["text"].(string)
		var fromText map[string]any
		if err := json.Unmarshal([]byte(text), &fromText); err != nil {
			t.Errorf("%s: text is not JSON after adding the verdict: %v\n%s", tt.name, err, text)
			continue
		}
		if fromText["verdict"] != tt.wantVerdict {
			t.Errorf("%s: text verdict = %v, want %s", tt.name, fromText["verdict"], tt.wantVerdict)
		}
	}
}

func TestToolFailuresCarryStructuredClassification(t *testing.T) {
	replies := run(t,
		frame(t, 1, "tools/call", map[string]any{"name": "nope", "arguments": map[string]any{}}),
		frame(t, 2, "tools/call", map[string]any{"name": "analyze", "arguments": map[string]any{}}),
	)
	unknown := resultAt(t, replies, 0)
	if unknown["isError"] != true {
		t.Fatalf("unknown tool should fail: %+v", unknown)
	}
	structured := unknown["structuredContent"].(map[string]any)
	if structured["code"] != "unknown_tool" || structured["retryable"] != false {
		t.Errorf("unknown tool classification: %+v", structured)
	}
	if next, _ := structured["next"].(string); !strings.Contains(next, "tools/list") {
		t.Errorf("unknown tool next step: %+v", structured)
	}
	if _, ok := structured["next"].(string); !ok {
		t.Errorf("known failure should carry a next hint: %+v", structured)
	}
	invalid := resultAt(t, replies, 1)["structuredContent"].(map[string]any)
	if invalid["code"] != "invalid_arguments" {
		t.Errorf("missing argument classification: %+v", invalid)
	}
	if value, present := invalid["next"]; !present || value != nil {
		t.Errorf("invalid arguments should carry next: null, got present=%v value=%v", present, value)
	}

	tests := []struct {
		text      string
		args      map[string]any
		code      string
		retryable bool
		next      string
	}{
		{"no cases to compare: missing", map[string]any{"crate": "/work/crate"}, "no_recording", false, "golang-anything record /work/crate"},
		{"workload still running after 5s", map[string]any{"repo": "/repo"}, "timed_out", true, "retry; if it times out again, check the workload timeout"},
		{"no kept result `abc`: results are kept for 7 days", map[string]any{"crate": "/work/crate"}, "result_not_kept", false, "Run the tool that gave the result id again, or call it with `detail: \"complete\"` for everything at once."},
		{"gate: stale recording: src/x.ts changed since record (fingerprint mismatch) — re-record", map[string]any{"crate": "/work/crate"}, "stale_recording", false, "golang-anything record /work/crate"},
		{"build: /work/crate has no cmd/portctl yet: run `golang-anything bridge /work/crate` once before build", map[string]any{"crate": "/work/crate"}, "not_bridged", false, "golang-anything bridge /work/crate"},
		{"building the port: exit status 1", map[string]any{"crate": "/work/crate"}, "build_failed", false, "fix the compiler errors in the message, then golang-anything build /work/crate"},
		{"check the workload command (`node missing.mjs`): not found", map[string]any{"repo": "/repo"}, "program_not_found", false, ""},
		{"`clang` not found; run `golang-anything doctor`", map[string]any{"repo": "/repo"}, "missing_tool", false, "golang-anything doctor"},
		{"recorded cases match; switch it on once they all do", map[string]any{"crate": "/work/crate"}, "cases_mismatch", false, "golang-anything diff /work/crate"},
		{"open x: No such file or directory", nil, "not_found", false, ""},
		{"something unexpected", nil, "failed", false, ""},
	}
	for _, tt := range tests {
		structured := failedToolResult(tt.text, tt.args)["structuredContent"].(map[string]any)
		if structured["code"] != tt.code || structured["retryable"] != tt.retryable {
			t.Errorf("failure %q classified as %+v, want code %s retryable %v", tt.text, structured, tt.code, tt.retryable)
		}
		if tt.next == "" {
			if value, present := structured["next"]; !present || value != nil {
				t.Errorf("failure %q next = %v (present %v), want nil", tt.text, value, present)
			}
		} else if structured["next"] != tt.next {
			t.Errorf("failure %q next = %v, want %q", tt.text, structured["next"], tt.next)
		}
	}
}
