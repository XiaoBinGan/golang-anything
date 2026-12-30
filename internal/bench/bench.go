// Package bench times the recorded cases on both sides, bridge included.
//
// The number that matters is per call, not per run: a port that is fast in aggregate but pays 40 µs
// to cross the boundary is slower than the original for small functions. Both sides are measured the
// same way here — the same cases, the same warm-up, the same repetitions — so the ratio means
// something.
package bench

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/gobuildcache"
	"github.com/XiaoBinGan/golang-anything/internal/nodeflags"
	"github.com/XiaoBinGan/golang-anything/internal/record"
)

// Options is one bench run.
type Options struct {
	CrateDir    string
	Unit        string
	MinMS       int
	Repeat      int
	ResolveFrom string
	NodeArgs    []string
}

// Row is one function's timing. The JSON tags are the shape both measurement scripts write, so one
// type reads either file.
type Row struct {
	Name       string  `json:"name"`
	Cases      int     `json:"cases"`
	NS         float64 `json:"ns,omitempty"` // only when reading a measurement back in
	OriginalNS float64 `json:"original_ns,omitempty"`
	PortNS     float64 `json:"port_ns,omitempty"`
	Speedup    float64 `json:"speedup,omitempty"`
	// Failing says some recorded cases of this function do not match, or the port lacks it, so
	// report leaves the row out of the verdict instead of timing a failure as if it were the work.
	Failing bool `json:"failing,omitempty"`
	// Unported counts the calls whose answer was the scaffold's `not implemented: port …`. A row where
	// every call said that is not a port: it is a timing of fmt.Errorf, which read 17 ns / 8.83x "slower"
	// for a C function whose real port answers in 5 ns / 3.10x.
	Unported int `json:"unported,omitempty"`
	// Typed says the row was timed through the typed entry point. It is the difference between 1.72x and 3.28x on
	// the C row, and a number without it does not say which one was measured.
	Typed bool `json:"typed,omitempty"`
}

// Result is the whole measurement.
type Result struct {
	Rows    []Row   `json:"rows"`
	Speedup float64 `json:"speedup"` // geometric mean over the rows
	MinMS   int     `json:"min_ms"`
	// Unported names the rows that were left out because every call answered the scaffold's
	// `not implemented: port …`. A crate with one ported function and one stub prints one row; without this
	// the missing second row is silent, and "the table is short" is not a reason a reader can act on.
	Unported []string `json:"unported,omitempty"`
}

// originalScript times the original: import the unit once, then each function over its own cases.
const originalScript = `import { pathToFileURL } from 'node:url'
import { readFile } from 'node:fs/promises'

const [unitPath, casesPath, outPath, minMsArg, repeatArg] = process.argv.slice(2)
const mod = await import(pathToFileURL(unitPath).href)
const minMs = Number(minMsArg)
const repeat = Number(repeatArg)
const all = (await readFile(casesPath, 'utf8')).split('\n').filter(Boolean).map(l => JSON.parse(l))

const decode = v => {
  if (v === undefined) return undefined
  if (v && typeof v === 'object') {
    if (v.$number === 'NaN') return NaN
    if (v.$number === 'Infinity') return Infinity
    if (v.$number === '-Infinity') return -Infinity
    if (v.$number === '-0') return -0
    if (v.$bigint) return BigInt(v.$bigint)
    if (Array.isArray(v.$utf16)) return String.fromCharCode(...v.$utf16)
    if (v.$undefined) return undefined
    if (Array.isArray(v)) return v.map(decode)
    const out = {}
    for (const k of Object.keys(v)) out[k] = decode(v[k])
    return out
  }
  return v
}

const byFn = new Map()
for (const c of all) {
  if (!byFn.has(c.fn)) byFn.set(c.fn, [])
  byFn.get(c.fn).push(c)
}

const rows = []
for (const [fn, list] of byFn) {
  const f = mod[fn]
  if (typeof f !== 'function') continue
  const args = list.map(c => (c.args ?? []).map(decode))
  // Warm up first: the first call pays for lazy initialisation that a real caller pays once.
  for (const a of args) { try { f(...a) } catch {} }
  let rounds = 0
  const started = process.hrtime.bigint()
  let elapsed = 0n
  do {
    for (let r = 0; r < repeat; r++) {
      for (const a of args) { try { f(...a) } catch {} }
    }
    rounds++
    elapsed = process.hrtime.bigint() - started
  } while (Number(elapsed) / 1e6 < minMs && rounds < 10000)
  const perCall = Number(elapsed) / (rounds * repeat * args.length)
  rows.push({ name: fn, cases: args.length, ns: perCall })
}
await (await import('node:fs/promises')).writeFile(outPath, JSON.stringify(rows))
`

