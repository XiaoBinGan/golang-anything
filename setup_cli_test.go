package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func captureSetupOutput(t *testing.T, args ...string) (string, error) {
	t.Helper()
	oldOut := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = writer
	done := make(chan string, 1)
	go func() {
		raw, _ := io.ReadAll(reader)
		done <- string(raw)
	}()
	runErr := runSetup(args)
	_ = writer.Close()
	os.Stdout = oldOut
	out := <-done
	_ = reader.Close()
	return out, runErr
}

func TestSetupCLIKeepsPrintDryRunJSONAndDefaultClaude(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", filepath.Join(home, "empty-path"))
	claudePath := filepath.Join(home, ".claude.json")
	skillPath := filepath.Join(home, ".claude", "skills", "golang-anything", "SKILL.md")

	out, err := captureSetupOutput(t, "--print")
	if err != nil {
		t.Fatal(err)
	}
	var printed map[string]any
	if err := json.Unmarshal([]byte(out), &printed); err != nil {
		t.Fatalf("setup --print is not JSON: %v\n%s", err, out)
	}
	servers := printed["mcpServers"].(map[string]any)
	entry := servers["golang-anything"].(map[string]any)
	if got := entry["args"]; !reflect.DeepEqual(got, []any{"mcp"}) {
		t.Errorf("printed args = %#v", got)
	}
	if got, _ := entry["command"].(string); got == "" {
		t.Errorf("printed command is empty")
	}
	if _, err := os.Stat(claudePath); !os.IsNotExist(err) {
		t.Fatalf("--print wrote the Claude config (err=%v)", err)
	}

	out, err = captureSetupOutput(t, "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Would set up golang-anything") || !strings.Contains(out, "would add") {
		t.Errorf("dry-run output = %q, want a plan", out)
	}
	if _, err := os.Stat(claudePath); !os.IsNotExist(err) {
		t.Fatalf("--dry-run wrote the Claude config (err=%v)", err)
	}
	if _, err := os.Stat(skillPath); !os.IsNotExist(err) {
		t.Fatalf("--dry-run wrote the skill (err=%v)", err)
	}

	out, err = captureSetupOutput(t)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Set up golang-anything for Claude Code") || !strings.Contains(out, "Registered golang-anything with claude") {
		t.Errorf("setup output = %q", out)
	}
	firstConfig, err := os.ReadFile(claudePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(skillPath); err != nil {
		t.Fatalf("default setup did not install the Claude skill: %v", err)
	}
	if _, err := os.Stat(claudePath + ".golang-anything.bak"); !os.IsNotExist(err) {
		t.Errorf("new config should not create a backup (err=%v)", err)
	}

	out, err = captureSetupOutput(t)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "already set up") || !strings.Contains(out, "unchanged") {
		t.Errorf("second setup output = %q", out)
	}
	secondConfig, err := os.ReadFile(claudePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(firstConfig) != string(secondConfig) {
		t.Errorf("second setup rewrote the config:\n%s\n---\n%s", firstConfig, secondConfig)
	}

	out, err = captureSetupOutput(t, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("setup --json is not JSON: %v\n%s", err, out)
	}
	for _, key := range []string{"agent", "dry_run", "planned", "wrote", "config", "agents", "changes", "failed", "remove"} {
		if _, ok := result[key]; !ok {
			t.Errorf("setup --json lacks legacy/new key %q: %s", key, out)
		}
	}
	if servers := result["config"].(map[string]any)["mcpServers"].(map[string]any); servers["golang-anything"] == nil {
		t.Errorf("setup --json config lacks the server entry")
	}

	out, err = captureSetupOutput(t, "--remove")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Removed golang-anything from Claude Code") {
		t.Errorf("remove output = %q", out)
	}
	raw, err := os.ReadFile(claudePath)
	if err != nil {
		t.Fatal(err)
	}
	var after map[string]any
	if err := json.Unmarshal(raw, &after); err != nil {
		t.Fatal(err)
	}
	servers = after["mcpServers"].(map[string]any)
	if _, ok := servers["golang-anything"]; ok {
		t.Errorf("remove left the server entry: %s", raw)
	}
	if _, err := os.Stat(filepath.Dir(skillPath)); !os.IsNotExist(err) {
		t.Errorf("remove left the skill directory (err=%v)", err)
	}
}

func TestSetupCLIHelpAndPositionalArguments(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", filepath.Join(home, "empty-path"))

	out, err := captureSetupOutput(t, "--help")
	if err != nil {
		t.Fatalf("setup --help: %v", err)
	}
	for _, want := range []string{"usage: golang-anything setup", "--agent AGENT", "--remove", "--dry-run", "--no-backup", "--json", "--print"} {
		if !strings.Contains(out, want) {
			t.Errorf("setup --help lacks %q:\n%s", want, out)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".claude.json")); !os.IsNotExist(err) {
		t.Fatalf("setup --help wrote a config (err=%v)", err)
	}
	// -h answered the same way, and an --agent value that looks like help is not help.
	if out, err := captureSetupOutput(t, "-h"); err != nil || !strings.Contains(out, "usage: golang-anything setup") {
		t.Errorf("setup -h = %q, err=%v", out, err)
	}

	_, err = captureSetupOutput(t, "extra")
	if err == nil || !strings.Contains(err.Error(), "setup takes no positional arguments") {
		t.Errorf("setup extra err = %v", err)
	}
}

func TestSetupCLIExplicitCodexAndNoBackup(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", filepath.Join(home, "empty-path"))
	codexPath := filepath.Join(home, ".codex", "config.toml")
	out, err := captureSetupOutput(t, "--agent", "codex")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Registered golang-anything with codex") {
		t.Errorf("explicit codex output = %q", out)
	}
	raw, err := os.ReadFile(codexPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "[mcp_servers.golang-anything]") || !strings.Contains(string(raw), `command = `) {
		t.Errorf("codex config = %s", raw)
	}
	if _, err := os.Stat(filepath.Join(home, ".codex", "skills", "golang-anything", "SKILL.md")); err != nil {
		t.Errorf("explicit codex setup did not install the skill: %v", err)
	}

	cursorPath := filepath.Join(home, ".cursor", "mcp.json")
	if err := os.MkdirAll(filepath.Dir(cursorPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cursorPath, []byte(`{"mcpServers":{"other":{"command":"x"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := captureSetupOutput(t, "--agent", "cursor", "--no-backup"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cursorPath + ".golang-anything.bak"); !os.IsNotExist(err) {
		t.Errorf("--no-backup still made a backup (err=%v)", err)
	}
	raw, err = os.ReadFile(cursorPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"golang-anything"`) || !strings.Contains(string(raw), `"other"`) {
		t.Errorf("cursor config after --no-backup = %s", raw)
	}
}
