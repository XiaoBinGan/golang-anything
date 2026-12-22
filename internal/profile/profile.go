// Package profile runs a real workload under the runtime's profiler and says what to port.
//
// `analyze` ranks units by how they look; this ranks them by what actually ran. The workload is any
// command — a test suite, a script, a server exercised by a few requests — and the profiler is the one
// the runtime already has: `node --cpu-prof` for a JS/TS original, `go test -cpuprofile` for a Go one.
// The output is self time per function, so a hot leaf is not hidden behind its caller.
package profile

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/record"
	"github.com/XiaoBinGan/golang-anything/internal/sourcemap"
)

// Options is one profiling run.
type Options struct {
	Repo string
	// Command is the workload: argv[0] is the program, the rest is what it runs.
	Command []string
	// NodeArgs are extra arguments for node, e.g. --import=tsx.
	NodeArgs []string
	Timeout  time.Duration
	Top      int
}

// Hot is one function's share of the run.
type Hot struct {
	Function string   `json:"function"`
	File     string   `json:"file"`
	Line     int      `json:"line"`
	SelfMS   float64  `json:"self_ms,omitempty"`
	TotalMS  float64  `json:"total_ms,omitempty"`  // inclusive time, when the profiler reports it
	TotalPct float64  `json:"total_pct,omitempty"` // inclusive share of the whole run, when measurable
	Calls    int64    `json:"calls,omitempty"`     // calls, when the profiler counts them
	Share    float64  `json:"share"`               // self share of the whole run
	Callers  []Caller `json:"callers,omitempty"`
	Above    []Above  `json:"above,omitempty"` // hot ancestors proven by a complete call graph
	Unit     string   `json:"unit,omitempty"`
	Portable string   `json:"portable,omitempty"` // why the unit cannot be ported, when it cannot
}

// Report is what a profile run found.
type Report struct {
	Command []string   `json:"command"`
	Seconds float64    `json:"seconds"`
	TotalMS float64    `json:"total_ms,omitempty"` // whole measured run, including code outside the repository
	RepoPct float64    `json:"repo_pct,omitempty"` // share of self time in the repository's own code
	Samples int        `json:"samples"`
	Hot     []Hot      `json:"hot"`
	Units   int        `json:"units"`
	Written string     `json:"cpuprofile"`
	Nesting *Nesting   `json:"nesting,omitempty"` // whether Hot.Above is proven by the run's call graph
	Pprof   *PprofInfo `json:"pprof,omitempty"`   // present for an imported pprof CPU profile
	Notes   []string   `json:"notes,omitempty"`
}

// PprofInfo describes the sample semantics and limits of an offline pprof import.
type PprofInfo struct {
	DurationMS *float64 `json:"duration_ms"`
	SampleType string   `json:"sample_type"`
	Warnings   []string `json:"warnings"`
}

// goTestWorkload recognizes the live Go runner. Go has no profiler to attach from outside, so
// the workload must be `go test`; the runner inserts -cpuprofile before the other test arguments.
func goTestWorkload(command []string) (bool, error) {
	if len(command) == 0 || filepath.Base(command[0]) != "go" {
		return false, nil
	}
	if len(command) < 2 || command[1] != "test" {
		return true, fmt.Errorf("for Go, profile a benchmark or test: `go test -run XXX -bench . ./pkg` (Go profiles only from inside the process; the runner adds -cpuprofile)")
	}
	return true, nil
}

