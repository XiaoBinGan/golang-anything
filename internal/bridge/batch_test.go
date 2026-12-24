package bridge

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseBatch(t *testing.T) {
	for _, tc := range []struct {
		spec string
		want Batch
		ok   bool
	}{
		{"fuzzyScore:text", Batch{Function: "fuzzyScore", Param: "text"}, true},
		{"  fuzzyScore : text  ", Batch{Function: "fuzzyScore", Param: "text"}, true},
		{"fuzzyScore:text:tail", Batch{Function: "fuzzyScore", Param: "text:tail"}, true},
		{"fuzzyScore", Batch{}, false},
		{":text", Batch{}, false},
		{"fuzzyScore:", Batch{}, false},
		{"  :  ", Batch{}, false},
		{"", Batch{}, false},
	} {
		got, ok := ParseBatch(tc.spec)
		if got != tc.want || ok != tc.ok {
			t.Errorf("ParseBatch(%q) = (%+v, %v), want (%+v, %v)", tc.spec, got, ok, tc.want, tc.ok)
		}
	}
}

func TestBatchClassName(t *testing.T) {
	for spec, want := range map[string]string{
		"fuzzyScore":      "FuzzyScoreBatch",
		"dollar$score":    "DollarScoreBatch",
		"9lives":          "_9livesBatch",
		"":                "FnBatch",
		"already_Batch":   "AlreadyBatchBatch",
		"space separated": "SpaceSeparatedBatch",
	} {
		if got := BatchClassName(spec); got != want {
			t.Errorf("BatchClassName(%q) = %q, want %q", spec, got, want)
		}
	}
}

func TestPlanBatchesRoutesScalarResults(t *testing.T) {
	functions := []BatchFunction{
		{Name: "score", Params: []BatchParam{{Name: "text", Type: "string"}}, Returns: "float64"},
		{Name: "count", Params: []BatchParam{{Name: "text", Type: "string"}}, Returns: "int"},
		{Name: "normalize", Params: []BatchParam{{Name: "text", Type: "string"}}, Returns: "string"},
		{Name: "contains", Params: []BatchParam{{Name: "text", Type: "string"}}, Returns: "bool"},
	}
	plans, err := PlanBatches([]string{"score:text", " count : text ", "normalize:text", "contains:text"}, functions)
	if err != nil {
		t.Fatalf("PlanBatches: %v", err)
	}
	if len(plans) != 4 {
		t.Fatalf("got %d plans, want 4", len(plans))
	}
	for i, want := range []BatchPlan{
		{Function: "score", Param: 0, ParamName: "text", ParamType: "string", Result: "float64", Class: "ScoreBatch", Numbers: true},
		{Function: "count", Param: 0, ParamName: "text", ParamType: "string", Result: "int", Class: "CountBatch", Numbers: true},
		{Function: "normalize", Param: 0, ParamName: "text", ParamType: "string", Result: "string", Class: "NormalizeBatch"},
		{Function: "contains", Param: 0, ParamName: "text", ParamType: "string", Result: "bool", Class: "ContainsBatch"},
	} {
		if plans[i] != want {
			t.Errorf("plan %d = %+v, want %+v", i, plans[i], want)
		}
	}
	if plans, err := PlanBatches(nil, functions); err != nil || len(plans) != 0 {
		t.Errorf("empty batch list = (%v, %v), want no plans and no error", plans, err)
	}
}

func TestPlanBatchesRefusesUnsupportedShapes(t *testing.T) {
	base := BatchFunction{Name: "work", Params: []BatchParam{{Name: "text", Type: "string"}}, Returns: "string"}
	with := func(change func(*BatchFunction)) []BatchFunction {
		f := base
		f.Params = append([]BatchParam(nil), base.Params...)
		change(&f)
		return []BatchFunction{f}
	}
	for _, tc := range []struct {
		name string
		fns  []BatchFunction
		spec string
		want string
	}{
		{
			name: "unknown function",
			fns:  with(func(*BatchFunction) {}),
			spec: "missing:text",
			want: "`missing` is not an export (exports: work)",
		},
		{
			name: "unknown parameter",
			fns:  with(func(*BatchFunction) {}),
			spec: "work:other",
			want: "`work` has no parameter `other` (parameters: text)",
		},
		{
			name: "non-string item",
			fns:  with(func(f *BatchFunction) { f.Params[0].Type = "int" }),
			spec: "work:text",
			want: "batch items must be strings; `text` is `int`",
		},
		{
			name: "fixed parameters",
			fns: with(func(f *BatchFunction) {
				f.Params = append(f.Params, BatchParam{Name: "extra", Type: "string"})
			}),
			spec: "work:text",
			want: "bulk codegen currently supports one string parameter",
		},
		{
			name: "unsupported result",
			fns:  with(func(f *BatchFunction) { f.Returns = "[]string" }),
			spec: "work:text",
			want: "batch results must be string, bool or float64/int",
		},
		{
			name: "async",
			fns:  with(func(f *BatchFunction) { f.Async = true }),
			spec: "work:text",
			want: "`work` is async",
		},
		{
			name: "blocked",
			fns:  with(func(f *BatchFunction) { f.Blocked = "a closure" }),
			spec: "work:text",
			want: "`work` is blocked: a closure",
		},
		{
			name: "mutating",
			fns:  with(func(f *BatchFunction) { f.ChangesArgs = true }),
			spec: "work:text",
			want: "`work` changes arguments in place",
		},
		{
			name: "returns error",
			fns:  with(func(f *BatchFunction) { f.ReturnsError = true }),
			spec: "work:text",
			want: "`work` returns an error",
		},
		{
			name: "class collides with export",
			fns: []BatchFunction{
				base,
				{Name: "WorkBatch", Params: []BatchParam{{Name: "text", Type: "string"}}, Returns: "string"},
			},
			spec: "work:text",
			want: "class `WorkBatch` collides with an export of that name",
		},
		{
			name: "class collides with earlier batch",
			fns: []BatchFunction{
				base,
				{Name: "work_", Params: []BatchParam{{Name: "text", Type: "string"}}, Returns: "string"},
			},
			spec: "work:text, work_:text",
			want: "class `WorkBatch` is already generated by an earlier batch",
		},
		{
			name: "duplicate declaration",
			fns:  with(func(*BatchFunction) {}),
			spec: "work:text, work:text",
			want: "class `WorkBatch` is already generated by an earlier batch",
		},
		{
			name: "bad spec",
			fns:  with(func(*BatchFunction) {}),
			spec: "work",
			want: "expected function:param",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			specs := strings.Split(tc.spec, ",")
			for i := range specs {
				specs[i] = strings.TrimSpace(specs[i])
			}
			plans, err := PlanBatches(specs, tc.fns)
			if err == nil {
				t.Fatalf("got plans %+v, want error containing %q", plans, tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err, tc.want)
			}
		})
	}
}

