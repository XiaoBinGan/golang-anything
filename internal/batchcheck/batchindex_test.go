package batchcheck

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testGoMod = "module example.com/port\n\ngo 1.24\n"

func writeBatchCrate(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func batchManifest(batches string) string {
	return `{
  "schema": "golang-anything/port@1",
  "crate": "example.com/port",
  "exports": [
    {"name": "sum", "params": ["number"]},
    {"name": "count", "params": ["number"]},
    {"name": "pair", "params": ["number", "number"]}
  ],
  "batches": [` + batches + `]
}`
}

func TestPrepareSkipsCratesWithoutDeclaredBatches(t *testing.T) {
	dir := writeBatchCrate(t, map[string]string{
		"golang-anything.json": `{"exports":[{"name":"sum"}],"batches":[]}`,
		"go.mod":               testGoMod,
		"port.go":              "package port\n\nfunc sum(items []any) []any { return items }\n",
	})
	if plans, err := Prepare(dir); err != nil || len(plans) != 0 {
		t.Fatalf("Prepare without batches = %#v, %v; want nil, nil", plans, err)
	}
	if results, err := Run(dir, 1e-9); err != nil || len(results) != 0 {
		t.Fatalf("Run without batches = %#v, %v; want nil, nil", results, err)
	}
	if _, err := os.Stat(filepath.Join(dir, GeneratedDir)); !os.IsNotExist(err) {
		t.Fatalf("a crate without batches got a generated directory: %v", err)
	}
}

func TestPrepareSkipsOrdinaryBridgeBatchesWithoutAnIndexType(t *testing.T) {
	dir := writeBatchCrate(t, map[string]string{
		"golang-anything.json": batchManifest(`{"function":"sum","param":"items"}`),
		"port.go":              "package port\n\nfunc sum(items []any) []any { return items }\n",
		"cases.jsonl":          `{"fn":"sum","args":[[1,2]],"ok":[1,2]}` + "\n",
	})
	if plans, err := Prepare(dir); err != nil || len(plans) != 0 {
		t.Fatalf("Prepare for a bridge-only batch = %#v, %v; want nil, nil", plans, err)
	}
	if results, err := Run(dir, 1e-9); err != nil || len(results) != 0 {
		t.Fatalf("Run for a bridge-only batch = %#v, %v; want nil, nil", results, err)
	}
}

func TestPrepareValidatesCustomIndexShape(t *testing.T) {
	port := `package port

func sum(items []any) []any { return items }
func pair(a, b int) int { return a + b }
`
	tests := []struct {
		name     string
		manifest string
		files    map[string]string
		want     string
	}{
		{
			name:     "missing Run",
			manifest: batchManifest(`{"function":"sum","param":"items"}`),
			files: map[string]string{
				"port.go": port + "\ntype SumIndex struct{}\n",
			},
			want: "define Run([]any) []any",
		},
		{
			name:     "wrong Run result",
			manifest: batchManifest(`{"function":"sum","param":"items"}`),
			files: map[string]string{
				"port.go": port + "\ntype SumIndex struct{}\nfunc (SumIndex) Run(items []any) any { return nil }\n",
			},
			want: "Run must return []any",
		},
		{
			name:     "unknown export",
			manifest: batchManifest(`{"function":"missing","param":"items"}`),
			files: map[string]string{
				"port.go": port + "\ntype MissingIndex struct{}\nfunc (MissingIndex) Run(items []any) []any { return items }\n",
			},
			want: "no export named missing",
		},
		{
			name:     "two parameter function",
			manifest: batchManifest(`{"function":"pair","param":"a"}`),
			files: map[string]string{
				"port.go": port + "\ntype PairIndex struct{}\nfunc (PairIndex) Run(items []any) []any { return items }\n",
			},
			want: "function has 2 parameters",
		},
		{
			name:     "duplicate declaration",
			manifest: batchManifest(`{"function":"sum","param":"items"},{"function":"sum","param":"other"}`),
			files: map[string]string{
				"port.go": port + "\ntype SumIndex struct{}\nfunc (SumIndex) Run(items []any) []any { return items }\n",
			},
			want: "repeats the parameter",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{
				"golang-anything.json": tt.manifest,
				"go.mod":               testGoMod,
				"cases.jsonl":          `{"fn":"sum","args":[1],"ok":1}` + "\n",
			}
			for name, body := range tt.files {
				files[name] = body
			}
			dir := writeBatchCrate(t, files)
			_, err := Prepare(dir)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Prepare error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestPrepareCollectsSupportedCasesAndOmissions(t *testing.T) {
	dir := writeBatchCrate(t, map[string]string{
		"golang-anything.json": batchManifest(`{"function":"sum","param":"items"}`),
		"go.mod":               testGoMod,
		"port.go": `package port

func sum(items []any) []any { return items }

type SumIndex struct{}

func (SumIndex) Run(items []any) []any { return items }
`,
		"cases.jsonl": strings.Join([]string{
			`{"fn":"sum","args":[1],"ok":1}`,
			`{"fn":"sum","args":[2],"error":"boom"}`,
			`{"fn":"sum","args":[{"$number":"-0"}],"ok":0}`,
			`{"fn":"sum","args":[1,2],"ok":3}`,
			`{"fn":"count","args":[1],"ok":1}`,
		}, "\n") + "\n",
		"known-diffs.jsonl": `{"fn":"sum","args":[1],"actual":2,"reason":"accepted elsewhere"}` + "\n",
	})
	plans, err := Prepare(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(plans) != 1 {
		t.Fatalf("plans = %#v, want one", plans)
	}
	plan := plans[0]
	if plan.Index != "SumIndex" || plan.ReportFile != "0_sum.json" || plan.Recorded != 4 || plan.LeftOut != 3 || len(plan.Cases) != 1 {
		t.Fatalf("plan = %#v", plan)
	}
	if plan.LeftOutWhy["cases whose recorded call raised"] != 1 ||
		plan.LeftOutWhy["recorded values with special markers"] != 1 ||
		plan.LeftOutWhy["cases whose arguments are not a single positional value"] != 1 {
		t.Fatalf("left_out_why = %#v", plan.LeftOutWhy)
	}
	if len(plan.Permissions) != 1 || plan.Permissions[0] != 0 {
		t.Fatalf("permissions = %v, want [0]", plan.Permissions)
	}
	if string(plan.Cases[0].Arg) != "1" || string(plan.Cases[0].Expected) != "1" {
		t.Fatalf("case = %#v", plan.Cases[0])
	}
}

func TestRunChecksCustomIndexesAgainstRecording(t *testing.T) {
	dir := writeBatchCrate(t, map[string]string{
		"golang-anything.json": batchManifest(`{"function":"sum","param":"items"},{"function":"count","param":"items"}`),
		"go.mod":               testGoMod,
		"port.go": `package port

func sum(items []any) []any { return items }
func count(items []any) []any { return items }

type SumIndex struct{}

func (SumIndex) Run(items []any) []any {
	out := make([]any, len(items))
	for i, item := range items {
		if n, ok := item.(float64); ok {
			out[i] = n * 2
		}
	}
	return out
}

type CountIndex struct{}

func (*CountIndex) Run(items []any) []any { return items }
`,
		"cases.jsonl": strings.Join([]string{
			`{"fn":"sum","args":[1],"ok":2}`,
			`{"fn":"sum","args":[2.5],"ok":5}`,
			`{"fn":"sum","args":[3],"ok":6}`,
			`{"fn":"sum","args":[4],"ok":8}`,
			`{"fn":"sum","args":[5],"ok":10}`,
			`{"fn":"sum","args":[6],"ok":12}`,
			`{"fn":"sum","args":[7],"ok":14}`,
			`{"fn":"sum","args":[8],"ok":16}`,
			`{"fn":"sum","args":[9],"ok":18}`,
			`{"fn":"sum","args":[10],"ok":20}`,
			`{"fn":"sum","args":[11],"error":"boom"}`,
			`{"fn":"count","args":[3],"ok":6}`,
			`{"fn":"count","args":[4],"ok":8}`,
		}, "\n") + "\n",
	})
	results, err := Run(dir, 1e-9)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("results = %#v, want two", results)
	}
	sum, count := results[0], results[1]
	if sum.Index != "SumIndex" || !sum.OK() || sum.Cases != 10 || sum.Passed != 10 || sum.Failed != 0 || sum.LeftOut != 1 {
		if sum.Error != nil {
			t.Fatalf("sum result = %#v error=%s", sum, *sum.Error)
		}
		t.Fatalf("sum result = %#v", sum)
	}
	if count.Index != "CountIndex" || count.OK() || count.Cases != 2 || count.Failed != 2 || count.MismatchesTotal != 2 || len(count.Mismatches) != 2 {
		t.Fatalf("count result = %#v", count)
	}
	if _, err := os.Stat(filepath.Join(dir, GeneratedDir)); !os.IsNotExist(err) {
		t.Fatalf("generated batch index test survived Run: %v", err)
	}
}

func TestRunHonorsTolerance(t *testing.T) {
	dir := writeBatchCrate(t, map[string]string{
		"golang-anything.json": batchManifest(`{"function":"sum","param":"items"}`),
		"go.mod":               testGoMod,
		"port.go": `package port

func sum(items []any) []any { return items }

type SumIndex struct{}

func (SumIndex) Run(items []any) []any {
	out := make([]any, len(items))
	for i, item := range items {
		if n, ok := item.(float64); ok {
			out[i] = n + 1e-7
		}
	}
	return out
}
`,
		"cases.jsonl": `{"fn":"sum","args":[1],"ok":1}` + "\n",
	})
	strict, err := Run(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(strict) != 1 || strict[0].OK() || strict[0].Failed != 1 {
		t.Fatalf("strict tolerance result = %#v", strict)
	}
	lenient, err := Run(dir, 1e-6)
	if err != nil {
		t.Fatal(err)
	}
	if len(lenient) != 1 || !lenient[0].OK() || lenient[0].Passed != 1 {
		t.Fatalf("lenient tolerance result = %#v", lenient)
	}
}

func TestPanickingIndexBecomesAnIndexError(t *testing.T) {
	dir := writeBatchCrate(t, map[string]string{
		"golang-anything.json": batchManifest(`{"function":"sum","param":"items"}`),
		"go.mod":               testGoMod,
		"port.go": `package port

func sum(items []any) []any { return items }

type SumIndex struct{}

func (SumIndex) Run(items []any) []any { panic("index exploded") }
`,
		"cases.jsonl": `{"fn":"sum","args":[1],"ok":2}` + "\n" + `{"fn":"sum","args":[2],"ok":4}` + "\n",
	})
	results, err := Run(dir, 1e-9)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].OK() || results[0].Error == nil || !strings.Contains(*results[0].Error, "index exploded") {
		t.Fatalf("panic result = %#v", results)
	}
	if results[0].NotDecoded != 2 || results[0].Cases != 0 {
		t.Fatalf("panic counts = %#v", results[0])
	}
}

func TestSyncRefusesToOverwriteANonGeneratedFile(t *testing.T) {
	dir := writeBatchCrate(t, map[string]string{
		"golang-anything.json": batchManifest(`{"function":"sum","param":"items"}`),
		"go.mod":               testGoMod,
		"port.go": `package port

func sum(items []any) []any { return items }

type SumIndex struct{}

func (SumIndex) Run(items []any) []any { return items }
`,
		"cases.jsonl": `{"fn":"sum","args":[1],"ok":1}` + "\n",
	})
	path := filepath.Join(dir, GeneratedDir, GeneratedFile)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	const mine = "package batchindex_test\n"
	if err := os.WriteFile(path, []byte(mine), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Sync(dir); err == nil || !strings.Contains(err.Error(), "was not generated") {
		t.Fatalf("Sync error = %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != mine {
		t.Fatalf("non-generated file changed: %q, %v", raw, err)
	}
}

func TestSyncWritesToolOwnedTestAndRemovesItWhenCustomIndexesVanish(t *testing.T) {
	dir := writeBatchCrate(t, map[string]string{
		"golang-anything.json": batchManifest(`{"function":"sum","param":"items"}`),
		"go.mod":               testGoMod,
		"port.go": `package port

func sum(items []any) []any { return items }

type SumIndex struct{}

func (SumIndex) Run(items []any) []any { return items }
`,
		"cases.jsonl": `{"fn":"sum","args":[1],"ok":1}` + "\n",
	})
	plans, err := Sync(dir)
	if err != nil || len(plans) != 1 {
		t.Fatalf("Sync = %#v, %v", plans, err)
	}
	path := filepath.Join(dir, GeneratedDir, GeneratedFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(raw), GeneratedHeader) || !strings.Contains(string(raw), "target \"example.com/port\"") {
		t.Fatalf("generated source lacks header or module import:\n%s", raw)
	}
	if err := os.WriteFile(filepath.Join(dir, "port.go"), []byte("package port\n\nfunc sum(items []any) []any { return items }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if plans, err := Sync(dir); err != nil || len(plans) != 0 {
		t.Fatalf("Sync after removing index = %#v, %v", plans, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("stale generated test survived: %v", err)
	}
}

func TestRunOrReportKeepsPlanningErrorsVisible(t *testing.T) {
	dir := writeBatchCrate(t, map[string]string{
		"golang-anything.json": batchManifest(`{"function":"sum","param":"items"}`),
		"go.mod":               testGoMod,
		"port.go":              "package port\n\nfunc sum(items []any) []any { return items }\n\ntype SumIndex struct{}\n",
	})
	results := RunOrReport(dir, 1e-9)
	if len(results) != 1 || results[0].OK() || results[0].Error == nil || !strings.Contains(*results[0].Error, "define Run") {
		t.Fatalf("RunOrReport = %#v", results)
	}
}

func TestGeneratedReportsMatchBatchDiffJSON(t *testing.T) {
	raw := []byte(`{"function":"sum","index":"SumIndex","groups":1,"cases":1,"passed":1,"failed":0,"left_out":1,"left_out_why":{"boom":1}}`)
	var report BatchDiff
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	if !report.OK() || report.Cases != 1 || report.LeftOut != 1 {
		t.Fatalf("report = %#v", report)
	}
}
