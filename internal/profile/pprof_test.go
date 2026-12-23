package profile

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func appendPprofVarint(dst []byte, v uint64) []byte {
	for v >= 0x80 {
		dst = append(dst, byte(v)|0x80)
		v >>= 7
	}
	return append(dst, byte(v))
}

func pprofVarintField(field int, v int64) []byte {
	out := appendPprofVarint(nil, uint64(field)<<3)
	return appendPprofVarint(out, uint64(v))
}

func pprofBytesField(field int, payload []byte) []byte {
	out := appendPprofVarint(nil, uint64(field)<<3|2)
	out = appendPprofVarint(out, uint64(len(payload)))
	return append(out, payload...)
}

func pprofPackedField(field int, vals ...int64) []byte {
	var payload []byte
	for _, v := range vals {
		payload = appendPprofVarint(payload, uint64(v))
	}
	return pprofBytesField(field, payload)
}

func encodePprofFixture(p pprofProfile) []byte {
	var out []byte
	for _, ty := range p.types {
		var body []byte
		body = append(body, pprofVarintField(1, ty.kind)...)
		body = append(body, pprofVarintField(2, ty.unit)...)
		out = append(out, pprofBytesField(1, body)...)
	}
	for _, sample := range p.samples {
		var body []byte
		locations := make([]int64, len(sample.locations))
		for i, id := range sample.locations {
			locations[i] = int64(id)
		}
		body = append(body, pprofPackedField(1, locations...)...)
		body = append(body, pprofPackedField(2, sample.values...)...)
		out = append(out, pprofBytesField(2, body)...)
	}
	for _, loc := range p.locations {
		var body []byte
		body = append(body, pprofVarintField(1, int64(loc.id))...)
		for _, line := range loc.lines {
			var row []byte
			row = append(row, pprofVarintField(1, int64(line.function))...)
			row = append(row, pprofVarintField(2, line.line)...)
			body = append(body, pprofBytesField(4, row)...)
		}
		out = append(out, pprofBytesField(4, body)...)
	}
	for _, fn := range p.functions {
		var body []byte
		body = append(body, pprofVarintField(1, int64(fn.id))...)
		body = append(body, pprofVarintField(2, fn.name)...)
		body = append(body, pprofVarintField(4, fn.filename)...)
		body = append(body, pprofVarintField(5, fn.start)...)
		out = append(out, pprofBytesField(5, body)...)
	}
	for _, s := range p.strings {
		out = append(out, pprofBytesField(6, []byte(s))...)
	}
	out = append(out, pprofVarintField(10, p.durationNanos)...)
	return out
}

func pprofFixture() pprofProfile {
	return pprofProfile{
		types: []pprofValueType{{kind: 1, unit: 2}, {kind: 3, unit: 4}},
		strings: []string{
			"", "samples", "count", "cpu", "nanoseconds", "run", "step", "/app/calc.py",
		},
		functions: []pprofFunction{
			{id: 1, name: 5, filename: 7, start: 1},
			{id: 2, name: 6, filename: 7, start: 3},
		},
		locations: []pprofLocation{
			{id: 1, lines: []pprofLine{{function: 2, line: 4}, {function: 1, line: 2}}},
			{id: 2},
		},
		samples: []pprofSample{
			{locations: []uint64{1}, values: []int64{200, 3_000_000}},
			{locations: []uint64{2, 1}, values: []int64{400, 1_000_000}},
			{locations: []uint64{2}, values: []int64{10, 1_000_000}},
		},
		durationNanos: 9_000_000,
	}
}

