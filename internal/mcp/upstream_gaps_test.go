//go:build cgo

package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/app"
)

func TestUpstreamInputSchemasAreAdvertised(t *testing.T) {
	want := map[string][]string{
		"analyze":     {"lang", "package", "include", "exclude"},
		"refresh":     {"batch", "no_batch"},
		"record":      {"inputs", "test_command", "pin_clock", "sandbox", "explore_states", "explore_depth", "node_args"},
		"explore":     {"class", "depth", "resolve_from", "sandbox", "node_args"},
		"diff":        {"profile", "device", "float_tolerance", "allow_large_tolerance", "redact", "fn", "group", "all"},
		"profile":     {"lang", "pprof", "strip_prefix"},
		"enable":      {"only", "partial", "force"},
		"report":      {"node_args", "resolve_from"},
		"bench":       {"min_ms", "explain", "counts", "instructions", "batch_sweep", "batch_sizes", "baseline"},
		"fuzz":        {"cases", "time", "generator", "journal", "sandbox", "explore_states", "node_args"},
		"map":         {"crates"},
		"confidence":  {"intervals"},
		"next":        {"intervals"},
		"package":     {"fallback", "bin"},
		"gate":        {"history", "held_out_cases", "held_out_seed", "accept_known_diffs", "accept_dropped", "accept_missing_baseline"},
		"obligations": {"lang", "evidence"},
	}
	for name, fields := range want {
		spec, ok := toolNamed(name)
		if !ok {
			t.Errorf("missing tool %q", name)
			continue
		}
		properties, _ := spec.InputSchema["properties"].(map[string]any)
		for _, field := range fields {
			if properties[field] == nil {
				t.Errorf("%s input schema is missing upstream property %q", name, field)
			}
		}
	}
	// The fuzz keep option must accept the old boolean as well as upstream's enum.
	fuzz, _ := toolNamed("fuzz")
	if err := validateToolArguments("fuzz", map[string]any{"crate": "/c", "keep": true}, fuzz); err != nil {
		t.Errorf("boolean fuzz.keep rejected: %v", err)
	}
	for _, value := range []string{"mismatches", "all"} {
		if err := validateToolArguments("fuzz", map[string]any{"crate": "/c", "keep": value}, fuzz); err != nil {
			t.Errorf("fuzz.keep %q rejected: %v", value, err)
		}
	}
	if err := validateToolArguments("fuzz", map[string]any{"crate": "/c", "keep": 3}, fuzz); err == nil {
		t.Error("numeric fuzz.keep accepted")
	}
}

func TestFuzzOptionsUseUpstreamNames(t *testing.T) {
	options := fuzzOptions(map[string]any{
		"crate": "/c", "cases": float64(12), "seed": float64(7), "keep": "all",
		"time": float64(1.5), "generator": "mygen --flag", "journal": "/tmp/j.jsonl", "sandbox": true,
	})
	if options.Count != 12 || options.Seed != 7 || !options.Keep || !options.Sandbox {
		t.Errorf("fuzz options = %+v", options)
	}
	if options.TimeBudget != 1500*time.Millisecond || options.Journal != "/tmp/j.jsonl" {
		t.Errorf("fuzz time/journal = %+v", options)
	}
	if strings.Join(options.Generator, " ") != "mygen --flag" {
		t.Errorf("fuzz generator = %v", options.Generator)
	}
	// The old boolean and count keep working.
	legacy := fuzzOptions(map[string]any{"crate": "/c", "count": float64(4), "keep": true})
	if legacy.Count != 4 || !legacy.Keep {
		t.Errorf("legacy fuzz options = %+v", legacy)
	}
	off := fuzzOptions(map[string]any{"crate": "/c", "keep": false})
	if off.Keep {
		t.Errorf("boolean false must not turn keeping on: %+v", off)
	}
}

func TestRecordOptionsWireTheSupportedRecorderFields(t *testing.T) {
	unit := analyze.Unit{ID: "src/math.ts"}
	options := recordOptions(map[string]any{
		"crate": "/c", "inputs": "/tmp/cases.jsonl", "test_command": []any{"pytest", "-q"},
		"pin_clock": true, "timeout": float64(9), "sandbox": true,
	}, "/c", unit)
	if options.Inputs != "/tmp/cases.jsonl" || options.PinClock != true || options.Timeout != 9*time.Second || !options.Sandbox {
		t.Errorf("record options = %+v", options)
	}
	if strings.Join(options.TestCommand, " ") != "pytest -q" || options.CrateDir != "/c" || options.Unit.ID != "src/math.ts" {
		t.Errorf("record command/crate = %+v", options)
	}
}

