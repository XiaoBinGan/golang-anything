//go:build cgo

package mcp

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSchemaValidationRecursesIntoArraysObjectsAndEnums(t *testing.T) {
	spec := tool{Name: "sample", InputSchema: obj(map[string]any{
		"list":  map[string]any{"type": "array", "minItems": 1, "items": str("an item")},
		"count": map[string]any{"type": "number", "minimum": 1},
		"mode":  map[string]any{"type": "string", "enum": []string{"fast", "safe"}},
		"match": map[string]any{
			"type":                 "object",
			"additionalProperties": map[string]any{"type": []string{"string", "number", "boolean", "null"}},
		},
	}, "list", "count", "mode")}
	valid := map[string]any{
		"list":  []any{"a", "b"},
		"count": float64(2),
		"mode":  "safe",
		"match": map[string]any{"id": "u1", "n": float64(3), "ok": true, "none": nil},
	}
	if err := validateToolArguments("sample", valid, spec); err != nil {
		t.Fatalf("valid recursive arguments rejected: %v", err)
	}
	bad := []struct {
		name string
		args map[string]any
		want string
	}{
		{"array shape", map[string]any{"list": "a", "count": float64(2), "mode": "fast"}, "needs an array"},
		{"array item", map[string]any{"list": []any{"a", float64(2)}, "count": float64(2), "mode": "fast"}, "needs a string"},
		{"empty array", map[string]any{"list": []any{}, "count": float64(2), "mode": "fast"}, "at least 1"},
		{"number minimum", map[string]any{"list": []any{"a"}, "count": float64(0.5), "mode": "fast"}, "at least 1"},
		{"enum", map[string]any{"list": []any{"a"}, "count": float64(2), "mode": "slow"}, "not one of"},
		{"additional property", map[string]any{"list": []any{"a"}, "count": float64(2), "mode": "fast", "match": map[string]any{"id": []any{"nested"}}}, "needs string or number or boolean or null"},
	}
	for _, tt := range bad {
		err := validateToolArguments("sample", tt.args, spec)
		if err == nil || !strings.HasPrefix(err.Error(), "invalid arguments:") || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: error = %v, want invalid arguments containing %q", tt.name, err, tt.want)
		}
	}
}

func TestExistingSchemasRejectBadNestedArgumentsOnTheWire(t *testing.T) {
	replies := run(t,
		frame(t, 1, "tools/call", map[string]any{"name": "analyze", "arguments": map[string]any{"repo": ".", "detail": "verbose"}}),
		frame(t, 2, "tools/call", map[string]any{"name": "result", "arguments": map[string]any{"id": strings.Repeat("a", 64), "match": map[string]any{"id": []any{"nested"}}}}),
		frame(t, 3, "tools/call", map[string]any{"name": "profile", "arguments": map[string]any{"root": ".", "command": []any{"node", 7}}}),
		frame(t, 4, "tools/call", map[string]any{"name": "diff", "arguments": map[string]any{"crate": ".", "show": "five"}}),
	)
	if len(replies) != 4 {
		t.Fatalf("want 4 replies, got %d: %+v", len(replies), replies)
	}
	for i := range replies {
		result := resultAt(t, replies, i)
		if result["isError"] != true {
			t.Errorf("reply %d should be an error: %+v", i+1, result)
			continue
		}
		structured := result["structuredContent"].(map[string]any)
		if structured["code"] != "invalid_arguments" {
			t.Errorf("reply %d code = %v, want invalid_arguments: %+v", i+1, structured["code"], structured)
		}
	}
}

func TestRootAliasAndArgvProfileInputAreAccepted(t *testing.T) {
	spec, ok := toolNamed("analyze")
	if !ok {
		t.Fatal("analyze tool is missing")
	}
	if _, ok := spec.InputSchema["properties"].(map[string]any)["root"]; !ok {
		t.Fatal("analyze schema has no root alias")
	}
	if required, _ := spec.InputSchema["required"].([]string); len(required) != 0 {
		t.Fatalf("analyze still requires one spelling even though repo and root are alternatives: %v", required)
	}
	repo := filepath.Join("..", "..", "testdata", "waves")
	if _, err := os.Stat(repo); err != nil {
		t.Skip("fixture moved")
	}
	abs, err := filepath.Abs(repo)
	if err != nil {
		t.Fatal(err)
	}
	replies := run(t, frame(t, 1, "tools/call", map[string]any{
		"name": "analyze", "arguments": map[string]any{"root": filepath.ToSlash(abs)},
	}))
	result := resultAt(t, replies, 0)
	if result["isError"] == true {
		t.Fatalf("analyze with root failed: %+v", result)
	}
	if units, _ := result["structuredContent"].(map[string]any)["units"].([]any); len(units) == 0 {
		t.Fatalf("analyze with root returned no units: %+v", result)
	}
	profileSpec, _ := toolNamed("profile")
	command := profileSpec.InputSchema["properties"].(map[string]any)["command"].(map[string]any)
	if got := command["type"]; len(got.([]string)) != 2 || got.([]string)[0] != "string" || got.([]string)[1] != "array" {
		t.Errorf("profile.command type = %v, want string or array", got)
	}
	shown, _ := toolNamed("diff")
	if _, ok := shown.InputSchema["properties"].(map[string]any)["show"]; !ok {
		t.Error("diff schema has no upstream show alias")
	}
}