// Run profiles the workload and maps its hot functions onto the plan's units.
func Run(opts Options) (Report, error) {
	if len(opts.Command) == 0 {
		return Report{}, fmt.Errorf("no workload: pass --command, the program to profile")
	}
	repo, err := filepath.Abs(opts.Repo)
	if err != nil {
		return Report{}, err
	}
	dir := filepath.Join(repo, "work")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Report{}, err
	}
	// A fresh folder per run: a stale profile is worse than none.
	profDir := filepath.Join(dir, "cpuprofile")
	if err := os.RemoveAll(profDir); err != nil {
		return Report{}, err
	}
	if err := os.MkdirAll(profDir, 0o755); err != nil {
		return Report{}, err
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}

	isGo, err := goTestWorkload(opts.Command)
	if err != nil {
		return Report{}, err
	}
	script, scriptArgs, isPy := isPythonWorkload(opts.Command)
	luaScript, luaArgs, isLua := isLuaWorkload(opts.Command)
	bashScript, bashArgs, isBash := isBashWorkload(opts.Command)
	elixirScript, elixirArgs, isElixir := isElixirWorkload(opts.Command)
	psScript, psArgs, isPS := isPowerShellWorkload(opts.Command)
	rbScript, rbArgs, isRb := isRubyWorkload(opts.Command)
	isJava := isJavaWorkload(opts.Command)
	isScala := isScalaWorkload(opts.Command)
	isDotnet := isDotnetWorkload(opts.Command)
	isPhp := isPhpWorkload(opts.Command)
	isSwift := isSwiftWorkload(opts.Command)
	isNative := !isGo && !isPy && !isRb && !isLua && !isBash && !isElixir && !isPS && !isJava && !isScala && !isDotnet && !isPhp && !isSwift &&
		isNativeWorkload(opts.Command)
	if isSwift || isNative {
		if _, err := exec.LookPath("sample"); err != nil {
			return Report{}, fmt.Errorf("profiling a native or Swift executable needs macOS `sample`: %w", err)
		}
	}
	if isPhp {
		if err := phpNeedsXhprof(opts.Command[0]); err != nil {
			return Report{}, err
		}
	}
	if isDotnetCommand(opts.Command) && !isDotnet {
		return Report{}, fmt.Errorf("profiling C# runs a compiled assembly: pass `dotnet path/to/App.dll`, not `%s` — `dotnet run` would trace the CLI process, not the app", strings.Join(opts.Command, " "))
	}
	var jfrPath string
	var speedPath string
	var swiftSamplePath string
	var bashTracePath string
	var psTracePath string
	var elixirTracePath string
	var goProfilePath string
	var nesting *Nesting
	var cmd *exec.Cmd
	if isGo {
		goProfilePath = filepath.Join(profDir, "cpu.pprof")
		// Go profiles only from inside the process. The runner owns -cpuprofile so the test flags
		// after `go test` keep their order; everything else reaches go test unchanged.
		args := append([]string{"test", "-cpuprofile=" + goProfilePath}, opts.Command[2:]...)
		cmd = exec.Command(opts.Command[0], args...)
	} else if isElixir {
		scriptPath := elixirScript
		if !filepath.IsAbs(scriptPath) {
			scriptPath = filepath.Join(repo, scriptPath)
		}
		elixirTracePath = filepath.Join(profDir, "elixir-eprof.txt")
		wrapper := filepath.Join(profDir, "elixir-profile.exs")
		if err := os.WriteFile(wrapper, []byte(elixirProfileWrapper()), 0o644); err != nil {
			return Report{}, err
		}
		args := append([]string{wrapper, scriptPath}, elixirArgs...)
		cmd = exec.Command("elixir", args...)
	} else if isPS {
		scriptPath := psScript
		if !filepath.IsAbs(scriptPath) {
			scriptPath = filepath.Join(repo, scriptPath)
		}
		fns := powershellFunctions(scriptPath)
		if len(fns) == 0 {
			return Report{}, fmt.Errorf("no PowerShell functions found in %s", psScript)
		}
		psTracePath = filepath.Join(profDir, "powershell-profile.log")
		wrapper := filepath.Join(profDir, "powershell-profile.ps1")
		if err := os.WriteFile(wrapper, []byte(powershellProfileWrapper(scriptPath, psTracePath, fns)), 0o644); err != nil {
			return Report{}, err
		}
		args := append([]string{"-NoLogo", "-File", wrapper}, psArgs...)
		cmd = exec.Command(opts.Command[0], args...)
	} else if isBash {
		bashTracePath = filepath.Join(profDir, "bash-profile.trace")
		initPath := filepath.Join(profDir, "bash_profile.sh")
		if err := os.WriteFile(initPath, []byte(bashProfileInit(bashTracePath)), 0o644); err != nil {
			return Report{}, err
		}
		scriptPath := bashScript
		if !filepath.IsAbs(scriptPath) {
			scriptPath = filepath.Join(repo, scriptPath)
		}
		args := append([]string{scriptPath}, bashArgs...)
		cmd = exec.Command("bash", args...)
		cmd.Env = append(os.Environ(), "BASH_ENV="+initPath)
	} else if isSwift || isNative {
		swiftSamplePath = filepath.Join(profDir, "swift-sample.txt")
		script := `"$@" & pid=$!; sleep 1; sample "$pid" 1 -wait -file "$SAMPLE_OUT"; wait $pid`
		args := append([]string{"-c", script, "sh"}, opts.Command...)
		cmd = exec.Command("sh", args...)
		cmd.Env = append(os.Environ(), "SAMPLE_OUT="+swiftSamplePath)
	} else if isDotnet {
		dt := dotnetTrace()
		if dt == "" {
			return Report{}, fmt.Errorf("profiling a C# workload needs dotnet-trace on PATH (or GOLANG_ANYTHING_DOTNET_TRACE): `dotnet tool install --global dotnet-trace`")
		}
		speedPath = filepath.Join(profDir, "workload.speedscope.json")
		traceOut := filepath.Join(profDir, "workload")
		args := append([]string{"collect", "--profile", "dotnet-sampled-thread-time", "--format", "Speedscope",
			"-o", traceOut, "--"}, opts.Command...)
		cmd = exec.Command(dt, args...)
		if root := record.DotnetRoot(); root != "" {
			cmd.Env = append(os.Environ(), "DOTNET_ROOT="+root)
		}
	} else if isPhp {
		wrapper := filepath.Join(profDir, "php_profile.php")
		if err := os.WriteFile(wrapper, []byte(phpProfiler), 0o644); err != nil {
			return Report{}, err
		}
		outPath := filepath.Join(profDir, "php-profile.json")
		args := append([]string{wrapper, outPath, opts.Command[1]}, opts.Command[2:]...)
		cmd = exec.Command(opts.Command[0], args...)
	} else if isJava {
		jfrPath = filepath.Join(profDir, "workload.jfr")
		jargs := append([]string{"-XX:StartFlightRecording=filename=" + jfrPath + ",settings=profile"}, opts.Command[1:]...)
		cmd = exec.Command(opts.Command[0], jargs...)
	} else if isScala {
		jfrPath = filepath.Join(profDir, "workload.jfr")
		cmd = exec.Command(opts.Command[0], scalaProfileArgs(opts.Command, jfrPath)...)
		cmd.Env = append(os.Environ(), record.ScalaEnv()...)
	} else if isRb {
		wrapper := filepath.Join(profDir, "ruby_profile.rb")
		if err := os.WriteFile(wrapper, []byte(rubyProfiler), 0o644); err != nil {
			return Report{}, err
		}
		args := append([]string{wrapper, filepath.Join(profDir, "python-profile.json"), repo, rbScript}, rbArgs...)
		cmd = exec.Command("ruby", args...)
	} else if isLua {
		wrapper := filepath.Join(profDir, "lua_profile.lua")
		if err := os.WriteFile(wrapper, []byte(luaProfiler), 0o644); err != nil {
			return Report{}, err
		}
		scriptPath := luaScript
		if !filepath.IsAbs(scriptPath) {
			scriptPath = filepath.Join(repo, scriptPath)
		}
		interp := "luajit"
		if _, lookErr := exec.LookPath(interp); lookErr != nil {
			interp = "lua"
		}
		args := append([]string{wrapper, filepath.Join(profDir, "lua-profile.json"), scriptPath}, luaArgs...)
		cmd = exec.Command(interp, args...)
	} else if isPy {
		wrapper := filepath.Join(profDir, "python_profile.py")
		if err := os.WriteFile(wrapper, []byte(pythonProfiler), 0o644); err != nil {
			return Report{}, err
		}
		args := append([]string{wrapper, filepath.Join(profDir, "python-profile.json"), script}, scriptArgs...)
		interpreter := "python3"
		if isPythonProgram(opts.Command[0]) {
			interpreter = opts.Command[0]
		}
		cmd = exec.Command(interpreter, args...)
	} else {
		args := append([]string{"--cpu-prof", "--cpu-prof-dir=" + profDir}, opts.NodeArgs...)
		args = append(args, opts.Command...)
		cmd = exec.Command("node", args...)
	}
	cmd.Dir = repo
	if isElixir {
		out, err := os.Create(elixirTracePath)
		if err != nil {
			return Report{}, err
		}
		defer out.Close()
		cmd.Stdout = out
	} else {
		cmd.Stdout = os.Stderr
	}
	cmd.Stderr = os.Stderr
	started := time.Now()
	if err := runWithTimeout(cmd, timeout); err != nil {
		return Report{}, fmt.Errorf("the workload failed: %w", err)
	}
	elapsed := time.Since(started).Seconds()

	var hot []Hot
	var samples int
	var path string
	if isGo {
		profileFile, err := os.Open(goProfilePath)
		if err != nil {
			return Report{}, fmt.Errorf("no Go test CPU profile at %s: %w", goProfilePath, err)
		}
		prof, readErr := readPprof(profileFile)
		closeErr := profileFile.Close()
		if readErr != nil {
			return Report{}, fmt.Errorf("reading the Go test CPU profile %s: %w", goProfilePath, readErr)
		}
		if closeErr != nil {
			return Report{}, closeErr
		}
		rep, err := importedPprof(repo, prof, map[string]bool{"go": true}, true, "")
		if err != nil {
			return Report{}, fmt.Errorf("reading the Go test CPU profile %s: %w", goProfilePath, err)
		}
		rep.Command = opts.Command
		rep.Seconds = elapsed
		rep.Written = goProfilePath
		annotateUnits(repo, &rep, opts.Top)
		return rep, nil
	}
	if isJava || isScala {
		path = jfrPath
		jraw, err := exec.Command("jfr", "print", "--json", "--events", "jdk.ExecutionSample", jfrPath).Output()
		if err != nil {
			return Report{}, fmt.Errorf("reading the JFR recording at %s: %w", jfrPath, err)
		}
		hot, samples, err = summariseJava(jraw)
		if err != nil {
			return Report{}, err
		}
	} else if isDotnet {
		path = speedPath
		raw, err := os.ReadFile(speedPath)
		if err != nil {
			return Report{}, fmt.Errorf("no dotnet-trace speedscope at %s: %w", speedPath, err)
		}
		hot, samples, err = summariseDotnetTrace(raw)
		if err != nil {
			return Report{}, err
		}
	} else if isElixir {
		path = elixirTracePath
		hot, samples = summariseElixir(path)
	} else if isPS {
		path = psTracePath
		hot, samples = summarisePowerShell(path)
	} else if isBash {
		path = bashTracePath
		hot, samples = summariseBash(path, repo)
	} else if isSwift || isNative {
		path = swiftSamplePath
		raw, err := os.ReadFile(path)
		if err != nil {
			return Report{}, fmt.Errorf("no sample at %s: %w", path, err)
		}
		if isNative {
			hot, samples, err = summariseNativeSample(raw, repo)
		} else {
			hot, samples, err = summariseSwiftSample(raw, repo)
		}
		if err != nil {
			return Report{}, err
		}
	} else if isPhp {
		path = filepath.Join(profDir, "php-profile.json")
		raw, err := os.ReadFile(path)
		if err != nil {
			return Report{}, fmt.Errorf("no PHP profile at %s: %w", path, err)
		}
		hot, samples, err = summarisePHP(raw, repo)
		if err != nil {
			return Report{}, err
		}
	} else if isLua {
		path = filepath.Join(profDir, "lua-profile.json")
		rows, err := readPythonProfile(path)
		if err != nil {
			return Report{}, fmt.Errorf("no profile at %s: %w", path, err)
		}
		hot, samples = summarisePython(rows, repo)
	} else if isPy || isRb {
		path = filepath.Join(profDir, "python-profile.json")
		doc, err := readPythonProfileFile(path)
		if err != nil {
			return Report{}, fmt.Errorf("no profile at %s: %w", path, err)
		}
		hot, samples = summarisePython(doc.Rows, repo)
		if isPy {
			n := applyNesting(repo, hot, doc.Graph)
			nesting = &n
		}
	} else {
		files, err := filepath.Glob(filepath.Join(profDir, "*.cpuprofile"))
		if err != nil || len(files) == 0 {
			return Report{}, fmt.Errorf("no .cpuprofile in %s: did the workload start node?", profDir)
		}
		sort.Strings(files)
		path = files[len(files)-1]
		raw, err := os.ReadFile(path)
		if err != nil {
			return Report{}, err
		}
		var prof cpuProfile
		if err := json.Unmarshal(raw, &prof); err != nil {
			return Report{}, fmt.Errorf("%s: %w", path, err)
		}
		hot, samples = summarise(prof, repo)
	}
	rep := Report{Command: opts.Command, Seconds: elapsed, Samples: samples, Hot: hot, Written: path, Nesting: nesting}
	annotateUnits(repo, &rep, opts.Top)
	return rep, nil
}

