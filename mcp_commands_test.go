package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/spec"
)

// The diagnostic MCP tools answer through the same CLI command the person runs. These calls
// exercise the command map rather than a second implementation in internal/mcp.
func TestMCPCommandsDelegateDiagnosticsAndWriterTools(t *testing.T) {
	commands := mcpCommands()
	for _, name := range []string{
		"cases", "coverage", "confidence", "next", "rules", "log", "report", "package", "mutate", "new", "explore",
		"bridge", "build", "go", "shadow", "selftest", "spec_check", "obligations_check", "obligations_fallbacks",
	} {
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

	out, err = commands["selftest"](map[string]any{})
	if err != nil {
		t.Fatalf("selftest: %v", err)
	}
	var selftest struct {
		Passed bool `json:"passed"`
		Checks []struct {
			Name string `json:"name"`
			OK   bool   `json:"ok"`
		} `json:"checks"`
	}
	if err := json.Unmarshal([]byte(out), &selftest); err != nil {
		t.Fatalf("selftest did not answer JSON: %v\n%s", err, out)
	}
	if !selftest.Passed || len(selftest.Checks) == 0 {
		t.Fatalf("selftest outcome = %+v", selftest)
	}

	appDir2 := t.TempDir()
	if err := os.MkdirAll(filepath.Join(appDir2, "spec", "cases"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir2, "go.mod"), []byte("module example.com/specdemo\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir2, "main.go"), []byte("package main\nimport \"fmt\"\nfunc main(){ fmt.Println(\"hello\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir2, "spec", "cases", "hello.json"), []byte(`{"name":"hello","args":[],"stdout":"hello\n"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if approved, err := spec.Approve(appDir2, nil); err != nil || !approved.OK {
		t.Fatalf("approve spec fixture: %+v, %v", approved, err)
	}
	out, err = commands["spec_check"](map[string]any{"dir": appDir2})
	if err != nil {
		t.Fatalf("spec_check: %v", err)
	}
	var checked struct {
		Done  bool `json:"done"`
		Check struct {
			OK bool `json:"ok"`
		} `json:"check"`
		Run *struct {
			OK     bool `json:"ok"`
			Cases  int  `json:"cases"`
			Passed int  `json:"passed"`
		} `json:"run"`
	}
	if err := json.Unmarshal([]byte(out), &checked); err != nil {
		t.Fatalf("spec_check did not answer JSON: %v\n%s", err, out)
	}
	if !checked.Done || !checked.Check.OK || checked.Run == nil || !checked.Run.OK || checked.Run.Cases != 1 || checked.Run.Passed != 1 {
		t.Fatalf("spec_check outcome = %+v", checked)
	}

	if _, err := commands["go"](map[string]any{"root": repo}); err == nil {
		t.Fatal("go without command or unit should be refused")
	}
}