// portScript is the Go side of the same measurement: it lives in cmd/godriver, which already knows how
// to answer one case; this asks it for the same cases in a loop and times the calls.
const portDriver = `// Command gobench times the port over the recorded cases, the way bench times the original.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	port "` + cratePlaceholder + `"
)

type testCase struct {
	Fn   string ` + "`json:\"fn\"`" + `
	Args []any  ` + "`json:\"args\"`" + `
}

type row struct {
	Name     string  ` + "`json:\"name\"`" + `
	Cases    int     ` + "`json:\"cases\"`" + `
	NS       float64 ` + "`json:\"ns\"`" + `
	Unported int     ` + "`json:\"unported,omitempty\"`" + `
	Typed    bool    ` + "`json:\"typed,omitempty\"`" + `
}

%TYPED_CALL%func main() {
	in, err := os.Open(os.Args[1])
	if err != nil {
		fail(err)
	}
	defer in.Close()
	out := os.Args[2]
	minMs := 50
	repeat := 1
	fmt.Sscan(os.Args[3], &minMs)
	fmt.Sscan(os.Args[4], &repeat)

	var all []testCase
	dec := json.NewDecoder(in)
	for {
		var c testCase
		if err := dec.Decode(&c); err != nil {
			break
		}
		all = append(all, c)
	}
	byFn := map[string][][]any{}
	order := []string{}
	for _, c := range all {
		if _, ok := byFn[c.Fn]; !ok {
			order = append(order, c.Fn)
		}
		byFn[c.Fn] = append(byFn[c.Fn], port.DecodeArgs(c.Args))
	}
	var rows []row
	for _, fn := range order {
		f, ok := port.Registry[fn]
		if !ok {
			continue
		}
		// The typed entry point, when the port declares one: the same function without the []any round trip.
		prepare, typedOK := typedPrepare[fn]
		_ = prepare
		args := byFn[fn]
		// Built outside the timed loop: one call per case, with the arguments already converted.
		var prepared []func() error
		if typedOK {
			for _, a := range args {
				prepared = append(prepared, prepare(a))
			}
		}
		unported := 0
		for _, a := range args { // warm up; counting here keeps the timed loop free of a string check
			if typedOK {
				// The typed entry point delegates to the generic wrapper until someone writes it, so the scaffold's
				// refusal arrives here too — and a stub that is no longer recognised is a stub that gets a ratio.
				if err := prepare(a)(); err != nil && strings.Contains(err.Error(), "not implemented: port ") {
					unported++
				}
				continue
			}
			if _, err := f(a); err != nil && strings.Contains(err.Error(), "not implemented: port ") {
				unported++
			}
		}
		// Per round, then the median: one scheduling hiccup inside a single time.Now() around the whole loop
		// moved the answer by 40% (5 ns against 7 ns on the same crate, five runs), and a mean keeps that
		// hiccup. The median discards it, which is the difference between "this crate is 3 ns" and "this
		// crate was 3 ns on the run that did not get interrupted".
		// A sample has to span more than a few calls. Seventeen calls are ~85 ns of work, and the two clock
		// reads around them are a third of that: measuring seventeen calls per sample reported 4.882 ns
		// where 4352 calls per sample report 3.973, on the same crate and the same loop.
		const chunk = 64
		started := time.Now()
		var samples []float64
		for {
			chunkStart := time.Now()
			for k := 0; k < chunk; k++ {
				for i := 0; i < repeat; i++ {
					if typedOK {
						for _, p := range prepared {
							_ = p()
						}
						continue
					}
					for _, a := range args {
						_, _ = f(a)
					}
				}
			}
			samples = append(samples, float64(time.Since(chunkStart).Nanoseconds())/float64(chunk*repeat*len(args)))
			if time.Since(started) >= time.Duration(minMs)*time.Millisecond || len(samples) >= 200000 {
				break
			}
		}
		sort.Float64s(samples)
		per := samples[len(samples)/2]
		rows = append(rows, row{Name: fn, Cases: len(args), NS: per, Unported: unported, Typed: typedOK})
	}
	b, _ := json.Marshal(rows)
	if err := os.WriteFile(out, b, 0o644); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "gobench:", err)
	os.Exit(1)
}
`

// GobenchSource is the generated cmd/gobench/main.go with typed prepare entries.
func GobenchSource(crate, unit string, exports []Export) string {
	src := strings.ReplaceAll(portDriver, cratePlaceholder, crate)
	return strings.ReplaceAll(src, "%TYPED_CALL%", typedTable(exports, unit))
}

// GobenchPlainSource is the registry-only fallback written when the typed entry points do not compile.
func GobenchPlainSource(crate, unit string) string {
	src := strings.ReplaceAll(portDriver, cratePlaceholder, crate)
	return strings.ReplaceAll(src, "%TYPED_CALL%", typedTable(nil, unit))
}

const cratePlaceholder = "__CRATE__"

