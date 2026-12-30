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
	if !options.KeepAll {
		t.Errorf("fuzz keep=all did not ask for every fresh case: %+v", options)
	}
	extra := fuzzOptions(map[string]any{
		"crate": "/c", "resolve_from": "/x/node_modules", "node_args": []any{"--import=tsx"},
		"explore_states": float64(20), "explore_depth": float64(4),
	})
	if extra.ResolveFrom != "/x/node_modules" || strings.Join(extra.NodeArgs, " ") != "--import=tsx" ||
		extra.ExploreStates != 20 || extra.ExploreDepth != 4 {
		t.Errorf("fuzz upstream options = %+v", extra)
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
		"pin_clock": true, "timeout": float64(9), "sandbox": true, "allow_dropped": float64(3),
	}, "/c", unit)
	if options.Inputs != "/tmp/cases.jsonl" || options.PinClock != true || options.Timeout != 9*time.Second || !options.Sandbox {
		t.Errorf("record options = %+v", options)
	}
	if options.AllowDropped != 3 {
		t.Errorf("record allow_dropped = %d, want 3", options.AllowDropped)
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

func TestUpstreamRequiredFields(t *testing.T) {
	// v6.3.0 required arrays for every tool shared with upstream. The path tools keep
	// their repo/root aliases (and rules/log default to the working folder), so they
	// deliberately require neither spelling; every other tool must match upstream.
	upstream := map[string][]string{
		"analyze":               {"root"},
		"bridge":                {"root", "unit"},
		"refresh":               {"crate"},
		"record":                {"crate"},
		"explore":               {"crate"},
		"build":                 {"crate"},
		"diff":                  {"crate"},
		"profile":               {"root"},
		"go":                    {"root", "command"},
		"enable":                {"crate"},
		"disable":               {"crate"},
		"report":                {"crate"},
		"bench":                 {"crate"},
		"fuzz":                  {"crate"},
		"shadow":                {"crate"},
		"map":                   {"repo"},
		"log":                   {"repo"},
		"coverage":              {"crate"},
		"confidence":            {"crate"},
		"next":                  {"crate"},
		"mutate":                {"crate"},
		"cases":                 {"crate"},
		"rules":                 {"root"},
		"package":               {"crate"},
		"gate":                  {"crate"},
		"selftest":              {},
		"app_record":            {"repo"},
		"app_replay":            {"repo"},
		"app_front_door":        {"repo"},
		"app_wire":              {"repo", "unit"},
		"result":                {"id"},
		"obligations":           {"repo"},
		"obligations_check":     {"repo"},
		"obligations_fallbacks": {"repo", "journals"},
		"app_lift":              {"repo"},
		"app_drift":             {"repo"},
		"new":                   {"dir"},
		"spec_check":            {"dir"},
	}
	relaxedPaths := map[string]bool{
		"analyze": true, "profile": true, "map": true, "log": true, "rules": true, "obligations": true,
	}
	for name, want := range upstream {
		spec, ok := toolNamed(name)
		if !ok {
			t.Errorf("missing upstream tool %q", name)
			continue
		}
		got := schemaRequired(spec.InputSchema)
		if relaxedPaths[name] {
			if len(got) != 0 {
				t.Errorf("%s requires %v; alias-tolerant path tools must require neither spelling", name, got)
			}
			continue
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s required = %v, upstream = %v", name, got, want)
		}
	}
}

func TestRecordOptionsForwardUpstreamFields(t *testing.T) {
	options := recordOptions(map[string]any{
		"crate": "/c", "module": "/x/index.mjs", "resolve_from": "/x/node_modules",
		"node_args": []any{"--import=tsx"}, "count": float64(12),
	}, "/c", analyze.Unit{})
	if options.Module != "/x/index.mjs" || options.ResolveFrom != "/x/node_modules" {
		t.Errorf("record module/resolve_from = %+v", options)
	}
	if strings.Join(options.NodeArgs, " ") != "--import=tsx" || options.Count != 12 {
		t.Errorf("record node_args/count = %+v", options)
	}
}

func TestRecordUnitFallsBackToTheManifest(t *testing.T) {
	crate := t.TempDir()
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"), []byte(`{"unit":"src/math.ts"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	unit, err := manifestUnitOf(crate)
	if err != nil || unit != "src/math.ts" {
		t.Errorf("manifestUnitOf = %q, %v", unit, err)
	}
	if _, err := manifestUnitOf(t.TempDir()); err == nil {
		t.Error("a crate without a manifest named a unit")
	}
}

func TestAnalyzeScopeOptionsReachThePlan(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", "testdata", "waves"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root); err != nil {
		t.Skip("fixture moved")
	}
	raw, err := json.Marshal(map[string]any{"repo": root, "lang": "not-a-language"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := callTool("analyze", raw, nil); err == nil || !strings.Contains(err.Error(), "invalid arguments:") {
		t.Errorf("unknown language accepted: %v", err)
	}
	all, err := callTool("analyze", json.RawMessage(`{"repo":`+mustQuoted(t, root)+`}`), nil)
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	scoped, err := callTool("analyze", json.RawMessage(`{"repo":`+mustQuoted(t, root)+`,"package":["definitely-not-a-package"]}`), nil)
	if err != nil {
		t.Fatalf("scoped analyze: %v", err)
	}
	var full, filtered map[string]any
	if err := json.Unmarshal([]byte(all), &full); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(scoped), &filtered); err != nil {
		t.Fatal(err)
	}
	fullUnits, _ := full["units"].([]any)
	filteredUnits, _ := filtered["units"].([]any)
	if len(fullUnits) == 0 || len(filteredUnits) != 0 {
		t.Errorf("package scope had no effect: all=%d scoped=%d", len(fullUnits), len(filteredUnits))
	}
}

func TestRefusedArgumentCombinationsAreInvalidArguments(t *testing.T) {
	cases := []struct {
		name string
		args string
	}{
		{"refresh", `{"crate":".","batch":[],"no_batch":["f"]}`},
		{"enable", `{"crate":".","partial":true,"force":true}`},
		{"enable", `{"crate":".","partial":true,"only":["f"]}`},
		{"record", `{"crate":".","device":"serial"}`},
		{"record", `{"crate":".","sandbox":true,"test_command":["true"]}`},
		{"record", `{"crate":".","count":0}`},
		{"diff", `{"crate":".","show":5}`},
		{"diff", `{"crate":".","write_known_failures":true,"prune_known_failures":true}`},
		{"diff", `{"crate":".","profile":"android","fn":["f"]}`},
		{"build", `{"crate":".","abi":["arm64-v8a"]}`},
		{"profile", `{"root":".","pprof":"profile.pb","command":["true"]}`},
		{"profile", `{"root":".","strip_prefix":"/app"}`},
		{"profile", `{"root":".","pprof":"-"}`},
		{"bench", `{"crate":".","batch_sizes":"1,2"}`},
		{"bench", `{"crate":".","batch_sweep":"f","explain":true}`},
		{"go", `{"root":".","command":["true"],"rounds":1}`},
		{"go", `{"root":".","command":["true"],"agent":"agent","rounds":0}`},
		{"fuzz", `{"crate":".","cases":0}`},
		{"report", `{"crate":".","min_ms":0}`},
	}
	for _, tt := range cases {
		if _, err := callTool(tt.name, json.RawMessage(tt.args), nil); err == nil {
			t.Errorf("%s %s accepted", tt.name, tt.args)
			continue
		} else {
			result := failedToolResult(err.Error(), map[string]any{})
			structured := result["structuredContent"].(map[string]any)
			if structured["code"] != "invalid_arguments" || structured["retryable"] != false {
				t.Errorf("%s %s classified as %+v", tt.name, tt.args, structured)
			}
		}
	}
}

func TestProfilePprofNeedsNoCommand(t *testing.T) {
	root := t.TempDir()
	profile := filepath.Join(root, "profile.pb")
	if err := os.WriteFile(profile, []byte("not a pprof profile"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The pprof option reaches profile.Import: an unreadable profile is refused there,
	// not by the old "profile needs repo and command" check.
	raw, err := json.Marshal(map[string]any{"root": root, "pprof": profile})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := callTool("profile", raw, nil); err == nil {
		t.Error("bad pprof profile accepted")
	} else if strings.Contains(err.Error(), "needs `repo` or `root` and `command`") {
		t.Errorf("pprof still required a command: %v", err)
	}
}
