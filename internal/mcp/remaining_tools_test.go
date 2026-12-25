//go:build cgo

package mcp

import (
	"reflect"
	"testing"
)

func TestRemainingToolSchemasDescribeAndValidate(t *testing.T) {
	required := map[string][]string{
		"bridge":                {"crate"},
		"build":                 {"crate"},
		"go":                    {"root"},
		"shadow":                {"crate"},
		"selftest":              nil,
		"spec_check":            {"dir"},
		"obligations_check":     {"repo"},
		"obligations_fallbacks": {"repo", "journals"},
	}
	for name, want := range required {
		spec, ok := toolNamed(name)
		if !ok {
			t.Fatalf("missing tool %q", name)
		}
		if got := schemaRequired(spec.InputSchema); len(got) != len(want) || (len(want) > 0 && !reflect.DeepEqual(got, want)) {
			t.Errorf("%s required = %v, want %v", name, got, want)
		}
		if spec.Description == "" {
			t.Errorf("%s has no description", name)
		}
		if spec.Title == "" || spec.Annotations.Title != spec.Title {
			t.Errorf("%s has no matching title and annotation title", name)
		}
	}

	build, _ := toolNamed("build")
	props := build.InputSchema["properties"].(map[string]any)
	profile := props["profile"].(map[string]any)
	if !reflect.DeepEqual(profile["enum"], []string{"host", "android"}) {
		t.Errorf("build.profile enum = %v, want host and android", profile["enum"])
	}
	abi := props["abi"].(map[string]any)
	if abi["type"] != "array" {
		t.Errorf("build.abi type = %v, want array", abi["type"])
	}
	items := abi["items"].(map[string]any)
	if !reflect.DeepEqual(items["enum"], []string{"arm64-v8a", "armeabi-v7a", "x86_64", "x86"}) {
		t.Errorf("build.abi items enum = %v", items["enum"])
	}
	if api := props["api"].(map[string]any); api["minimum"] != 0 {
		t.Errorf("build.api minimum = %v, want 0", api["minimum"])
	}

	goTool, _ := toolNamed("go")
	goProps := goTool.InputSchema["properties"].(map[string]any)
	if command := goProps["command"].(map[string]any); command["type"] != "array" {
		t.Errorf("go.command type = %v, want array", command["type"])
	}
	if _, ok := goProps["unit"]; !ok {
		t.Error("go schema has no unit")
	}
	if _, ok := goProps["crate"]; !ok {
		t.Error("go schema has no crate")
	}

	fallbacks, _ := toolNamed("obligations_fallbacks")
	journals := fallbacks.InputSchema["properties"].(map[string]any)["journals"].(map[string]any)
	if journals["type"] != "array" || journals["minItems"] != 1 {
		t.Errorf("obligations_fallbacks.journals = %+v, want a nonempty array", journals)
	}

	valid := map[string]map[string]any{
		"bridge":                {"crate": "/tmp/crate"},
		"build":                 {"crate": "/tmp/crate", "profile": "android", "abi": []any{"arm64-v8a"}, "api": float64(26)},
		"go":                    {"root": "/tmp/repo", "command": []any{"go", "test", "./..."}, "unit": "a.go", "crate": "/tmp/crate"},
		"shadow":                {"crate": "/tmp/crate"},
		"selftest":              {},
		"spec_check":            {"dir": "/tmp/app", "case": "hello"},
		"obligations_check":     {"repo": "/tmp/repo", "detail": "summary"},
		"obligations_fallbacks": {"repo": "/tmp/repo", "journals": []any{"fallbacks.jsonl"}, "write": true, "inputs": "/tmp/inputs.jsonl"},
	}
	for name, args := range valid {
		spec, _ := toolNamed(name)
		if err := validateToolArguments(name, args, spec); err != nil {
			t.Errorf("%s rejected valid arguments: %v", name, err)
		}
	}

	bad := []struct {
		name string
		args map[string]any
	}{
		{"bridge", map[string]any{}},
		{"build", map[string]any{"crate": "x", "profile": "ios"}},
		{"build", map[string]any{"crate": "x", "abi": []any{"riscv64"}}},
		{"go", map[string]any{"root": "x", "command": "go test"}},
		{"shadow", map[string]any{}},
		{"spec_check", map[string]any{}},
		{"obligations_check", map[string]any{"repo": "x", "detail": "verbose"}},
		{"obligations_fallbacks", map[string]any{"repo": "x", "journals": []any{}}},
	}
	for _, tc := range bad {
		spec, _ := toolNamed(tc.name)
		if err := validateToolArguments(tc.name, tc.args, spec); err == nil {
			t.Errorf("%s accepted invalid arguments %+v", tc.name, tc.args)
		}
	}
}

