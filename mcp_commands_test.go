package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The diagnostic MCP tools answer through the same CLI command the person runs. These calls
// exercise the command map rather than a second implementation in internal/mcp.
func TestMCPCommandsDelegateDiagnosticsAndWriterTools(t *testing.T) {
	commands := mcpCommands()
	for _, name := range []string{"cases", "coverage", "confidence", "next", "rules", "log", "report", "package", "mutate", "new", "explore", "go"} {
		if commands[name] == nil {
			t.Fatalf("mcpCommands has no %q command", name)
		}
	}

	repo := t.TempDir()
	rule := "Keep \\r\\n line endings in output."
	out, err := commands["rules"](map[string]any{"root": repo, "add": []any{rule}})
	if err != nil {
		t.Fatalf("rules add: %v", err)
	}
	var added struct {
		Added []string `json:"added"`
		Rules []string `json:"rules"`
	}
	if err := json.Unmarshal([]byte(out), &added); err != nil {
		t.Fatalf("rules add did not answer JSON: %v\n%s", err, out)
	}
	if len(added.Added) != 1 || added.Added[0] != rule || len(added.Rules) != 1 {
		t.Fatalf("rules add outcome = %+v", added)
	}
	out, err = commands["rules"](map[string]any{"root": repo})
	if err != nil {
		t.Fatalf("rules read: %v", err)
	}
	var read struct {
		Rules []string `json:"rules"`
	}
	if err := json.Unmarshal([]byte(out), &read); err != nil {
		t.Fatalf("rules read did not answer JSON: %v\n%s", err, out)
	}
	if len(read.Rules) != 1 || read.Rules[0] != rule {
		t.Fatalf("rules read omitted the rule it just added: %+v", read)
	}

	appDir := filepath.Join(repo, "fresh-app")
	out, err = commands["new"](map[string]any{"dir": appDir, "name": "fresh"})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	var created struct {
		Name  string   `json:"name"`
		Files []string `json:"files"`
	}
	if err := json.Unmarshal([]byte(out), &created); err != nil {
		t.Fatalf("new did not answer JSON: %v\n%s", err, out)
	}
	if created.Name != "fresh" || len(created.Files) == 0 {
		t.Fatalf("new outcome = %+v", created)
	}
	if _, err := os.Stat(filepath.Join(appDir, "go.mod")); err != nil {
		t.Fatalf("new did not write the app: %v", err)
	}

	crate := t.TempDir()
	fixture := []byte("{\"fn\":\"f\",\"args\":[1],\"ok\":2}\n")
	if err := os.WriteFile(filepath.Join(crate, "cases.jsonl"), fixture, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err = commands["cases"](map[string]any{"crate": crate, "stats": true})
	if err != nil {
		t.Fatalf("cases: %v", err)
	}
	var summary map[string]any
	if err := json.Unmarshal([]byte(out), &summary); err != nil {
		t.Fatalf("cases did not answer JSON: %v\n%s", err, out)
	}
	if len(summary) == 0 {
		t.Fatalf("cases answered no function summary: %s", out)
	}
}

func TestMCPCommandsForwardUpstreamOptions(t *testing.T) {
	commands := mcpCommands()
	if _, err := commands["bench"](map[string]any{
		"crate": t.TempDir(), "batch_sizes": "1,2",
	}); err == nil || !strings.Contains(err.Error(), "--batch-sizes requires --batch-sweep") {
		t.Errorf("bench batch_sizes was not forwarded: %v", err)
	}
	if _, err := commands["explore"](map[string]any{
		"crate": t.TempDir(), "depth": float64(-1),
	}); err == nil || !strings.Contains(err.Error(), "--depth must not be negative") {
		t.Errorf("explore depth was not forwarded: %v", err)
	}
	crate := t.TempDir()
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"),
		[]byte(`{"unit":"f.ts","exports":[{"name":"f","blocked":""}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "cases.jsonl"),
		[]byte("{\"fn\":\"f\",\"args\":[1],\"ok\":2}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := commands["next"](map[string]any{
		"crate": crate, "intervals": []any{"bogus"},
	}); err == nil {
		t.Error("next intervals were not forwarded: an invalid interval was accepted")
	}
}