// annotateUnits links the hot functions to the plan's units. A profiler may name machine-code
// symbols without a source file; those rows are matched by export name before filtering.
func annotateUnits(repo string, rep *Report, top int) {
	plan, err := analyze.Run(repo)
	if err != nil {
		rep.Notes = append(rep.Notes, "could not read the plan: "+err.Error())
		return
	}
	rep.Units = len(plan.Units)
	byUnit := map[string]analyze.Unit{}
	for _, u := range plan.Units {
		byUnit[u.ID] = u
	}
	for i := range rep.Hot {
		unit, ok := byUnit[rep.Hot[i].File]
		if !ok {
			continue
		}
		rep.Hot[i].Unit = unit.ID
		if unit.Status == "keep" {
			rep.Hot[i].Portable = "stays in the original: " + strings.Join(unit.Notes, "; ")
		} else if unit.Bridgeable == 0 {
			rep.Hot[i].Portable = "no export a bridge can carry"
		}
	}
	// C++ symbols have arguments and no source line in sample output; match the function name to a unit
	// export and recover its file/line from the plan.
	byExport := map[string]struct {
		unit analyze.Unit
		line int
	}{}
	for _, u := range plan.Units {
		for _, e := range u.Exports {
			if _, ok := byExport[e.Name]; !ok {
				byExport[e.Name] = struct {
					unit analyze.Unit
					line int
				}{u, e.Line}
			}
		}
	}
	for i := range rep.Hot {
		if rep.Hot[i].File != "" {
			continue
		}
		if e, ok := byExport[rep.Hot[i].Function]; ok {
			rep.Hot[i].File = e.unit.ID
			rep.Hot[i].Line = e.line
		} else {
			// Rust sample symbols are mangled: the export name appears inside the mangled symbol.
			best := ""
			for name := range byExport {
				if strings.Contains(rep.Hot[i].Function, name) && len(name) > len(best) {
					best = name
				}
			}
			if best != "" {
				e := byExport[best]
				rep.Hot[i].File = e.unit.ID
				rep.Hot[i].Line = e.line
			}
		}
	}
	// Java frames name a class, not a file: match "<Class>.java" against the unit whose file has that base name.
	byBase := map[string]analyze.Unit{}
	for _, u := range plan.Units {
		byBase[strings.TrimSuffix(filepath.Base(u.ID), filepath.Ext(u.ID))] = u
	}
	for i := range rep.Hot {
		if rep.Hot[i].Unit != "" {
			continue
		}
		base := strings.TrimSuffix(filepath.Base(rep.Hot[i].File), filepath.Ext(rep.Hot[i].File))
		base = strings.TrimSuffix(base, "$")
		if unit, ok := byBase[base]; ok {
			rep.Hot[i].File = unit.ID
			rep.Hot[i].Unit = unit.ID
			if unit.Status == "keep" {
				rep.Hot[i].Portable = "stays in the original: " + strings.Join(unit.Notes, "; ")
			} else if unit.Bridgeable == 0 {
				rep.Hot[i].Portable = "no export a bridge can carry"
			}
		}
	}
	// Kotlin top-level functions compile into a facade class named after the file: M.kt becomes MKt, and the
	// JFR frame says "MKt.java". Map that back to M.kt; a Kotlin class named like its file already matched
	// byBase above (Foo.java -> Foo.kt).
	byKt := map[string]analyze.Unit{}
	for _, u := range plan.Units {
		if strings.HasSuffix(u.ID, ".kt") {
			byKt[strings.TrimSuffix(filepath.Base(u.ID), ".kt")] = u
		}
	}
	for i := range rep.Hot {
		if rep.Hot[i].Unit != "" {
			continue
		}
		if unit, ok := kotlinFacadeUnit(byKt, rep.Hot[i].File); ok {
			rep.Hot[i].Unit = unit.ID
			if unit.Status == "keep" {
				rep.Hot[i].Portable = "stays in the original: " + strings.Join(unit.Notes, "; ")
			} else if unit.Bridgeable == 0 {
				rep.Hot[i].Portable = "no export a bridge can carry"
			}
		}
	}
	// Rows whose frames could not be mapped to a source file are not actionable.
	kept := rep.Hot[:0]
	for _, h := range rep.Hot {
		if h.File != "" {
			kept = append(kept, h)
		}
	}
	rep.Hot = kept
	if top > 0 && len(rep.Hot) > top {
		rep.Hot = rep.Hot[:top]
	}
}

