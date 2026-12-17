package record

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
)

func TestLuaRecorderRunsGlobalAndLocalFunctions(t *testing.T) {
	if _, err := exec.LookPath("luajit"); err != nil {
		t.Skip("luajit is not installed")
	}
	dir := t.TempDir()
	unit := filepath.Join(dir, "text.lua")
	if err := os.WriteFile(unit, []byte("local function add(a, b)\n  return a + b\nend\nfunction greet(name)\n  return 'hi ' .. name\nend\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out.jsonl")
	plan := map[string]planEntry{
		"add":   {Types: []string{"any", "any"}},
		"greet": {Types: []string{"any"}},
	}
	script := filepath.Join(dir, "record.lua")
	if err := os.WriteFile(script, []byte(luaRecorder(plan, unit, nil, []inputCall{{Fn: "greet", Args: []any{"Ada"}}})), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("luajit", script, out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("luajit: %v\n%s", err, b)
	}
	list, err := cases.Read(out)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	ok := map[string]int{}
	for _, c := range list {
		seen[c.Fn]++
		if c.Err == "" {
			ok[c.Fn]++
		}
	}
	if seen["add"] == 0 || seen["greet"] == 0 || ok["add"] == 0 || ok["greet"] == 0 {
		t.Fatalf("recorded seen=%v ok=%v, want add and greet with successes", seen, ok)
	}
	raw, _ := os.ReadFile(out)
	if !strings.Contains(string(raw), "hi Ada") {
		t.Errorf("input call was not recorded: %s", raw)
	}
}