func TestDiffFloatToleranceValidation(t *testing.T) {
	if got, err := floatTolerance(map[string]any{"float_tolerance": float64(1e-9)}); err != nil || got != 1e-9 {
		t.Errorf("small tolerance = %v, %v", got, err)
	}
	if _, err := floatTolerance(map[string]any{"float_tolerance": float64(1e-3)}); err == nil {
		t.Error("large tolerance without allow_large_tolerance accepted")
	}
	if got, err := floatTolerance(map[string]any{"float_tolerance": float64(1e-3), "allow_large_tolerance": true}); err != nil || got != 1e-3 {
		t.Errorf("allowed large tolerance = %v, %v", got, err)
	}
	if _, err := floatTolerance(map[string]any{"float_tolerance": float64(-1)}); err == nil {
		t.Error("negative tolerance accepted")
	}
}

func TestStructuredVerdictsMatchUpstreamShape(t *testing.T) {
	fail := []struct {
		name  string
		value map[string]any
	}{
		{"mutate", map[string]any{"passed": false}},
		{"diff", map[string]any{"failed": float64(1), "passed": true}},
		{"diff", map[string]any{"failed": float64(0), "recording": map[string]any{"problems": []any{"edited cases"}}}},
		{"diff", map[string]any{"failed": float64(0), "batches": []any{map[string]any{"rank_failed": float64(1)}}}},
		{"diff", map[string]any{"failed": float64(0), "batches": []any{map[string]any{"error": "compile failed"}}}},
		{"fuzz", map[string]any{"failed": float64(2)}},
		{"selftest", map[string]any{"passed": false}},
		{"app_front_door", map[string]any{"replay": map[string]any{"failures": []any{"a"}}}},
		{"app_wire", map[string]any{"replay": map[string]any{"failures": []any{"a"}}}},
	}
	for _, tt := range fail {
		result := toolResult(tt.name, mustJSON(t, tt.value))
		if result["isError"] != true {
			t.Errorf("%s %v: isError not true: %+v", tt.name, tt.value, result)
		}
		structured := result["structuredContent"].(map[string]any)
		if structured["verdict"] != "fail" || structured["ok"] != false {
			t.Errorf("%s %v: verdict = %v/%v", tt.name, tt.value, structured["verdict"], structured["ok"])
		}
	}
	clean := []struct {
		name  string
		value map[string]any
	}{
		{"mutate", map[string]any{"passed": true}},
		{"diff", map[string]any{"failed": float64(0), "recording": map[string]any{"problems": []any{}}}},
		{"fuzz", map[string]any{"failed": float64(0)}},
		{"app_front_door", map[string]any{"replay": nil}},
		{"app_wire", map[string]any{"replay": nil}},
		{"app_replay", map[string]any{"failures": []any{}}},
		{"go", map[string]any{"stage": "passed"}},
	}
	for _, tt := range clean {
		result := toolResult(tt.name, mustJSON(t, tt.value))
		if result["isError"] != false {
			t.Errorf("%s %v: isError not false: %+v", tt.name, tt.value, result)
		}
		structured := result["structuredContent"].(map[string]any)
		if structured["verdict"] != "pass" || structured["ok"] != true {
			t.Errorf("%s %v: verdict = %v/%v", tt.name, tt.value, structured["verdict"], structured["ok"])
		}
	}
	// A gate history result is not a verdict.
	history := toolResult("gate", mustJSON(t, map[string]any{"schema": "rust-anything/gate-history@1", "runs": []any{}}))
	structured := history["structuredContent"].(map[string]any)
	if _, present := structured["verdict"]; present {
		t.Errorf("gate history gained a verdict: %+v", structured)
	}
	// A waiting go call is pending, not a pass.
	pending := toolResult("go", mustJSON(t, map[string]any{"stage": "waiting_for_port"}))
	if pending["structuredContent"].(map[string]any)["verdict"] != "pending" {
		t.Errorf("waiting go verdict = %+v", pending["structuredContent"])
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestBridgeToolHonoursNameKeepAndFileUnit(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	source := "export function twice(x: number): number { return x * 2 }\nexport function other(x: number): number { return x + 1 }\n"
	if err := os.WriteFile(filepath.Join(root, "src", "math.ts"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	text, err := bridgeTool(map[string]any{"root": root, "unit": "src/math.ts", "name": "custom", "keep": []any{"other: stays in TS"}})
	if err != nil {
		t.Fatalf("bridgeTool: %v", err)
	}
	var out struct {
		Crate   string   `json:"crate"`
		Exports []string `json:"exports"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("bridge result: %v\n%s", err, text)
	}
	if out.Crate != "example.com/custom" {
		t.Errorf("crate = %q, want example.com/custom", out.Crate)
	}
	if strings.Join(out.Exports, ",") != "twice" {
		t.Errorf("exports = %v, want only twice", out.Exports)
	}
}

func TestShadowToolHonoursOut(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "math.ts"), []byte("export function twice(x: number): number { return x * 2 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	crate := filepath.Join(root, "go-ports", "math-go")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "index.cjs"), []byte("module.exports = {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := `{"unit":"src/math.ts","exports":[{"name":"twice","blocked":""}]}`
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "custom-shadow.cjs")
	text, err := shadowTool(map[string]any{"crate": crate, "out": out})
	if err != nil {
		t.Fatalf("shadowTool: %v", err)
	}
	var result struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		t.Fatal(err)
	}
	if result.Path != out {
		t.Errorf("shadow path = %q, want %q", result.Path, out)
	}
	if _, err := os.Stat(out); err != nil {
		t.Errorf("shadow not written at out: %v", err)
	}
}

func TestSelftestOnlyFiltersChecks(t *testing.T) {
	text, err := selftestTool(map[string]any{"only": []any{"cases minimize exact duplicate"}})
	if err != nil {
		t.Fatalf("selftestTool: %v", err)
	}
	var out struct {
		Passed  bool             `json:"passed"`
		Results []map[string]any `json:"results"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Results) != 1 || out.Results[0]["name"] != "cases minimize exact duplicate" {
		t.Errorf("filtered selftest = %+v", out)
	}
	if _, err := selftestTool(map[string]any{"only": []any{"no such check"}}); err == nil {
		t.Error("unknown selftest id accepted")
	}
}

func TestAppRecordSavesUpstreamSettings(t *testing.T) {
	repo := t.TempDir()
	text, err := appRecordTool(map[string]any{
		"repo": repo, "run": []any{"echo", "hello"}, "name": "myapp",
		"normalize": []any{"timestamps"}, "stderr": "status-only", "error_bodies": "exact",
		"args": []any{"--flag"},
	})
	if err != nil {
		t.Fatalf("appRecordTool: %v", err)
	}
	if !strings.Contains(text, `"cases"`) {
		t.Errorf("app_record result is not JSON: %s", text)
	}
	config, err := app.LoadConfig(repo)
	if err != nil || config == nil {
		t.Fatalf("saved config = %v, %v", config, err)
	}
	if config.Name != "myapp" || config.Stderr != "status-only" || config.ErrorBodies != "exact" {
		t.Errorf("saved config = %+v", config)
	}
	if strings.Join(config.Normalize, ",") != "timestamps" {
		t.Errorf("saved normalize = %v", config.Normalize)
	}
	meta, err := os.ReadFile(filepath.Join(app.CasesDir(repo), "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(meta), "--flag") {
		t.Errorf("app_record args not passed to every run: %s", meta)
	}
}

func TestAppFrontDoorRejectsBadCommands(t *testing.T) {
	repo := t.TempDir()
	for _, args := range []map[string]any{
		{"repo": repo, "commands": []any{"add now"}},
		{"repo": repo, "commands": []any{""}},
		{"repo": repo, "library": true, "commands": []any{"add"}},
	} {
		if _, err := appFrontDoorTool(args); err == nil || !strings.Contains(err.Error(), "`commands`") {
			t.Errorf("app_front_door %v accepted: %v", args, err)
		}
	}
}

func TestObligationsToolWiresLangAndEvidence(t *testing.T) {
	repo := t.TempDir()
	source := "export function twice(x: number): number { return x * 2 }\n"
	if err := os.WriteFile(filepath.Join(repo, "math.ts"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	text, err := callTool("obligations", json.RawMessage(`{"repo":`+mustQuoted(t, repo)+`,"lang":"ts","evidence":true,"detail":"complete"}`), nil)
	if err != nil {
		t.Fatalf("obligations evidence: %v\ntext: %s", err, text)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("obligations evidence is not JSON: %v\n%s", err, text)
	}
	if out["schema"] != "rust-anything/evidence@1" {
		t.Errorf("evidence schema = %v\n%s", out["schema"], text)
	}
}

func mustQuoted(t *testing.T, value string) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