// kotlinFacadeUnit maps a Kotlin file-facade class frame back to its .kt unit: "MKt.java" -> the unit
// whose base is "M" and whose file ends in .kt.
func kotlinFacadeUnit(byKt map[string]analyze.Unit, file string) (analyze.Unit, bool) {
	base := filepath.Base(file)
	if !strings.HasSuffix(base, "Kt.java") {
		return analyze.Unit{}, false
	}
	u, ok := byKt[strings.TrimSuffix(base, "Kt.java")]
	return u, ok
}

// cpuProfile is the part of the V8 profile format this needs.
type cpuProfile struct {
	Nodes []struct {
		ID        int `json:"id"`
		CallFrame struct {
			FunctionName string `json:"functionName"`
			URL          string `json:"url"`
			LineNumber   int    `json:"lineNumber"`
		} `json:"callFrame"`
		HitCount int `json:"hitCount"`
	} `json:"nodes"`
	Samples []int `json:"samples"`
}

// summarise turns samples into self time per function, keeping only the repository's own code.
func summarise(prof cpuProfile, repo string) ([]Hot, int) {
	byID := map[int]int{}
	for i, n := range prof.Nodes {
		byID[n.ID] = i
	}
	_ = byID
	// Time per sample is not recorded; the profile's samples are the unit, so the share is sample
	// count over total. That is what a person needs: which function owns the run.
	count := map[int]int{}
	for _, id := range prof.Samples {
		if i, ok := byID[id]; ok {
			count[i]++
		}
	}
	total := len(prof.Samples)
	if total == 0 {
		return nil, 0
	}
	merged := map[string]*Hot{}
	for i, n := range prof.Nodes {
		c := count[i]
		if c == 0 {
			continue
		}
		name := n.CallFrame.FunctionName
		if name == "" {
			name = "(top level)"
		}
		url := n.CallFrame.URL
		if strings.HasPrefix(url, "file://") {
			url = strings.TrimPrefix(url, "file://")
		}
		// The runtime's own frames and vm internals are not something a port replaces; an anonymous
		// frame is the module's top level, which has no name to port but is still its code.
		if url == "" || strings.HasPrefix(url, "node:") || strings.HasPrefix(name, "wasm-function") ||
			strings.Contains(url, "/node_modules/") {
			continue
		}
		file := relTo(repo, url)
		if file == "<outside>" {
			// The workload can be a script somewhere else; frames from it are not code this repo owns, the
			// same rule the Python summariser applies. Keeping them made a noop script show up as "(top level)".
			continue
		}
		line := n.CallFrame.LineNumber + 1
		if !strings.HasPrefix(url, "node:") {
			if abs, err := filepath.Abs(url); err == nil {
				if sm, smErr := sourcemap.ForScript(abs); smErr == nil && sm != nil {
					if orig := sm.Original(n.CallFrame.LineNumber, 0); orig != nil {
						if mappedFile := relTo(repo, orig.File); mappedFile != "<outside>" {
							file = mappedFile
							line = orig.Line + 1
						}
					}
				}
			}
		}
		key := name + "|" + file
		h, ok := merged[key]
		if !ok {
			h = &Hot{Function: name, File: file, Line: line}
			merged[key] = h
		}
		h.Share += float64(c) / float64(total) * 100
	}
	out := make([]Hot, 0, len(merged))
	for _, h := range merged {
		out = append(out, *h)
	}
	sortHot(out)
	return out, total
}