func gzipPprof(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writePprofRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		p := filepath.Join(real, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return real
}

func TestImportPprofRawAndGzipAgreeOnSampledCpu(t *testing.T) {
	root := writePprofRepo(t, map[string]string{
		"calc.py": "def run(x):\n    return step(x)\n\ndef step(x):\n    return x + 1\n",
	})
	raw := encodePprofFixture(pprofFixture())
	gzipBytes := gzipPprof(t, raw)
	imported := func(data []byte) Report {
		p, err := readPprof(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		rep, err := importedPprof(root, p, pprofExtensionSet([]string{"py"}), false, "/app")
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}
	a := imported(raw)
	b := imported(gzipBytes)
	jsonA, _ := json.Marshal(a)
	jsonB, _ := json.Marshal(b)
	if string(jsonA) != string(jsonB) {
		t.Fatalf("raw and gzip reports differ:\n%s\n%s", jsonA, jsonB)
	}
	if a.TotalMS != 5 || a.RepoPct != 60 || a.Samples != 3 {
		t.Fatalf("total/repo/samples = %v/%v/%d, want 5/60/3", a.TotalMS, a.RepoPct, a.Samples)
	}
	if a.Pprof == nil || a.Pprof.DurationMS == nil || *a.Pprof.DurationMS != 9 || a.Pprof.SampleType != "cpu/nanoseconds" {
		t.Fatalf("pprof info = %+v", a.Pprof)
	}
	if a.Seconds != .009 {
		t.Errorf("seconds = %v, want .009", a.Seconds)
	}
	step := a.Hot[0]
	if step.Function != "step" || step.File != "calc.py" || step.Line != 3 ||
		step.TotalMS != 4 || step.SelfMS != 3 || step.Share != 60 || step.TotalPct != 80 {
		t.Fatalf("step row = %+v", step)
	}
	if len(step.Callers) != 1 || step.Callers[0].Function != "run" || step.Callers[0].TotalMS != 4 {
		t.Fatalf("step callers = %+v", step.Callers)
	}
	if len(a.Hot) != 2 || a.Hot[1].Function != "run" || a.Hot[1].TotalMS != 4 {
		t.Fatalf("hot rows = %+v", a.Hot)
	}
	// A sampled profile preserves measured stack edges but never claims proven nesting.
	if a.Nesting == nil || a.Nesting.Status != nestingUnknown || len(step.Above) != 0 {
		t.Fatalf("nesting = %+v, above = %+v", a.Nesting, step.Above)
	}
	if len(a.Pprof.Warnings) != 2 || !strings.Contains(strings.Join(a.Pprof.Warnings, " "), "wall duration is short") {
		t.Fatalf("warnings = %+v", a.Pprof.Warnings)
	}
	if _, err := readPprof(bytes.NewReader(gzipBytes[:len(gzipBytes)-1])); err == nil {
		t.Error("truncated gzip pprof was accepted")
	}
}

func TestImportPprofUsesOnlyRecordedDurationAndWarnsAboutWaits(t *testing.T) {
	root := writePprofRepo(t, map[string]string{"calc.py": "def run(): pass\n"})
	for _, tc := range []struct {
		nanos          int64
		missing, short bool
	}{
		{0, true, false},
		{9_000_000, false, true},
		{1_000_000_000, false, false},
	} {
		p := pprofFixture()
		p.durationNanos = tc.nanos
		rep, err := importedPprof(root, p, pprofExtensionSet([]string{"py"}), false, "/app")
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Join(rep.Pprof.Warnings, " ")
		if !strings.Contains(text, "Wait time and call counts are unavailable") {
			t.Errorf("missing sampled-CPU warning: %q", text)
		}
		if strings.Contains(text, "no wall duration") != tc.missing || strings.Contains(text, "wall duration is short") != tc.short {
			t.Errorf("duration %d warnings = %q", tc.nanos, text)
		}
		if (rep.Pprof.DurationMS == nil) != tc.missing {
			t.Errorf("duration %d pointer = %v", tc.nanos, rep.Pprof.DurationMS)
		}
		if !tc.missing && *rep.Pprof.DurationMS != float64(tc.nanos)/1_000_000 {
			t.Errorf("duration %d ms = %v", tc.nanos, *rep.Pprof.DurationMS)
		}
	}
}

func TestImportPprofMapsPathsBySourcePrefixAndRejectsEscapes(t *testing.T) {
	root := writePprofRepo(t, map[string]string{
		"calc.py":         "def step(): pass\n",
		"src/a:b.py":      "def colons(): pass\n",
		"vendor/local.py": "def dependency(): pass\n",
		"notes.txt":       "not source\n",
	})
	outside := writePprofRepo(t, map[string]string{"outside.py": "def outside(): pass\n"})
	if err := os.Symlink(filepath.Join(outside, "outside.py"), filepath.Join(root, "escape.py")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "calc.py"), filepath.Join(root, "alias.py")); err != nil {
		t.Fatal(err)
	}
	py := pprofExtensionSet([]string{"py"})
	cases := []struct {
		name, file, prefix string
		want               string
	}{
		{"plain prefix", "/app/calc.py", "/app", "calc.py"},
		{"encoded file url", "file:///app/calc%2Epy", "/app", "calc.py"},
		{"unix colon", "src/a:b.py", "", "src/a:b.py"},
		{"absolute in repository", filepath.Join(root, "calc.py"), "", "calc.py"},
		{"inside symlink", "file:///app/alias.py", "/app", "calc.py"},
		{"windows-style prefix", `C:\app\calc.py`, `C:\app`, "calc.py"},
		{"remote file url", "file://host/calc.py", "/app", ""},
		{"web url", "https://host/app/calc.py", "/app", ""},
		{"parent traversal", "/app/../calc.py", "/app", ""},
		{"prefix must match whole directory", "/apps/calc.py", "/app", ""},
		{"installed dependency", "vendor/local.py", "", ""},
		{"non-source extension", "notes.txt", "", ""},
		{"outside repository", "/elsewhere/calc.py", "/app", ""},
		{"symlink escape", "escape.py", "", ""},
		{"unix drive without prefix", "C:/app/calc.py", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := localPprofFile(root, tc.file, tc.prefix, py)
			if tc.want == "" {
				if ok {
					t.Fatalf("localPprofFile(%q, %q) = %q, want rejection", tc.file, tc.prefix, got)
				}
				return
			}
			if !ok || got != tc.want {
				t.Fatalf("localPprofFile(%q, %q) = %q/%v, want %q", tc.file, tc.prefix, got, ok, tc.want)
			}
		})
	}
	// Drive prefixes make backslashes separators for both sides even on a Unix host.
	if got, ok := localPprofFile(root, `C:\app\calc.py`, `C:\app`, py); !ok || got != "calc.py" {
		t.Errorf("windows mapping = %q/%v", got, ok)
	}
}

