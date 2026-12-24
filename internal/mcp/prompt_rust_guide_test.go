//go:build cgo

package mcp

import (
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/rules"
)

func TestRustGuideArgumentsWorkAcrossPrompts(t *testing.T) {
	dir := t.TempDir()
	rule := "Preserve the status code."
	if _, err := rules.Add(dir, []string{rule}); err != nil {
		t.Fatalf("add rule: %v", err)
	}
	replies := run(t,
		frame(t, 1, "prompts/list", map[string]any{}),
		frame(t, 2, "prompts/get", map[string]any{
			"name": "port_unit",
			"arguments": map[string]any{
				"path": dir, "rust_issue": "E0382", "domain": "web",
			},
		}),
		frame(t, 3, "prompts/get", map[string]any{
			"name": "port_whole_app",
			"arguments": map[string]any{
				"path": dir, "rust_issue": "E0382", "domain": "web",
			},
		}),
	)
	list := resultAt(t, replies, 0)["prompts"].([]any)
	names := map[string]bool{}
	for _, entry := range list {
		prompt := entry.(map[string]any)
		args := map[string]map[string]any{}
		for _, raw := range prompt["arguments"].([]any) {
			arg := raw.(map[string]any)
			args[arg["name"].(string)] = arg
		}
		names[prompt["name"].(string)] = true
		if args["rust_issue"] == nil || args["rust_issue"]["required"] != false ||
			args["domain"] == nil || args["domain"]["required"] != false {
			t.Errorf("prompt %s is missing optional Rust guide arguments: %+v", prompt["name"], args)
		}
		if !strings.Contains(args["rust_issue"]["description"].(string), "E0382") ||
			!strings.Contains(args["domain"]["description"].(string), "cloud-native") {
			t.Errorf("prompt %s guide argument description does not list known names", prompt["name"])
		}
	}
	if len(names) != 2 {
		t.Fatalf("prompt names = %v", names)
	}

	for i := 1; i <= 2; i++ {
		result := resultAt(t, replies, i)
		text := result["messages"].([]any)[0].(map[string]any)["content"].(map[string]any)["text"].(string)
		for _, want := range []string{
			"Rust migration check (ownership)",
			"m01-ownership",
			"domain-web",
			"intermediate reads",
			"diff and gate",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("prompt %d omitted %q:\n%s", i, want, text)
			}
		}
		if !strings.HasSuffix(text, "- "+rule) {
			t.Errorf("prompt %d did not keep project rules after the guide:\n%s", i, text)
		}
	}
}

func TestRustGuideArgumentsMustBeValidStringsAndKnownNames(t *testing.T) {
	dir := t.TempDir()
	bad := []map[string]any{
		{"path": dir, "rust_issue": 123},
		{"path": dir, "rust_issue": "  "},
		{"path": dir, "rust_issue": "../untrusted"},
		{"path": dir, "domain": "web"},
		{"path": dir, "rust_issue": "E0382", "domain": false},
		{"path": dir, "rust_issue": "E0382", "domain": "other"},
		{"path": dir, "rust_issue": "E0000"},
	}
	frames := make([]string, 0, len(bad))
	for i, args := range bad {
		frames = append(frames, frame(t, i+1, "prompts/get", map[string]any{
			"name": "port_unit", "arguments": args,
		}))
	}
	replies := run(t, frames...)
	if len(replies) != len(bad) {
		t.Fatalf("want %d replies, got %d: %+v", len(bad), len(replies), replies)
	}
	for i, args := range bad {
		if got := errorCodeAt(t, replies, i); got != -32602 {
			t.Errorf("arguments %v: error code %v, want -32602", args, got)
		}
	}
}