// sortHot orders hot functions by share, then by name, so two runs print the same order for ties.
func sortHot(out []Hot) {
	sort.Slice(out, func(i, j int) bool {
		if out[i].Share != out[j].Share {
			return out[i].Share > out[j].Share
		}
		return out[i].Function < out[j].Function
	})
}

// relTo keeps a path relative when it is inside the repository, and says `<outside>` otherwise.
//
// Both sides are resolved through symlinks first: on macOS /tmp is a link to /private/tmp, and the
// profiler reports the resolved path while the caller passed the other one.
func relTo(repo, path string) string {
	root := realish(repo)
	abs := realish(path)
	rel, err := filepath.Rel(root, abs)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "<outside>"
	}
	return filepath.ToSlash(rel)
}

// realish resolves symlinks in the longest prefix that exists: a profile can name a file that was
// deleted since, and /tmp is a link to /private/tmp on macOS, so both sides must be resolved the same
// way or the comparison is meaningless.
func realish(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	var tail []string
	current := abs
	for {
		parent := filepath.Dir(current)
		if parent == current {
			return abs
		}
		tail = append([]string{filepath.Base(current)}, tail...)
		if real, err := filepath.EvalSymlinks(parent); err == nil {
			return filepath.Join(append([]string{real}, tail...)...)
		}
		current = parent
	}
}

