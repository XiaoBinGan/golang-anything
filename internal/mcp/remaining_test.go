//go:build cgo

package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestRemainingToolsCarryTheirUpstreamInputSchemas(t *testing.T) {
	want := map[string][]string{
		"bridge":                {"root", "unit"},
		"build":                 {"crate"},
		"go":                    {"root", "command"},
		"shadow":                {"crate"},
		"selftest":              {},
		"app_record":            {"repo"},
		"app_replay":            {"repo"},
		"app_front_door":        {"repo"},
		"app_wire":              {"repo", "unit"},
		"obligations_check":     {"repo"},
		"obligations_fallbacks": {"repo", "journals"},
		"app_lift":              {"repo"},
		"app_drift":             {"repo"},
		"spec_check":            {"dir"},
	}
	for name, wantRequired := range want {
		spec, ok := toolNamed(name)
		if !ok {
			t.Errorf("missing remaining tool %q", name)
			continue
		}
		if spec.Description == "" || spec.InputSchema["type"] != "object" {
			t.Errorf("%s has no usable description or object schema: %+v", name, spec)
		}
		required, _ := spec.InputSchema["required"].([]string)
		gotRequired := append([]string{}, required...)
		sort.Strings(gotRequired)
		sort.Strings(wantRequired)
		if strings.Join(gotRequired, ",") != strings.Join(wantRequired, ",") {
			t.Errorf("%s required = %v, want %v", name, gotRequired, wantRequired)
		}
	}
	record, _ := toolNamed("app_record")
	props := record.InputSchema["properties"].(map[string]any)
	for _, field := range []string{"run", "inputs", "stderr", "http", "port", "effects", "effect_env", "fresh", "float_tolerance"} {
		if props[field] == nil {
			t.Errorf("app_record schema is missing %q", field)
		}
	}
	stderr := props["stderr"].(map[string]any)
	if stderr["type"] != "string" || strings.Join(stderr["enum"].([]string), ",") != "exact,status-only" {
		t.Errorf("app_record.stderr schema = %+v", stderr)
	}
	if run := props["run"].(map[string]any); run["type"] != "array" {
		t.Errorf("app_record.run schema = %+v, want array", run)
	}
	port := props["port"].(map[string]any)
	if port["type"] != "integer" || port["minimum"] != 0 || port["maximum"] != 65535 {
		t.Errorf("app_record.port bounds = %+v", port)
	}
	fallbacks, _ := toolNamed("obligations_fallbacks")
	journals := fallbacks.InputSchema["properties"].(map[string]any)["journals"].(map[string]any)
	if journals["type"] != "array" || journals["minItems"] != 1 {
		t.Errorf("obligations_fallbacks.journals schema = %+v", journals)
	}
	front, _ := toolNamed("app_front_door")
	if front.InputSchema["properties"].(map[string]any)["check"].(map[string]any)["type"] != "boolean" {
		t.Errorf("app_front_door.check is not boolean: %+v", front.InputSchema)
	}
	goTool, _ := toolNamed("go")
	command := goTool.InputSchema["properties"].(map[string]any)["command"].(map[string]any)
	if command["type"] != "array" || command["items"].(map[string]any)["type"] != "string" {
		t.Errorf("go.command schema = %+v, want array of strings", command)
	}
}

func TestRemainingToolsRejectBadArgumentsOnTheWire(t *testing.T) {
	replies := run(t,
		frame(t, 1, "tools/call", map[string]any{"name": "app_record", "arguments": map[string]any{}}),
		frame(t, 2, "tools/call", map[string]any{"name": "app_record", "arguments": map[string]any{"repo": ".", "run": "python cli.py"}}),
		frame(t, 3, "tools/call", map[string]any{"name": "app_replay", "arguments": map[string]any{"repo": ".", "port": "http"}}),
		frame(t, 4, "tools/call", map[string]any{"name": "obligations_fallbacks", "arguments": map[string]any{"repo": ".", "journals": []any{}}}),
		frame(t, 5, "tools/call", map[string]any{"name": "app_front_door", "arguments": map[string]any{"repo": 5}}),
		frame(t, 6, "tools/call", map[string]any{"name": "bridge", "arguments": map[string]any{"root": ".", "unit": 5}}),
		frame(t, 7, "tools/call", map[string]any{"name": "app_wire", "arguments": map[string]any{"repo": ".", "unit": nil}}),
		frame(t, 8, "tools/call", map[string]any{"name": "spec_check", "arguments": map[string]any{}}),
	)
	if len(replies) != 8 {
		t.Fatalf("want 8 replies, got %d: %+v", len(replies), replies)
	}
	for i := range replies {
		result := resultAt(t, replies, i)
		if result["isError"] != true {
			t.Errorf("reply %d should be an error: %+v", i+1, result)
			continue
		}
		structured, _ := result["structuredContent"].(map[string]any)
		if structured["code"] != "invalid_arguments" {
			t.Errorf("reply %d code = %v, want invalid_arguments: %+v", i+1, structured["code"], structured)
		}
	}
}