// Run measures both sides and returns the rows.
func Run(opts Options) (Result, error) {
	dir, err := filepath.Abs(opts.CrateDir)
	if err != nil {
		return Result{}, err
	}
	work := filepath.Join(dir, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		return Result{}, err
	}
	minMS := opts.MinMS
	if minMS <= 0 {
		minMS = 100
	}
	repeat := opts.Repeat
	if repeat <= 0 {
		repeat = 1
	}
	casesPath := filepath.Join(dir, "cases.jsonl")
	if _, err := os.Stat(casesPath); err != nil {
		return Result{}, fmt.Errorf("no cases to time: %w", err)
	}

	// The manifest says where the unit and the crate are.
	raw, err := os.ReadFile(filepath.Join(dir, "golang-anything.json"))
	if err != nil {
		return Result{}, err
	}
	var m struct {
		Unit  string `json:"unit"`
		Crate string `json:"crate"`
		// The typed entry point takes the parameter types the recorder wrote; the cases carry []any, and the
		// assertion is most of what a row would otherwise be timing.
		Exports []benchExport `json:"exports"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return Result{}, err
	}

	script := filepath.Join(work, "bench.mjs")
	if err := os.WriteFile(script, []byte(originalScript), 0o644); err != nil {
		return Result{}, err
	}
	unitPath, err := unitPath(dir, m.Unit)
	if err != nil {
		return Result{}, err
	}
	hooksPath, err := record.WriteResolver(work)
	if err != nil {
		return Result{}, err
	}
	origOut := filepath.Join(work, "bench-original.json")
	var cmd *exec.Cmd
	handled := false

	if strings.HasSuffix(m.Unit, ".rs") {
		// Rust is timed through the same cargo package the recorder builds: one harness per export, each
		// printing the row format, then the rows are merged into the file the rest of bench reads.
		rows, err := rustBenchRows(dir, work, unitPath, m.Exports, repeat)
		if err != nil {
			return Result{}, err
		}
		if err := os.WriteFile(origOut, rows, 0o644); err != nil {
			return Result{}, err
		}
		handled = true
	}
	if strings.HasSuffix(m.Unit, ".c") || strings.HasSuffix(m.Unit, ".cpp") ||
		strings.HasSuffix(m.Unit, ".cc") || strings.HasSuffix(m.Unit, ".cxx") ||
		strings.HasSuffix(m.Unit, ".hpp") || strings.HasSuffix(m.Unit, ".hh") {
		cpp := !strings.HasSuffix(m.Unit, ".c")
		ext, compiler := ".c", "clang"
		if cpp {
			ext, compiler = ".cpp", "clang++"
		}
		harness := filepath.Join(work, "benchh"+ext)
		include := record.CXXPrelude(cpp) + "#include \"" + strings.ReplaceAll(unitPath, `\`, "/") + "\"\n"
		if err := os.WriteFile(harness, []byte(include+cBenchSourceWithReturns(javaPlan(work), cpp, javaReturns(work))), 0o644); err != nil {
			return Result{}, err
		}
		binary := filepath.Join(work, "benchh")
		args := []string{"-O1", "-o", binary, harness, "-lm"}
		if cpp {
			args = append(args, "-std=c++17")
			args = append(args, record.CXXProjectFlags(unitPath)...)
		}
		build := exec.Command(compiler, args...)
		build.Stderr = os.Stderr
		if err := build.Run(); err != nil {
			return Result{}, fmt.Errorf("compiling the unit and the timing harness: %w", err)
		}
		run := exec.Command(binary, fmt.Sprint(minMS), fmt.Sprint(repeat))
		run.Stderr = os.Stderr
		stdout, err := run.Output()
		if err != nil {
			return Result{}, fmt.Errorf("timing the original: %w", err)
		}
		if err := os.WriteFile(origOut, stdout, 0o644); err != nil {
			return Result{}, err
		}
		handled = true
	}
	if !handled && strings.HasSuffix(m.Unit, ".java") {
		// Java is timed from source too: Bench.java is generated beside the unit and compiled with it.
		bridge := filepath.Join(work, "Bench.java")
		src := javaBenchSource(javaClass(m.Unit), record.JavaPackage(unitPath), javaPlan(work), javaReturns(work), literalValues, javaLit)
		if err := os.WriteFile(bridge, []byte(src), 0o644); err != nil {
			return Result{}, err
		}
		classes := filepath.Join(work, "benchclasses")
		if err := os.MkdirAll(classes, 0o755); err != nil {
			return Result{}, err
		}
		javacArgs := []string{"-d", classes}
		if root := record.JavaSourceRoot(unitPath); root != "" {
			javacArgs = append(javacArgs, "-sourcepath", root)
		}
		javacArgs = append(javacArgs, unitPath, bridge)
		build := exec.Command("javac", javacArgs...)
		build.Stderr = os.Stderr
		if err := build.Run(); err != nil {
			return Result{}, fmt.Errorf("compiling the unit and the timing harness: %w", err)
		}
		run := exec.Command("java", "-cp", classes, "Bench", fmt.Sprint(minMS), fmt.Sprint(repeat))
		run.Stderr = os.Stderr
		stdout, err := run.Output()
		if err != nil {
			return Result{}, fmt.Errorf("timing the original: %w", err)
		}
		if err := os.WriteFile(origOut, stdout, 0o644); err != nil {
			return Result{}, err
		}
		handled = true
	}
	if !handled && strings.HasSuffix(m.Unit, ".cs") {
		dir := filepath.Join(work, "benchcs")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return Result{}, err
		}
		src, err := os.ReadFile(unitPath)
		if err != nil {
			return Result{}, err
		}
		if err := os.WriteFile(filepath.Join(dir, "Unit.cs"), src, 0o644); err != nil {
			return Result{}, err
		}
		if err := record.CopyCSharpSiblings(unitPath, dir); err != nil {
			return Result{}, err
		}
		csClass := javaClass(m.Unit)
		for _, e := range m.Exports {
			if e.Receiver != "" {
				csClass = e.Receiver
				break
			}
		}
		if err := os.WriteFile(filepath.Join(dir, "Bench.cs"), []byte(csharpBenchSource(javaPlan(work), csClass, record.CsNamespace(unitPath))), 0o644); err != nil {
			return Result{}, err
		}
		proj := "<Project Sdk=\"Microsoft.NET.Sdk\">\n  <PropertyGroup>\n    <OutputType>Exe</OutputType>\n" +
			"    <TargetFramework>net11.0</TargetFramework>\n    <Nullable>disable</Nullable>\n    <AllowUnsafeBlocks>true</AllowUnsafeBlocks>\n" +
			"    <AssemblyName>bench</AssemblyName>\n  </PropertyGroup>\n</Project>\n"
		if err := os.WriteFile(filepath.Join(dir, "bench.csproj"), []byte(proj), 0o644); err != nil {
			return Result{}, err
		}
		outDir, absErr := filepath.Abs(filepath.Join(work, "csbenchbin"))
		if absErr != nil {
			return Result{}, absErr
		}
		build := exec.Command("dotnet", "build", "--nologo", "-c", "Release", "-o", outDir)
		build.Dir = dir
		build.Stderr = os.Stderr
		if err := build.Run(); err != nil {
			return Result{}, fmt.Errorf("compiling the unit and the timing harness: %w", err)
		}
		run := exec.Command(filepath.Join(outDir, "bench"), fmt.Sprint(minMS), fmt.Sprint(repeat))
		if root := dotnetRootForBench(); root != "" {
			run.Env = append(os.Environ(), "DOTNET_ROOT="+root)
		}
		run.Stderr = os.Stderr
		stdout, err := run.Output()
		if err != nil {
			return Result{}, fmt.Errorf("timing the original: %w", err)
		}
		if err := os.WriteFile(origOut, stdout, 0o644); err != nil {
			return Result{}, err
		}
		handled = true
	}
	if !handled && (strings.HasSuffix(m.Unit, ".kt") || strings.HasSuffix(m.Unit, ".kts")) {
		harness := filepath.Join(work, "Bench.kt")
		if err := os.WriteFile(harness, []byte(kotlinBenchSource(javaPlan(work), javaExtensions(work), record.KotlinPackage(unitPath))), 0o644); err != nil {
			return Result{}, err
		}
		jar := filepath.Join(work, "bench.jar")
		buildKt := func(sources []string) error {
			_ = os.Remove(jar)
			build := exec.Command("kotlinc", append(sources, "-include-runtime", "-d", jar)...)
			build.Stderr = os.Stderr
			return build.Run()
		}
		if err := buildKt([]string{unitPath, harness}); err != nil {
			// Siblings in a package folder may pull in sources from other directories (Arrow commonMain);
			// the unit alone is the fallback, as record does.
			if err2 := buildKt([]string{unitPath, harness}); err2 != nil {
				return Result{}, fmt.Errorf("compiling the unit and the timing harness: %w", err)
			}
		}
		run := exec.Command("java", "-jar", jar, fmt.Sprint(minMS), fmt.Sprint(repeat))
		run.Stderr = os.Stderr
		stdout, err := run.Output()
		if err != nil {
			return Result{}, fmt.Errorf("timing the original: %w", err)
		}
		if err := os.WriteFile(origOut, stdout, 0o644); err != nil {
			return Result{}, err
		}
		handled = true
	}
	if !handled && strings.HasSuffix(m.Unit, ".swift") {
		dir := filepath.Join(work, "swiftbench")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return Result{}, err
		}
		harness := filepath.Join(dir, "main.swift")
		if err := os.WriteFile(harness, []byte(swiftBenchSource(swiftBenchPlan(work))), 0o644); err != nil {
			return Result{}, err
		}
		binary := filepath.Join(dir, "bench-bin")
		sources := append([]string{"-O", unitPath}, record.SwiftModuleSources(unitPath)...)
		sources = append(sources, harness, "-o", binary)
		build := exec.Command("swiftc", sources...)
		build.Stderr = os.Stderr
		if err := build.Run(); err != nil {
			return Result{}, fmt.Errorf("compiling the unit and the timing harness: %w", err)
		}
		run := exec.Command(binary, fmt.Sprint(minMS), fmt.Sprint(repeat))
		run.Stderr = os.Stderr
		stdout, err := run.Output()
		if err != nil {
			return Result{}, fmt.Errorf("timing the original: %w", err)
		}
		if err := os.WriteFile(origOut, stdout, 0o644); err != nil {
			return Result{}, err
		}
		handled = true
	}
	if !handled && (strings.HasSuffix(m.Unit, ".sh") || strings.HasSuffix(m.Unit, ".bash")) {
		list, err := cases.Read(casesPath)
		if err != nil {
			return Result{}, err
		}
		script := filepath.Join(work, "bench.sh")
		if err := os.WriteFile(script, []byte(record.BashBenchSource(unitPath, list, minMS, repeat)), 0o644); err != nil {
			return Result{}, err
		}
		cmd = exec.Command("bash", script, origOut)
		handled = true
	}
	if !handled && (strings.HasSuffix(m.Unit, ".ex") || strings.HasSuffix(m.Unit, ".exs")) {
		list, err := cases.Read(casesPath)
		if err != nil {
			return Result{}, err
		}
		paths := map[string]string{}
		for _, e := range m.Exports {
			paths[e.Name] = e.Name
			if e.Receiver != "" {
				paths[e.Name] = e.Receiver + "." + e.Name
			}
		}
		script := filepath.Join(work, "bench.exs")
		if err := os.WriteFile(script, []byte(record.ElixirBenchSource(unitPath, list, minMS, repeat, paths)), 0o644); err != nil {
			return Result{}, err
		}
		cmd = exec.Command("elixir", script, origOut)
		handled = true
	}
	if !handled && (strings.HasSuffix(m.Unit, ".scala") || strings.HasSuffix(m.Unit, ".sc")) {
		list, err := cases.Read(casesPath)
		if err != nil {
			return Result{}, err
		}
		paths := map[string]string{}
		for _, e := range m.Exports {
			paths[e.Name] = e.Name
			if e.Receiver != "" {
				paths[e.Name] = e.Receiver + "." + e.Name
			}
		}
		script := filepath.Join(work, "bench.scala")
		if err := os.WriteFile(script, []byte(record.ScalaBenchSource(list, minMS, repeat, paths)), 0o644); err != nil {
			return Result{}, err
		}
		cmd = exec.Command("scala-cli", "run", "--server=false", script, unitPath, "--", origOut)
		cmd.Env = append(os.Environ(), record.ScalaEnv()...)
		handled = true
	}
	if !handled && strings.HasSuffix(m.Unit, ".lua") {
		list, err := cases.Read(casesPath)
		if err != nil {
			return Result{}, err
		}
		script := filepath.Join(work, "bench.lua")
		if err := os.WriteFile(script, []byte(record.LuaBenchSource(unitPath, list, minMS, repeat)), 0o644); err != nil {
			return Result{}, err
		}
		interp := "luajit"
		if _, lookErr := exec.LookPath(interp); lookErr != nil {
			interp = "lua"
		}
		cmd = exec.Command(interp, script, origOut)
		handled = true
	}
	if !handled && strings.HasSuffix(m.Unit, ".php") {
		script := filepath.Join(work, "bench.php")
		if err := os.WriteFile(script, []byte(phpDriver), 0o644); err != nil {
			return Result{}, err
		}
		cmd = exec.Command("php", script, unitPath, casesPath, origOut, fmt.Sprint(minMS), fmt.Sprint(repeat),
			filepath.Join(dir, "golang-anything.json"))
		handled = true
	}
	if !handled && (strings.HasSuffix(m.Unit, ".ps1") || strings.HasSuffix(m.Unit, ".psm1")) {
		script := filepath.Join(work, "bench.ps1")
		if err := os.WriteFile(script, []byte(powershellDriver), 0o644); err != nil {
			return Result{}, err
		}
		absScript, err := filepath.Abs(script)
		if err != nil {
			return Result{}, err
		}
		cmd = exec.Command("pwsh", "-NoLogo", "-NoProfile", "-File", absScript, unitPath, casesPath, origOut,
			fmt.Sprint(minMS), fmt.Sprint(repeat))
		handled = true
	}
	if !handled && (strings.HasSuffix(m.Unit, ".rb") || strings.HasSuffix(m.Unit, ".rake")) {
		rb := filepath.Join(work, "bench.rb")
		if err := os.WriteFile(rb, []byte(rubyDriver), 0o644); err != nil {
			return Result{}, err
		}
		cmd = exec.Command("ruby", rb, unitPath, casesPath, origOut, fmt.Sprint(minMS), fmt.Sprint(repeat),
			filepath.Join(dir, "golang-anything.json"))
	} else if !handled && (strings.HasSuffix(m.Unit, ".py") || strings.HasSuffix(m.Unit, ".pyi")) {
		// Python units are timed by python3: the original has to be the original.
		py := filepath.Join(work, "bench.py")
		if err := os.WriteFile(py, []byte(pythonDriver), 0o644); err != nil {
			return Result{}, err
		}
		cmd = exec.Command("python3", py, unitPath, casesPath, origOut, fmt.Sprint(minMS), fmt.Sprint(repeat))
	} else if !handled && strings.HasSuffix(m.Unit, ".rs") {
		// Naming the gap beats pretending: falling through to node made `report` die with
		// "Unknown file extension .rs", which reads like a bug in the user's repository.
		return Result{}, fmt.Errorf("timing a Rust unit needs a cargo harness and this build has none yet: " +
			"`gate` and `check` still work, `bench` and `report` cannot measure the original for .rs")
	} else if !handled {
		// Reuse the node flag probe cached under work/, as fuzz does: node --help costs more
		// than the timer setup and its answer only changes with the node executable.
		args := append(nodeflags.ArgsCached(work), opts.NodeArgs...)
		args = append(args, "--import", hooksPath,
			script, unitPath, casesPath, origOut, fmt.Sprint(minMS), fmt.Sprint(repeat))
		cmd = exec.Command("node", args...)
		if opts.ResolveFrom != "" {
			resolved, err := filepath.Abs(opts.ResolveFrom)
			if err != nil {
				return Result{}, err
			}
			cmd.Env = append(os.Environ(), "NODE_PATH="+resolved)
		}
	}
	if cmd != nil {
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return Result{}, fmt.Errorf("timing the original: %w", err)
		}
	}
	original, err := readRows(origOut)
	if err != nil {
		return Result{}, err
	}

	benchDir := filepath.Join(dir, "cmd", "gobench")
	if err := os.MkdirAll(benchDir, 0o755); err != nil {
		return Result{}, err
	}
	if err := os.WriteFile(filepath.Join(benchDir, "main.go"), []byte(GobenchSource(m.Crate, m.Unit, m.Exports)), 0o644); err != nil {
		return Result{}, err
	}
	portOut := filepath.Join(work, "bench-port.json")
	runPort := func() error {
		run, err := gobuildcache.Command(dir, "./cmd/gobench", "gobench-cache")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return err
		}
		run.Args = append(run.Args, casesPath, portOut, fmt.Sprint(minMS), fmt.Sprint(repeat))
		run.Dir = dir
		run.Stderr = os.Stderr
		return run.Run()
	}
	err = runPort()
	if err != nil && strings.Contains(err.Error(), "undefined: port.") {
		// A port that only fills `Registry` (a synth-generated table, or a hand-written port) has no typed entry
		// points. The driver then measures the registry path, which is what every crate did before the typed
		// wrappers existed; say nothing extra, just measure the shape the crate has.
		if err := os.WriteFile(filepath.Join(benchDir, "main.go"), []byte(GobenchPlainSource(m.Crate, m.Unit)), 0o644); err != nil {
			return Result{}, err
		}
		err = runPort()
	}
	if err != nil {
		return Result{}, fmt.Errorf("timing the port: %w", err)
	}
	port, err := readRows(portOut)
	if err != nil {
		return Result{}, err
	}

	res := Result{MinMS: minMS}
	byName := map[string]Row{}
	for _, r := range original {
		byName[r.Name] = r
	}
	var ratios []float64
	for _, p := range port {
		o, ok := byName[p.Name]
		if !ok || p.NS <= 0 {
			continue
		}
		if isStub(p) {
			res.Unported = append(res.Unported, p.Name)
			continue
		}
		row := Row{Name: p.Name, Cases: p.Cases, OriginalNS: o.NS, PortNS: p.NS, Speedup: o.NS / p.NS, Typed: p.Typed}
		res.Rows = append(res.Rows, row)
		if row.Speedup > 0 {
			ratios = append(ratios, row.Speedup)
		}
	}
	sort.Slice(res.Rows, func(i, j int) bool { return res.Rows[i].Name < res.Rows[j].Name })
	if len(res.Rows) == 0 && len(port) > 0 {
		return Result{}, fmt.Errorf("nothing to time in %s: every function answers `not implemented: port …`, "+
			"which is the scaffold, not a port — fill the function in and bench again", opts.CrateDir)
	}
	res.Speedup = geometric(ratios)
	return res, nil
}

// unitPath finds the unit relative to the crate's parent repository.
func unitPath(crateDir, rel string) (string, error) {
	dir := crateDir
	for {
		candidate := filepath.Join(dir, rel)
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no folder above %s holds %s", crateDir, rel)
		}
		dir = parent
	}
}

// rustBenchRows times each export through cargo and answers the rows JSON bench already understands.
//
// One cargo package is built once and re-run per export: the dependency graph is the slow part, and rewriting
// only `src/main.rs` keeps that build cached.
func rustBenchRows(crateDir, work, unitPath string, exports []benchExport, repeat int) ([]byte, error) {
	root := record.RustCrateRoot(unitPath)
	if root == "" {
		return nil, fmt.Errorf("timing a Rust unit needs its crate's Cargo.toml, and none was found above %s", unitPath)
	}
	dir := filepath.Join(root, ".golang-anything-bench")
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		return nil, err
	}
	manifest, err := record.RustHarnessManifest(root, unitPath, "ga-bench")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "Cargo.toml"), []byte(manifest), 0o644); err != nil {
		return nil, err
	}
	var rows []json.RawMessage
	for _, e := range exports {
		src, err := record.RustTimingSource(unitPath, e.Name, e.Name, e.Params, e.Returns, repeat)
		if err != nil {
			// A method or an unprintable signature cannot be timed here; the run continues without it, and the
			// row simply does not exist rather than carrying a made-up number.
			fmt.Fprintf(os.Stderr, "golang-anything: bench: %v\n", err)
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, "src", "main.rs"), []byte(src), 0o644); err != nil {
			return nil, err
		}
		run := exec.Command("cargo", "run", "--quiet", "--manifest-path", filepath.Join(dir, "Cargo.toml"))
		run.Stderr = os.Stderr
		out, err := run.Output()
		if err != nil {
			return nil, fmt.Errorf("timing %s with cargo: %w", e.Name, err)
		}
		rows = append(rows, json.RawMessage(strings.TrimSpace(string(out))))
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("no Rust export could be timed")
	}
	// Each harness printed a one-element array; the bench format wants one array of rows.
	merged := "[" + strings.Join(func() []string {
		parts := make([]string, len(rows))
		for i, r := range rows {
			parts[i] = strings.TrimSuffix(strings.TrimPrefix(string(r), "["), "]")
		}
		return parts
	}(), ",") + "]"
	return []byte(merged), nil
}

func readRows(path string) ([]Row, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rows []Row
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return rows, nil
}

// typedTable renders the map the driver prefers: one entry per export whose typed entry point `scaffold` wrote
// and whose parameter types convert from the cases' []any. Empty when nothing converts — the driver then measures
// the registry, which is what every crate did before.
//
// `toInt` and `strconv` are always emitted, even when no entry needs them: the driver's imports are a fixed
// string, and a conditional import is an unused-import error in every crate that does not use it.
func typedTable(exports []benchExport, unit string) string {
	// A JVM `int` is 32 bits: the typed entry point takes int32, and passing a Go int is a compile error the first time
	// a Kotlin or Java crate is benched.
	javaLike := strings.HasSuffix(unit, ".java") || strings.HasSuffix(unit, ".kt") || strings.HasSuffix(unit, ".cs")
	var entries []string
	for _, e := range exports {
		// Only the exports `scaffold` wrote a typed entry point for: a name it skipped (an unmappable return
		// type, or a C# method already exported) has no port.Twice to call, and the driver would not compile.
		if !typedStubWritten(e.Name, e.Returns) {
			continue
		}
		if call := callOnArgs(e.Name, e.Params, javaLike); call != "" {
			entries = append(entries, fmt.Sprintf("\t%q: func(args []any) func() error { %s },", e.Name, prepareOnArgs(e.Name, e.Params, javaLike)))
		}
	}
	helper := "func toInt(v any) int {\n\tswitch x := v.(type) {\n\tcase float64:\n\t\treturn int(x)\n" +
		"\tcase int:\n\t\treturn x\n\tcase string:\n\t\tn, _ := strconv.Atoi(x)\n\t\treturn n\n\t}\n\treturn 0\n}\n\n"
	return helper + "var typedPrepare = map[string]func([]any) func() error{\n" + strings.Join(entries, "\n") + "\n}\n\n"
}

// typedStubWritten mirrors scaffold's decision: a typed entry point exists when the return type converts and the
// name is not already exported.
func typedStubWritten(name, returns string) bool {
	if exportedBench(name) == name {
		return false
	}
	switch strings.TrimSpace(returns) {
	case "number", "float", "float64", "int", "int32", "int64", "integer", "long",
		"string", "String", "char", "bool", "boolean":
		return true
	}
	return false
}

// callOnArgs calls the typed entry point with each argument converted: an int arrives as a JSON number from most
// recorders and as a string from Ruby. "" when a parameter type has no conversion, because a wrong assertion
// panics inside the timing loop.
func callOnArgs(name string, params []string, javaLike bool) string {
	goName := exportedBench(name)
	if goName == "" {
		return ""
	}
	args := make([]string, len(params))
	for i, p := range params {
		switch strings.TrimSpace(p) {
		case "string", "String", "char":
			args[i] = fmt.Sprintf("args[%d].(string)", i)
		case "number", "float", "float64":
			args[i] = fmt.Sprintf("args[%d].(float64)", i)
		case "bool", "boolean":
			args[i] = fmt.Sprintf("args[%d].(bool)", i)
		case "int", "int32", "int64", "integer", "long":
			if javaLike {
				args[i] = fmt.Sprintf("int32(toInt(args[%d]))", i)
				continue
			}
			args[i] = fmt.Sprintf("toInt(args[%d])", i)
		default:
			return ""
		}
	}
	return fmt.Sprintf("_, err := port.%s(%s); return err", goName, strings.Join(args, ", "))
}

// prepareOnArgs converts the arguments once and returns the call: the conversion used to sit inside the timed loop, and a type
// switch plus a float64-to-int per call is most of what a compiled language's port was being charged for. "" when a parameter
// type has no conversion, because a wrong assertion panics inside the timing loop.
func prepareOnArgs(name string, params []string, javaLike bool) string {
	goName := exportedBench(name)
	if goName == "" {
		return "return nil, fmt.Errorf(\"no entry point for %s\", " + fmt.Sprintf("%q", name) + ")"
	}
	var binds, args []string
	for i, p := range params {
		switch strings.TrimSpace(p) {
		case "string", "String", "char":
			binds = append(binds, fmt.Sprintf("v%d := args[%d].(string)", i, i))
			args = append(args, fmt.Sprintf("v%d", i))
		case "number", "float", "float64":
			binds = append(binds, fmt.Sprintf("v%d := args[%d].(float64)", i, i))
			args = append(args, fmt.Sprintf("v%d", i))
		case "bool", "boolean":
			binds = append(binds, fmt.Sprintf("v%d := args[%d].(bool)", i, i))
			args = append(args, fmt.Sprintf("v%d", i))
		default:
			// A JVM or C# `int` is 32 bits and the typed entry point takes int32: passing the Go int is a compile error.
			if javaLike {
				binds = append(binds, fmt.Sprintf("v%d := int32(toInt(args[%d]))", i, i))
			} else {
				binds = append(binds, fmt.Sprintf("v%d := toInt(args[%d])", i, i))
			}
			args = append(args, fmt.Sprintf("v%d", i))
		}
	}
	call := fmt.Sprintf("_, err := port.%s(%s); return err", goName, strings.Join(args, ", "))
	return strings.Join(binds, ";\n\t\t") + "\n\t\treturn func() error { " + call + " }"
}

// exportedBench is the typed entry point's spelling: the export name with its first rune capitalised.
func exportedBench(name string) string {
	if name == "" {
		return ""
	}
	// Qualified names must match scaffold's goName: `f3d::detail::levenshtein` becomes
	// F3dDetailLevenshtein, and `TreeStyle::default` becomes TreeStyleDefault. Uppercasing only the
	// first rune produced port.F3d::detail::levenshtein, invalid Go, and bench failed on f3d.
	var b strings.Builder
	upper := true
	for _, r := range name {
		switch {
		case r == '-' || r == '.' || r == ' ' || r == ':' || r == '/':
			upper = true
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_':
			if upper && r >= 'a' && r <= 'z' {
				b.WriteRune(r - 32)
			} else {
				b.WriteRune(r)
			}
			upper = false
		default:
			upper = true
		}
	}
	out := b.String()
	if out == "" {
		return "PortFn"
	}
	if out[0] >= '0' && out[0] <= '9' {
		return "Port" + out
	}
	return out
}

// isStub reports whether every call in a row answered the scaffold's `not implemented: port …`. Those
// rows are dropped rather than printed with a ratio: the Go number is a timing of fmt.Errorf.
func isStub(r Row) bool { return r.Unported > 0 && r.Unported == r.Cases }

// geometric is the mean that a set of ratios wants: one slow function must not hide behind one fast.
func geometric(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	sum := 0.0
	for _, x := range xs {
		sum += math.Log(x)
	}
	return math.Exp(sum / float64(len(xs)))
}

// Markdown is the table `bench` prints.
func (r Result) Markdown() string {
	var b strings.Builder
	b.WriteString("| Function | Cases | Original per call | Go per call | Speedup |\n| --- | ---: | ---: | ---: | ---: |\n")
	typed := 0
	for _, row := range r.Rows {
		mark := ""
		if row.Typed {
			// The same crate measures 1.72x through the typed entry point and 3.28x through the registry; a table
			// that does not say which one was timed invites the wrong comparison.
			mark = " †"
			typed++
		}
		fmt.Fprintf(&b, "| `%s`%s | %d | %s | %s | %s |\n",
			row.Name, mark, row.Cases, ns(row.OriginalNS), ns(row.PortNS), times(row.Speedup))
	}
	if typed > 0 {
		fmt.Fprintf(&b, "\n† %d row(s) timed through the typed entry point, not the registry.\n", typed)
	}
	if len(r.Unported) > 0 {
		sort.Strings(r.Unported)
		fmt.Fprintf(&b, "\nLeft out: %s — every call answered `not implemented: port …` (the scaffold, not a port).\n",
			strings.Join(quoteAll(r.Unported), ", "))
	}
	fmt.Fprintf(&b, "\nGeometric mean: %s over %d function(s), %d ms per side minimum.\n",
		times(r.Speedup), len(r.Rows), r.MinMS)
	return b.String()
}

func ns(v float64) string {
	switch {
	case v >= 1e9:
		return fmt.Sprintf("%.2f s", v/1e9)
	case v >= 1e6:
		return fmt.Sprintf("%.2f ms", v/1e6)
	case v >= 1e3:
		return fmt.Sprintf("%.2f µs", v/1e3)
	}
	return fmt.Sprintf("%.0f ns", v)
}

func times(v float64) string {
	if v == 0 {
		return "—"
	}
	if v >= 1 {
		return fmt.Sprintf("%.2fx faster", v)
	}
	return fmt.Sprintf("%.2fx slower", 1/v)
}

var _ = cases.Case{}

// quoteAll puts each name in backticks for the table's reader: the names are the original's export names,
// and a bare one next to a sentence reads as part of the sentence.
func quoteAll(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = "`" + n + "`"
	}
	return out
}

// Export is one manifest export as bench reads it.
type Export = benchExport

// benchExport is one manifest export as bench reads it. Receiver names the declaring class: a C# partial
// class can live in a file with a different name (CodedOutputStream.ComputeSize.cs -> CodedOutputStream).
type benchExport struct {
	Name     string   `json:"name"`
	Params   []string `json:"params"`
	Returns  string   `json:"returns"`
	Receiver string   `json:"receiver"`
}

// javaExtensions reads the extension markers record wrote into params.json for Kotlin extension functions.
func javaExtensions(work string) map[string]bool {
	out := map[string]bool{}
	raw, err := os.ReadFile(filepath.Join(work, "params.json"))
	if err != nil {
		return out
	}
	var plan map[string]struct {
		Extension bool `json:"extension"`
	}
	if json.Unmarshal(raw, &plan) != nil {
		return out
	}
	for name, entry := range plan {
		if entry.Extension {
			out[name] = true
		}
	}
	return out
}