func TestImportPprofRejectsUnsafeSymbolsAndInconsistentTables(t *testing.T) {
	root := writePprofRepo(t, map[string]string{"calc.py": "def run(): pass\n"})
	py := pprofExtensionSet([]string{"py"})
	imported := func(p pprofProfile) (Report, error) {
		return importedPprof(root, p, py, false, "/app")
	}
	for _, bad := range []string{"bad|cell", "bad`span", "bad\x1b[31m", "bad\nline"} {
		p := pprofFixture()
		p.strings[6] = bad
		if _, err := imported(p); err == nil || !strings.Contains(err.Error(), "symbol") {
			t.Errorf("symbol %q error = %v", bad, err)
		}
	}
	badProfiles := []struct {
		name   string
		mutate func(*pprofProfile)
		want   string
	}{
		{"empty first string", func(p *pprofProfile) { p.strings[0] = "not-empty" }, "string table"},
		{"no CPU column", func(p *pprofProfile) { p.strings[3] = "alloc_space" }, "CPU profile"},
		{"ambiguous CPU columns", func(p *pprofProfile) { p.types[0] = pprofValueType{kind: 3, unit: 4} }, "ambiguous CPU"},
		{"wrong values count", func(p *pprofProfile) { p.samples[0].values = p.samples[0].values[:1] }, "wrong number"},
		{"unknown location", func(p *pprofProfile) { p.samples[0].locations = append(p.samples[0].locations, 13) }, "unknown pprof location"},
		{"negative CPU", func(p *pprofProfile) { p.samples[0].values[1] = -1 }, "negative CPU"},
		{"duplicate location", func(p *pprofProfile) { p.locations[1].id = p.locations[0].id }, "location id"},
		{"duplicate function", func(p *pprofProfile) { p.functions[1].id = p.functions[0].id }, "function id"},
		{"zero location id", func(p *pprofProfile) { p.locations[0].id = 0 }, "location id"},
		{"unknown sampled function", func(p *pprofProfile) { p.locations[0].lines[0].function = 99 }, "unknown pprof function"},
		{"string index out of range", func(p *pprofProfile) { p.functions[0].name = 99 }, "string index"},
		{"no positive CPU", func(p *pprofProfile) {
			for i := range p.samples {
				p.samples[i].values[1] = 0
			}
		}, "no positive CPU"},
		{"unmatched source", func(p *pprofProfile) { p.functions[0].filename, p.functions[1].filename = 5, 5 }, "matched files"},
	}
	for _, tc := range badProfiles {
		t.Run(tc.name, func(t *testing.T) {
			p := pprofFixture()
			tc.mutate(&p)
			if _, err := imported(p); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestImportPprofMergesSampledPCsWithoutStartLineAndHandlesGoNames(t *testing.T) {
	root := writePprofRepo(t, map[string]string{"calc.go": "package calc\nfunc Run() { step() }\nfunc step() {}\n"})
	p := pprofFixture()
	p.strings = []string{"", "samples", "count", "cpu", "nanoseconds", "example.com/x/pkg.Run", "example.com/x/pkg.step"}
	p.strings = append(p.strings, `C:\app\calc.go`)
	p.functions[0].name, p.functions[1].name = 5, 6
	p.functions[0].start, p.functions[1].start = 0, 0
	p.locations = append(p.locations, pprofLocation{id: 3, lines: []pprofLine{{function: 2, line: 9}}})
	p.samples = append(p.samples, pprofSample{locations: []uint64{3}, values: []int64{1, 2_000_000}})
	rep, err := importedPprof(root, p, pprofExtensionSet([]string{"go"}), true, `C:\app`)
	if err != nil {
		t.Fatal(err)
	}
	if rep.TotalMS != 7 || rep.Hot[0].Function != "step" || rep.Hot[0].Line != 4 || rep.Hot[0].TotalMS != 6 {
		t.Fatalf("merged step row = %+v, total=%v", rep.Hot[0], rep.TotalMS)
	}
	if rep.Hot[1].Function != "Run" {
		t.Fatalf("go names = %+v", rep.Hot)
	}
	for full, want := range map[string]string{
		"example.com/strkit/strkit.Slugify": "Slugify",
		"testing.(*B).runN":                 "runN",
		"example.com/x/pkg.Outer.func2":     "(anonymous) in Outer",
	} {
		if got := goProfileName(full); got != want {
			t.Errorf("goProfileName(%q) = %q, want %q", full, got, want)
		}
	}
}

func TestImportPprofBoundsMixedWireRunsAndStacks(t *testing.T) {
	// Sample.location_id and Sample.value may mix packed and unpacked runs.
	var row []byte
	row = append(row, pprofVarintField(1, 1)...)
	row = append(row, pprofPackedField(1, 2)...)
	row = append(row, pprofVarintField(2, 42)...)
	row = append(row, pprofPackedField(2, 7, 8)...)
	var p pprofProfile
	if err := decodePprof(pprofBytesField(2, row), &p); err != nil {
		t.Fatal(err)
	}
	if len(p.samples) != 1 || !reflect.DeepEqual(p.samples[0].locations, []uint64{1, 2}) ||
		!reflect.DeepEqual(p.samples[0].values, []int64{42, 7, 8}) {
		t.Fatalf("mixed sample = %+v", p.samples)
	}
	if err := decodePprof(pprofBytesField(2, pprofPackedField(1, make([]int64, maxPprofStack+1)...)), &p); err == nil ||
		!strings.Contains(err.Error(), "stack exceeds") {
		t.Errorf("oversized sample stack error = %v", err)
	}
	if err := decodePprof(pprofBytesField(2, append(pprofPackedField(1, 1), 0x10, 0x80)), &p); err == nil ||
		!strings.Contains(err.Error(), "truncated") {
		t.Errorf("truncated packed value error = %v", err)
	}

	// Each location fits, but their inlined frames combined do not.
	root := writePprofRepo(t, map[string]string{"calc.py": "def step(): pass\n"})
	bad := pprofFixture()
	bad.samples[1].locations = make([]uint64, maxPprofStack/2+1)
	for i := range bad.samples[1].locations {
		bad.samples[1].locations[i] = 1
	}
	if _, err := importedPprof(root, bad, pprofExtensionSet([]string{"py"}), false, "/app"); err == nil ||
		!strings.Contains(err.Error(), "stack exceeds") {
		t.Errorf("combined sampler stack error = %v", err)
	}
}

func TestImportPprofDeduplicatesRecursiveEdgesAndFractionalShares(t *testing.T) {
	root := writePprofRepo(t, map[string]string{"calc.py": "def step(): pass\n"})
	p := pprofFixture()
	// One recursive function occupies the whole stack: no distinct caller exists to charge.
	p.locations[0].lines = []pprofLine{{function: 2, line: 4}}
	p.samples = make([]pprofSample, 0, 5_000)
	for i := 0; i < 5_000; i++ {
		p.samples = append(p.samples, pprofSample{locations: []uint64{1, 1}, values: []int64{1, 1_000_000}})
	}
	rep, err := importedPprof(root, p, pprofExtensionSet([]string{"py"}), false, "/app")
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Hot) != 1 || rep.Hot[0].Function != "step" || rep.Hot[0].TotalMS != 5_000 || rep.Hot[0].SelfMS != 5_000 {
		t.Fatalf("recursive row = %+v", rep.Hot)
	}
	if len(rep.Hot[0].Callers) != 0 {
		t.Fatalf("recursion created a self caller: %+v", rep.Hot[0].Callers)
	}

	q := pprofFixture()
	q.samples = nil
	for id := uint64(1); id <= 3; id++ {
		q.functions = append(q.functions, pprofFunction{id: id + 10, name: int64(7 + id), filename: 7, start: int64(id)})
		q.strings = append(q.strings, []string{"one", "two", "three"}[id-1])
		q.locations = append(q.locations, pprofLocation{id: id + 10, lines: []pprofLine{{function: id + 10, line: int64(id)}}})
		q.samples = append(q.samples, pprofSample{locations: []uint64{id + 10}, values: []int64{1, int64(id) * 100_000}})
	}
	q.locations = append(q.locations, pprofLocation{id: 99})
	q.samples = append(q.samples, pprofSample{locations: []uint64{99}, values: []int64{1, 400_000}})
	rep, err = importedPprof(root, q, pprofExtensionSet([]string{"py"}), false, "/app")
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(rep.RepoPct-60) > 1e-10 || math.Abs(rep.Hot[0].TotalPct-30) > 1e-10 {
		t.Fatalf("fractional percentages = repo %v, hot %+v", rep.RepoPct, rep.Hot)
	}
}

func TestImportPprofReadsPathAndUsesExplicitLanguage(t *testing.T) {
	root := writePprofRepo(t, map[string]string{"calc.py": "def step(): pass\n"})
	profilePath := filepath.Join(t.TempDir(), "cpu.pb.gz")
	if err := os.WriteFile(profilePath, gzipPprof(t, encodePprofFixture(pprofFixture())), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := Import(ImportOptions{Repo: root, Path: profilePath, Language: "python", StripPrefix: "/app"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Hot) == 0 || rep.Written != profilePath || rep.Command[0] != "pprof" {
		t.Fatalf("import report = %+v", rep)
	}
	if _, err := Import(ImportOptions{Repo: root, Path: profilePath, Language: "nonsense"}); err == nil ||
		!strings.Contains(err.Error(), "unknown language") {
		t.Errorf("unknown language error = %v", err)
	}
	text := rep.Markdown()
	if !strings.Contains(text, "step") || !strings.Contains(text, "Profile kept at") ||
		!strings.Contains(text, "| Function | Where | Total | Self | Unit | Port? |") {
		t.Errorf("markdown omitted imported profile details:\n%s", text)
	}
}

func TestImportPprofFiltersNoiseByInclusiveShareAndKeepsRepoShare(t *testing.T) {
	root := writePprofRepo(t, map[string]string{
		"calc.py": "def big(): pass\ndef tiny(): pass\ndef wrapper(): return tiny()\ndef noise(): pass\n",
	})
	p := pprofFixture()
	p.functions, p.locations, p.samples = nil, nil, nil
	p.strings = append(p.strings, "big", "tiny", "wrapper", "noise") // indexes 8..11
	add := func(id uint64, name, line int64) {
		p.functions = append(p.functions, pprofFunction{id: id, name: name, filename: 7, start: line})
		p.locations = append(p.locations, pprofLocation{
			id: id, lines: []pprofLine{{function: id, line: line}},
		})
	}
	add(1, 8, 1)   // big: 97.9%, self time only
	add(2, 9, 10)  // tiny: 2% inclusive and self, including its inlined leaf samples
	add(4, 10, 20) // wrapper: exactly 1% inclusive, no self time
	add(3, 11, 14) // noise: 0.1% self, below the report threshold
	p.samples = []pprofSample{
		{locations: []uint64{1}, values: []int64{1, 979_000_000}},
		{locations: []uint64{2}, values: []int64{1, 10_000_000}},
		{locations: []uint64{2, 4}, values: []int64{1, 10_000_000}},
		{locations: []uint64{3}, values: []int64{1, 1_000_000}},
	}
	rep, err := importedPprof(root, p, pprofExtensionSet([]string{"py"}), false, "/app")
	if err != nil {
		t.Fatal(err)
	}
	if rep.TotalMS != 1000 || math.Abs(rep.RepoPct-100) > 1e-9 {
		t.Fatalf("total/repo share = %v/%v, want 1000/100", rep.TotalMS, rep.RepoPct)
	}
	if len(rep.Hot) != 3 {
		t.Fatalf("hot rows = %+v, want big, tiny, wrapper only", rep.Hot)
	}
	byName := make(map[string]Hot)
	for _, h := range rep.Hot {
		byName[h.Function] = h
	}
	if big := byName["big"]; big.TotalMS != 979 || big.SelfMS != 979 || math.Abs(big.TotalPct-97.9) > 1e-9 {
		t.Errorf("big row = %+v", big)
	}
	if tiny := byName["tiny"]; tiny.TotalMS != 20 || tiny.SelfMS != 20 || math.Abs(tiny.Share-2) > 1e-9 || math.Abs(tiny.TotalPct-2) > 1e-9 {
		t.Errorf("tiny row = %+v", tiny)
	}
	if wrapper := byName["wrapper"]; wrapper.TotalMS != 10 || wrapper.SelfMS != 0 || math.Abs(wrapper.TotalPct-1) > 1e-9 {
		t.Errorf("wrapper row = %+v", wrapper)
	}
	if _, ok := byName["noise"]; ok {
		t.Fatalf("below-1%% row survived: %+v", rep.Hot)
	}
	if callers := byName["tiny"].Callers; len(callers) != 1 || callers[0].Function != "wrapper" || callers[0].TotalMS != 10 {
		t.Errorf("tiny callers = %+v, want wrapper at 10ms", callers)
	}
}

func TestImportPprofCapsCallerBranchesAtFiveHottest(t *testing.T) {
	root := writePprofRepo(t, map[string]string{
		"calc.py": "def leaf(): pass\ndef c0(): pass\ndef c1(): pass\ndef c2(): pass\ndef c3(): pass\ndef c4(): pass\ndef c5(): pass\ndef c6(): pass\n",
	})
	p := pprofFixture()
	p.functions, p.locations, p.samples = nil, nil, nil
	p.strings = append(p.strings, "leaf", "c0", "c1", "c2", "c3", "c4", "c5", "c6") // indexes 8..15
	p.functions = append(p.functions, pprofFunction{id: 1, name: 8, filename: 7, start: 1})
	p.locations = append(p.locations, pprofLocation{id: 1, lines: []pprofLine{{function: 1, line: 1}}})
	for i := 0; i < 7; i++ {
		id := uint64(i + 2)
		p.functions = append(p.functions, pprofFunction{id: id, name: int64(9 + i), filename: 7, start: int64(i + 2)})
		p.locations = append(p.locations, pprofLocation{id: 10 + id, lines: []pprofLine{{function: id, line: int64(i + 2)}}})
		p.samples = append(p.samples, pprofSample{
			locations: []uint64{1, 10 + id},
			values:    []int64{1, int64(20-i) * 1_000_000},
		})
	}
	rep, err := importedPprof(root, p, pprofExtensionSet([]string{"py"}), false, "/app")
	if err != nil {
		t.Fatal(err)
	}
	var leaf *Hot
	for i := range rep.Hot {
		if rep.Hot[i].Function == "leaf" {
			leaf = &rep.Hot[i]
			break
		}
	}
	if leaf == nil {
		t.Fatalf("leaf row missing: %+v", rep.Hot)
	}
	if leaf.TotalMS != 119 || len(leaf.Callers) != 5 {
		t.Fatalf("leaf = %+v, want 119ms with five callers", *leaf)
	}
	wantNames := []string{"c0", "c1", "c2", "c3", "c4"}
	for i, c := range leaf.Callers {
		if c.Function != wantNames[i] || c.TotalMS != float64(20-i) {
			t.Errorf("caller[%d] = %+v, want %s at %dms", i, c, wantNames[i], 20-i)
		}
	}
}

func TestImportPprofMarkdownDistinguishesNoHotRowsFromNoRun(t *testing.T) {
	root := writePprofRepo(t, map[string]string{"calc.py": "def f0(): pass\n"})
	p := pprofFixture()
	p.functions, p.locations, p.samples = nil, nil, nil
	for i := 0; i < 101; i++ {
		id := uint64(i + 1)
		p.strings = append(p.strings, fmt.Sprintf("f%d", i))
		p.functions = append(p.functions, pprofFunction{id: id, name: int64(len(p.strings) - 1), filename: 7, start: int64(i + 1)})
		p.locations = append(p.locations, pprofLocation{id: id, lines: []pprofLine{{function: id, line: int64(i + 1)}}})
		p.samples = append(p.samples, pprofSample{locations: []uint64{id}, values: []int64{1, 1_000_000}})
	}
	rep, err := importedPprof(root, p, pprofExtensionSet([]string{"py"}), false, "/app")
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Hot) != 0 || rep.Samples != 101 || rep.Pprof == nil {
		t.Fatalf("report = %+v, want 101 sub-1%% samples and no hot rows", rep)
	}
	text := rep.Markdown()
	if !strings.Contains(text, "No hot function to port") || strings.Contains(text, "Nothing in the repository ran") {
		t.Errorf("sub-threshold Markdown = %q", text)
	}
}
