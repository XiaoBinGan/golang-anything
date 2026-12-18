package record

import (
	"encoding/json"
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

func TestLuaAnswersSourceRunsSuppliedCalls(t *testing.T) {
	if _, err := exec.LookPath("luajit"); err != nil {
		t.Skip("luajit is not installed")
	}
	dir := t.TempDir()
	unit := filepath.Join(dir, "text.lua")
	if err := os.WriteFile(unit, []byte("local function twice(n) return n * 2 end\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "answers.jsonl")
	script := filepath.Join(dir, "answers.lua")
	src := LuaAnswersSource(unit, []LuaCall{{Fn: "twice", Args: []any{float64(21)}, Types: []string{"any"}}})
	if err := os.WriteFile(script, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, err := exec.Command("luajit", script, out).CombinedOutput(); err != nil {
		t.Fatalf("luajit: %v\n%s", err, b)
	}
	list, err := cases.Read(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Fn != "twice" || list[0].Err != "" {
		t.Fatalf("answers = %+v", list)
	}
}

func TestLuaBenchSourceTimesRecordedCalls(t *testing.T) {
	if _, err := exec.LookPath("luajit"); err != nil {
		t.Skip("luajit is not installed")
	}
	dir := t.TempDir()
	unit := filepath.Join(dir, "text.lua")
	if err := os.WriteFile(unit, []byte("local function twice(n) return n * 2 end\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "rows.json")
	script := filepath.Join(dir, "bench.lua")
	list := []cases.Case{{Fn: "twice", Args: []any{float64(2)}}, {Fn: "twice", Args: []any{float64(3)}}}
	if err := os.WriteFile(script, []byte(LuaBenchSource(unit, list, 5, 2)), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, err := exec.Command("luajit", script, out).CombinedOutput(); err != nil {
		t.Fatalf("luajit: %v\n%s", err, b)
	}
	var rows []struct {
		Name  string  `json:"name"`
		Cases int     `json:"cases"`
		NS    float64 `json:"ns"`
	}
	raw, _ := os.ReadFile(out)
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatalf("rows JSON: %v: %s", err, raw)
	}
	if len(rows) != 1 || rows[0].Name != "twice" || rows[0].Cases != 2 || rows[0].NS <= 0 {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestLuaRecorderWritesLineCoverage(t *testing.T) {
	if _, err := exec.LookPath("luajit"); err != nil {
		t.Skip("luajit is not installed")
	}
	dir := t.TempDir()
	unit := filepath.Join(dir, "text.lua")
	if err := os.WriteFile(unit, []byte("local function twice(n)\n  return n * 2\nend\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out.jsonl")
	cov := filepath.Join(dir, "lines.json")
	script := filepath.Join(dir, "record.lua")
	plan := map[string]planEntry{"twice": {Types: []string{"any"}}}
	if err := os.WriteFile(script, []byte(luaRecorder(plan, unit, nil)), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, err := exec.Command("luajit", script, out, cov).CombinedOutput(); err != nil {
		t.Fatalf("luajit: %v\n%s", err, b)
	}
	raw, err := os.ReadFile(cov)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"lines":`) || !strings.Contains(string(raw), "2") {
		t.Fatalf("coverage = %s", raw)
	}
}