func TestDiagnosticToolSchemasCarryTypedCollectionsAndBounds(t *testing.T) {
	checks := map[string]struct {
		field string
		want  string
	}{
		"mutate":   {"limit", "integer"},
		"rules":    {"add", "array"},
		"coverage": {"intervals", "array"},
		"cases":    {"stats", "boolean"},
		"explore":  {"states", "integer"},
	}
	for name, check := range checks {
		spec, ok := toolNamed(name)
		if !ok {
			t.Fatalf("missing tool %q", name)
		}
		field, ok := spec.InputSchema["properties"].(map[string]any)[check.field].(map[string]any)
		if !ok || field["type"] != check.want {
			t.Errorf("%s.%s schema = %+v, want type %s", name, check.field, field, check.want)
		}
	}
	mutate, _ := toolNamed("mutate")
	limit := mutate.InputSchema["properties"].(map[string]any)["limit"].(map[string]any)
	if limit["minimum"] != 1 || limit["maximum"] != 64 {
		t.Errorf("mutate.limit bounds = %+v, want 1..64", limit)
	}
	spec := tool{Name: "bounded", InputSchema: obj(map[string]any{
		"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 64},
	})}
	if err := validateToolArguments("bounded", map[string]any{"limit": float64(65)}, spec); err == nil || !strings.Contains(err.Error(), "at most 64") {
		t.Errorf("maximum was not enforced: %v", err)
	}
}

func TestOptionalNullArgumentsAreAbsentButRequiredNullIsRejected(t *testing.T) {
	spec, ok := toolNamed("fuzz")
	if !ok {
		t.Fatal("fuzz tool is missing")
	}
	if err := validateToolArguments("fuzz", map[string]any{
		"crate": "/work/crate", "count": nil, "seed": nil, "keep": nil,
	}, spec); err != nil {
		t.Fatalf("optional null arguments rejected: %v", err)
	}
	if err := validateToolArguments("fuzz", map[string]any{"crate": nil}, spec); err == nil ||
		!strings.HasPrefix(err.Error(), "invalid arguments:") {
		t.Fatalf("required null argument accepted: %v", err)
	}
	if err := validateToolArguments("profile", map[string]any{
		"repo": "/repo", "command": []any{"node", nil},
	}, mustTool(t, "profile")); err == nil || !strings.Contains(err.Error(), "needs a string") {
		t.Fatalf("null in an argv array was dropped instead of refused: %v", err)
	}

	repo := filepath.Join("..", "..", "testdata", "waves")
	if _, err := os.Stat(repo); err != nil {
		t.Skip("fixture moved")
	}
	replies := run(t, frame(t, 1, "tools/call", map[string]any{
		"name": "analyze", "arguments": map[string]any{"repo": filepath.ToSlash(repo), "detail": nil},
	}))
	result := resultAt(t, replies, 0)
	if result["isError"] == true {
		t.Fatalf("analyze with optional detail:null failed: %+v", result)
	}
	if _, ok := result["structuredContent"].(map[string]any)["units"].([]any); !ok {
		t.Fatalf("analyze with optional detail:null lost its plan: %+v", result)
	}
}

func mustTool(t *testing.T, name string) tool {
	t.Helper()
	spec, ok := toolNamed(name)
	if !ok {
		t.Fatalf("%s tool is missing", name)
	}
	return spec
}

func TestIntegerArgumentsRejectValuesBeyondExactFloat64Range(t *testing.T) {
	spec := mustTool(t, "fuzz")
	for _, value := range []float64{1e20, math.Ldexp(1, 53), math.MaxFloat64} {
		err := validateToolArguments("fuzz", map[string]any{"crate": "/work/crate", "count": value}, spec)
		if err == nil || !strings.HasPrefix(err.Error(), "invalid arguments:") {
			t.Errorf("count %g: error = %v, want invalid arguments", value, err)
		}
	}
	for _, value := range []float64{0, 1, math.Ldexp(1, 53) - 1} {
		if err := validateToolArguments("fuzz", map[string]any{"crate": "/work/crate", "count": value}, spec); err != nil {
			t.Errorf("count %g rejected: %v", value, err)
		}
	}
	replies := run(t, frame(t, 1, "tools/call", map[string]any{
		"name": "fuzz", "arguments": map[string]any{"crate": t.TempDir(), "count": 1e20},
	}))
	structured := resultAt(t, replies, 0)["structuredContent"].(map[string]any)
	if structured["code"] != "invalid_arguments" {
		t.Fatalf("overflowing count reached the tool: %+v", structured)
	}
}