func TestRemainingToolsRejectBadArgumentsOnWire(t *testing.T) {
	replies := run(t,
		frame(t, 1, "tools/call", map[string]any{"name": "bridge", "arguments": map[string]any{}}),
		frame(t, 2, "tools/call", map[string]any{"name": "build", "arguments": map[string]any{"crate": "x", "profile": "ios"}}),
		frame(t, 3, "tools/call", map[string]any{"name": "build", "arguments": map[string]any{"crate": "x", "abi": []any{"riscv64"}}}),
		frame(t, 4, "tools/call", map[string]any{"name": "go", "arguments": map[string]any{"root": "x", "command": "go test"}}),
		frame(t, 5, "tools/call", map[string]any{"name": "spec_check", "arguments": map[string]any{}}),
		frame(t, 6, "tools/call", map[string]any{"name": "obligations_check", "arguments": map[string]any{"repo": "x", "detail": "verbose"}}),
		frame(t, 7, "tools/call", map[string]any{"name": "obligations_fallbacks", "arguments": map[string]any{"repo": "x", "journals": []any{}}}),
	)
	if len(replies) != 7 {
		t.Fatalf("want 7 replies, got %d", len(replies))
	}
	for i := range replies {
		result := resultAt(t, replies, i)
		if result["isError"] != true {
			t.Errorf("reply %d should be an error: %+v", i+1, result)
			continue
		}
		structured, ok := result["structuredContent"].(map[string]any)
		if !ok || structured["code"] != "invalid_arguments" {
			t.Errorf("reply %d code = %v, want invalid_arguments: %+v", i+1, structured, result)
		}
	}
}

func TestRemainingToolsDelegateThroughTheCommandMap(t *testing.T) {
	cases := []struct {
		name string
		args map[string]any
	}{
		{"bridge", map[string]any{"crate": "/tmp/crate"}},
		{"build", map[string]any{"crate": "/tmp/crate", "profile": "android", "abi": []any{"arm64-v8a"}}},
		{"go", map[string]any{"root": "/tmp/repo", "command": []any{"go", "test", "./..."}}},
		{"shadow", map[string]any{"crate": "/tmp/crate"}},
		{"selftest", map[string]any{}},
		{"spec_check", map[string]any{"dir": "/tmp/app", "case": "hello"}},
		{"obligations_check", map[string]any{"repo": "/tmp/repo", "detail": "complete"}},
		{"obligations_fallbacks", map[string]any{"repo": "/tmp/repo", "journals": []any{"fallbacks.jsonl"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			var got map[string]any
			useCommand(t, tc.name, func(args map[string]any) (string, error) {
				called = true
				got = args
				return `{"delegated":true}`, nil
			})
			replies := run(t, frame(t, 1, "tools/call", map[string]any{"name": tc.name, "arguments": tc.args}))
			if len(replies) != 1 {
				t.Fatalf("want one reply, got %d", len(replies))
			}
			result := resultAt(t, replies, 0)
			if result["isError"] == true {
				t.Fatalf("%s returned an error: %+v", tc.name, result)
			}
			if !called {
				t.Fatalf("%s did not reach the delegated command", tc.name)
			}
			for key, want := range tc.args {
				if !reflect.DeepEqual(got[key], want) {
					t.Errorf("%s argument %q = %#v, want %#v", tc.name, key, got[key], want)
				}
			}
		})
	}
}

func TestRemainingVerdictToolsSetIsError(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{"selftest", `{"passed":false,"checks":[]}`},
		{"spec_check", `{"done":false,"check":{"ok":false}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useCommand(t, tc.name, func(map[string]any) (string, error) { return tc.body, nil })
			args := map[string]any{"dir": "/tmp/app"}
			if tc.name == "selftest" {
				args = map[string]any{}
			}
			replies := run(t, frame(t, 1, "tools/call", map[string]any{"name": tc.name, "arguments": args}))
			result := resultAt(t, replies, 0)
			if result["isError"] != true {
				t.Fatalf("%s failure did not set isError: %+v", tc.name, result)
			}
			structured := result["structuredContent"].(map[string]any)
			if structured["verdict"] != "fail" || structured["ok"] != false {
				t.Errorf("%s verdict = %v, ok = %v; want fail and false", tc.name, structured["verdict"], structured["ok"])
			}
		})
	}
}