func TestObligationsCheckReturnsStandingEvenWithBlockers(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "script.py"), []byte("print('x')\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "rust"), 0o755); err != nil {
		t.Fatal(err)
	}
	source := "lang = \"python\"\nentry = [\"script.py\"]\ncommands = [\"serve\"]\n"
	if err := os.WriteFile(filepath.Join(root, "rust", "obligations-source.toml"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	replies := run(t, frame(t, 1, "tools/call", map[string]any{
		"name": "obligations_check", "arguments": map[string]any{"repo": root, "detail": "complete"},
	}))
	result := resultAt(t, replies, 0)
	if result["isError"] == true {
		t.Fatalf("obligations_check treated blockers as a tool failure: %+v", result)
	}
	text := result["content"].([]any)[0].(map[string]any)["text"].(string)
	var standing struct {
		Schema   string `json:"schema"`
		Blocking struct {
			Uncovered []any `json:"uncovered"`
		} `json:"blocking"`
	}
	if err := json.Unmarshal([]byte(text), &standing); err != nil {
		t.Fatalf("obligations_check did not answer JSON: %v\n%s", err, text)
	}
	if standing.Schema != "rust-anything/standing@1" {
		t.Errorf("standing schema = %q\n%s", standing.Schema, standing)
	}
}

func TestRemainingToolVerdicts(t *testing.T) {
	cases := []struct {
		name   string
		value  map[string]any
		failed bool
		has    bool
	}{
		{"selftest", map[string]any{"passed": false}, true, true},
		{"selftest", map[string]any{"passed": true}, false, true},
		{"spec_check", map[string]any{"done": false}, true, true},
		{"spec_check", map[string]any{"done": true}, false, true},
		{"app_replay", map[string]any{"failures": []any{"one"}}, true, true},
		{"app_replay", map[string]any{"failures": []any{}}, false, true},
		{"app_front_door", map[string]any{"replay": nil}, false, true},
		{"app_wire", map[string]any{"replay": map[string]any{"failures": []any{"one"}}}, true, true},
		{"app_lift", map[string]any{"lifted": false}, true, true},
		{"app_lift", map[string]any{"lifted": true}, false, true},
		{"app_drift", map[string]any{"drifted": true}, true, true},
		{"app_drift", map[string]any{"drifted": false}, false, true},
		{"go", map[string]any{"stage": "thin"}, true, true},
		{"go", map[string]any{"stage": "on"}, false, true},
		{"go", map[string]any{"stage": "waiting_for_port"}, false, true},
		{"obligations_check", map[string]any{"schema": "rust-anything/standing@1"}, false, false},
	}
	for _, tt := range cases {
		failed, has := verdictFailed(tt.name, tt.value)
		if failed != tt.failed || has != tt.has {
			t.Errorf("%s %+v: failed, has = %v, %v; want %v, %v", tt.name, tt.value, failed, has, tt.failed, tt.has)
		}
	}
}

func TestAppRecordAndReplayToolsUseTheSameBackend(t *testing.T) {
	root := t.TempDir()
	recordReplies := run(t, frame(t, 1, "tools/call", map[string]any{"name": "app_record", "arguments": map[string]any{
		"repo": root, "run": []any{"echo", "hello"},
	}}))
	recorded := resultAt(t, recordReplies, 0)
	if recorded["isError"] == true {
		t.Fatalf("app_record failed: %+v", recorded)
	}
	var recordOut struct {
		Cases  int `json:"cases"`
		Passed int `json:"passed"`
	}
	text := recorded["content"].([]any)[0].(map[string]any)["text"].(string)
	if err := json.Unmarshal([]byte(text), &recordOut); err != nil {
		t.Fatalf("app_record did not answer JSON: %v\n%s", err, text)
	}
	if recordOut.Cases == 0 || recordOut.Passed != recordOut.Cases {
		t.Fatalf("app_record outcome = %+v", recordOut)
	}
	replayReplies := run(t, frame(t, 2, "tools/call", map[string]any{"name": "app_replay", "arguments": map[string]any{
		"repo": root,
	}}))
	replay := resultAt(t, replayReplies, 0)
	if replay["isError"] == true {
		t.Fatalf("app_replay failed: %+v", replay)
	}
	structured := replay["structuredContent"].(map[string]any)
	if structured["verdict"] != "pass" || structured["ok"] != true {
		t.Fatalf("app_replay verdict = %+v", structured)
	}
	if failures, _ := structured["failures"].([]any); len(failures) != 0 {
		t.Fatalf("app_replay failures = %+v", structured)
	}
}