func TestIndexSourceWithBatchesPreservesTemplate(t *testing.T) {
	exports := []string{"word", "score"}
	if got, want := IndexSourceWithBatches(exports, nil), IndexSource(exports); got != want {
		t.Fatal("IndexSourceWithBatches with no plans changed the existing index.cjs template")
	}
	plans, err := PlanBatches([]string{"score:text"}, []BatchFunction{
		{Name: "word", Params: []BatchParam{{Name: "text", Type: "string"}}, Returns: "string"},
		{Name: "score", Params: []BatchParam{{Name: "text", Type: "string"}}, Returns: "float64"},
	})
	if err != nil {
		t.Fatal(err)
	}
	out := IndexSourceWithBatches(exports, plans)
	class := strings.Index(out, `port["ScoreBatch"] = class`)
	export := strings.Index(out, "module.exports = port")
	if class < 0 || export < 0 || class > export {
		t.Fatalf("batch class placement is wrong: class=%d module.exports=%d", class, export)
	}
	if strings.Contains(IndexSource(exports), "batchItems") {
		t.Fatal("plain IndexSource gained batch runtime")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed to parse the generated index.cjs")
	}
	path := filepath.Join(t.TempDir(), "index.cjs")
	if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := exec.Command(node, "--check", path).CombinedOutput(); err != nil {
		t.Fatalf("node --check generated index.cjs: %v\n%s", err, got)
	}
}

func TestBatchSourceRunsThroughBulkPort(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed to run the generated batch classes")
	}
	plans, err := PlanBatches([]string{"word:text", "score:text", "has:text"}, []BatchFunction{
		{Name: "word", Params: []BatchParam{{Name: "text", Type: "string"}}, Returns: "string"},
		{Name: "score", Params: []BatchParam{{Name: "text", Type: "string"}}, Returns: "float64"},
		{Name: "has", Params: []BatchParam{{Name: "text", Type: "string"}}, Returns: "bool"},
	})
	if err != nil {
		t.Fatal(err)
	}
	script := `const assert = require('node:assert/strict')
const calls = []
const port = {
  inProcess: true,
  callMany(name, items) {
    calls.push(['many', name, items.slice()])
    return name === 'has' ? items.map(item => item.includes('a')) : items.map(item => item.toUpperCase())
  },
  callNumbers(name, items) {
    calls.push(['numbers', name, items.slice()])
    return Float64Array.from(items.map(item => item.length))
  },
}
` + BatchSource(plans) + `
const input = ['a', 'bb']
const words = new port.WordBatch(input)
input.push('ccc')
assert.deepEqual(words.run(), ['A', 'BB'])
assert.equal(words.items, undefined)
assert.deepEqual(words.run(), ['A', 'BB'])

const scores = new port.ScoreBatch(['a', 'bbb'])
const result = scores.run()
assert.ok(result instanceof Float64Array)
assert.deepEqual([...result], [1, 3])

assert.deepEqual(new port.HasBatch(['cat', 'dog']).run(), [true, false])
assert.deepEqual(calls, [
  ['many', 'word', ['a', 'bb']],
  ['many', 'word', ['a', 'bb']],
  ['numbers', 'score', ['a', 'bbb']],
  ['many', 'has', ['cat', 'dog']],
])
assert.throws(() => new port.WordBatch('a'), /WordBatch: items must be an array of strings/)
assert.throws(() => new port.WordBatch(['a', 3]), /WordBatch: item 1 must be a string/)
assert.throws(() => new port.WordBatch(['\uD800']), /WordBatch: item 0 has a lone surrogate/)
`
	path := filepath.Join(t.TempDir(), "batch.cjs")
	if err := os.WriteFile(path, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := exec.Command(node, path).CombinedOutput(); err != nil {
		t.Fatalf("generated batch classes failed: %v\n%s", err, got)
	}
	if got := BatchSource(nil); got != "" {
		t.Fatalf("BatchSource(nil) = %q, want empty", got)
	}
}