// runWithTimeout runs a command and kills it when the workload never finishes.
func runWithTimeout(cmd *exec.Cmd, timeout time.Duration) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-time.After(timeout):
		_ = cmd.Process.Kill()
		<-done
		return fmt.Errorf("the workload did not finish in %s", timeout)
	case err := <-done:
		return err
	}
}

// Markdown is the table `profile` prints.
func (r Report) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d samples over %.2fs: `%s`\n\n", r.Samples, r.Seconds, strings.Join(r.Command, " "))
	if r.Pprof != nil {
		fmt.Fprintf(&b, "Sampled CPU: %.1f ms total; %.1f%% in the repository's own code.\n", r.TotalMS, r.RepoPct)
		if r.Pprof.DurationMS != nil {
			fmt.Fprintf(&b, "Recorded wall duration %.1f ms.\n", *r.Pprof.DurationMS)
		}
		b.WriteString("\n")
	}
	if len(r.Hot) == 0 {
		b.WriteString("Nothing in the repository ran: the workload never reached its own code.\n")
		for _, n := range r.Notes {
			fmt.Fprintf(&b, "note: %s\n", n)
		}
		return b.String()
	}
	if r.Pprof != nil {
		b.WriteString("| Function | Where | Total | Self | Unit | Port? |\n| --- | --- | ---: | ---: | --- | --- |\n")
	} else {
		b.WriteString("| Function | Where | Share | Unit | Port? |\n| --- | --- | ---: | --- | --- |\n")
	}
	for _, h := range r.Hot {
		port := "yes"
		switch {
		case h.Portable != "":
			port = h.Portable
		case h.Unit == "":
			port = "not part of a unit"
		}
		if r.Pprof != nil {
			fmt.Fprintf(&b, "| `%s` | `%s:%d` | %.1f%% (%.1f ms) | %.1f ms | %s | %s |\n",
				h.Function, h.File, h.Line, h.TotalPct, h.TotalMS, h.SelfMS, orDash(h.Unit), esc(port))
		} else {
			fmt.Fprintf(&b, "| `%s` | `%s:%d` | %.1f%% | %s | %s |\n",
				h.Function, h.File, h.Line, h.Share, orDash(h.Unit), esc(port))
		}
	}
	if r.Nesting != nil {
		if r.Nesting.Status == nestingComplete {
			for _, h := range r.Hot {
				if len(h.Above) == 0 {
					continue
				}
				above := make([]string, 0, len(h.Above))
				for _, a := range h.Above {
					above = append(above, fmt.Sprintf("`%s` (%s:%d)", a.Function, a.File, a.Line))
				}
				fmt.Fprintf(&b, "\nHot path: `%s` is under %s.\n", h.Function, strings.Join(above, ", "))
			}
		} else if r.Nesting.Reason != "" {
			fmt.Fprintf(&b, "\nHot-path nesting is unproven: %s\n", esc(r.Nesting.Reason))
		}
	}
	for _, n := range r.Notes {
		fmt.Fprintf(&b, "note: %s\n", n)
	}
	fmt.Fprintf(&b, "\nProfile kept at `%s`.\n", r.Written)
	return b.String()
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return "`" + s + "`"
}

func esc(s string) string { return strings.ReplaceAll(s, "|", "\\|") }
