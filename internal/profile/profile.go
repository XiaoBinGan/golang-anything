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
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/record"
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

// ProfileSchema is the report schema shared with rust-anything. New fields are additive so
// existing JSON consumers keep their shape.
//
// The upstream Hot fields keep their names and types (`name`, `unit`, `portable` as a bool,
// `self_ms`, `total_ms`, ...). Go intentionally extends the report with `share`, `above`,
// `blocked_pct`, `portable_reason` (the human-readable why behind `portable`), child-process and
// source-map sections, hot-path nesting, and notes. Go also profiles more live languages than
// upstream (C#, PHP, Kotlin, PowerShell, Swift, Bash, Lua, Elixir, Scala, .NET) and bounds every
// live run and hotpath replay with --timeout.
const ProfileSchema = "rust-anything/profile@1"

// Compiled is one repository function a decorator already compiles to machine code.
type Compiled struct {
	Name string `json:"name"`
	File string `json:"file"`
	Line int    `json:"line"`
	By   string `json:"by"`
}

// ChildProcess is one hot function's measured wait on a synchronous child process. Command is
// empty when the source does not name the program literally.
type ChildProcess struct {
	Command  string  `json:"command,omitempty"`
	File     string  `json:"file"`
	Line     int     `json:"line"`
	Function string  `json:"function"`
	MS       float64 `json:"ms"`
	Share    float64 `json:"share"`
}

// Hot is one function's share of the run.
type Hot struct {
	Function          string   `json:"name"`
	File              string   `json:"file"`
	Line              int      `json:"line"`
	SelfMS            float64  `json:"self_ms,omitempty"`
	TotalMS           float64  `json:"total_ms,omitempty"`    // inclusive time, when the profiler reports it
	TotalPct          float64  `json:"total_pct,omitempty"`   // inclusive share of the whole run, when measurable
	Ceiling           *float64 `json:"ceiling,omitempty"`     // Amdahl upper bound, with waits left in place
	Calls             int64    `json:"calls,omitempty"`       // calls, when the profiler counts them
	NsPerCall         *float64 `json:"ns_per_call,omitempty"` // inclusive nanoseconds per recorded call
	Share             float64  `json:"share"`                 // self share of the whole run
	Callers           []Caller `json:"callers,omitempty"`
	Above             []Above  `json:"above,omitempty"`       // hot ancestors proven by a complete call graph
	ChildPct          *float64 `json:"child_pct,omitempty"`   // share of inclusive time waiting on child processes or blocked calls (upstream's combined wait share)
	BlockedPct        *float64 `json:"blocked_pct,omitempty"` // diagnostic subset of ChildPct spent in sleeps, locks or blocked reads
	Exported          bool     `json:"exported,omitempty"`
	Params            []string `json:"params,omitempty"`
	Batch             string   `json:"batch,omitempty"`   // function:param for a batch bridge when the caller loops over items
	JsOnly            string   `json:"js_only,omitempty"` // why bridge keeps the export in the source language
	ProfileSeparately bool     `json:"profile_separately,omitempty"`
	Unit              string   `json:"unit,omitempty"`
	Portable          bool     `json:"portable"`                  // upstream: the unit exists and is neither keep nor blocked
	PortableReason    string   `json:"portable_reason,omitempty"` // why this row cannot be ported, when it cannot
	Advice            string   `json:"advice,omitempty"`          // the next step for this row, when the run supports one

	// Measured wait components that the advice needs but the JSON report does not expose
	// separately. ChildPct is the combined share (child waits plus blocked calls), as upstream
	// serializes it; BlockedPct names the subset spent in sleeps, locks and blocked reads.
	spawnMS         float64
	waitsMS         float64
	blockedMS       float64
	uncertainPoolMS float64
	handsOff        bool
}

// Report is what a profile run found.
type Report struct {
	Schema         string         `json:"schema,omitempty"`
	Language       string         `json:"language,omitempty"`
	Command        []string       `json:"command"`
	Seconds        float64        `json:"seconds"`
	TotalMS        float64        `json:"total_ms,omitempty"` // whole measured run, including code outside the repository
	RepoPct        float64        `json:"repo_pct,omitempty"` // share of self time in the repository's own code
	Samples        int            `json:"samples"`
	Hot            []Hot          `json:"hot"`
	Compiled       []Compiled     `json:"compiled,omitempty"` // functions decorators already compile to machine code
	ChildProcesses []ChildProcess `json:"child_processes,omitempty"`
	Units          int            `json:"units"`
	Written        string         `json:"cpuprofile"`
	Nesting        *Nesting       `json:"nesting,omitempty"`     // whether Hot.Above is proven by the run's call graph
	Pprof          *PprofInfo     `json:"pprof,omitempty"`       // present for an imported pprof CPU profile
	SourceMaps     []ScriptMap    `json:"source_maps,omitempty"` // compiled JS functions moved to the sources their maps name
	ChildPct       float64        `json:"child_pct,omitempty"`   // percent of the whole run waiting on synchronous child processes
	Notes          []string       `json:"notes,omitempty"`
}

// PprofInfo describes the sample semantics and limits of an offline pprof import.
type PprofInfo struct {
	DurationMS *float64 `json:"duration_ms"`
	SampleType string   `json:"sample_type"`
	Warnings   []string `json:"warnings"`
}

// ChildAdvice is what to do instead of porting when most of the time goes to waiting on
// child processes: the same work in the target language still waits.
const ChildAdvice = "Porting code will not speed this up: keep one long-lived process open, batch the commands, or call the API directly."

// Upstream's run-length thresholds: a run shorter than MinRunMS, or a function under 5% of the
// run, is too noisy to call hot. Sampled offline profiles use a distinct message because they do
// not measure a live workload's wall-clock run.
const (
	profileShortRunMS  = 300.0
	profileMinRunMS    = 100.0
	profileMinSharePct = 5.0
)

// MostlyWaits reports whether most of the function's inclusive time is spent waiting on
// synchronous child processes or blocked calls (ChildPct is the combined wait share). Such a
// function is not a useful port target.
func (h Hot) MostlyWaits() bool {
	return h.ChildPct != nil && *h.ChildPct >= 50
}

// MostlyBlocked reports whether most of the function's inclusive time is spent in sleeps,
// blocked reads, locks, queues or threads. Porting does not remove that wait.
func (h Hot) MostlyBlocked() bool {
	return h.BlockedPct != nil && *h.BlockedPct >= 50
}

// ChildSummary describes the share of the whole run spent waiting on synchronous child
// processes, or returns an empty string when that share is below one percent. When the profile
// names a wait site, the busiest command or function is included as upstream's report does.
func (r Report) ChildSummary() string {
	if r.ChildPct < 1 {
		return ""
	}
	if len(r.ChildProcesses) == 0 {
		return fmt.Sprintf("%.0f%% of the run waits on child processes.", r.ChildPct)
	}
	top := r.ChildProcesses[0]
	from := fmt.Sprintf("from `%s` at `%s:%d`", top.Function, top.File, top.Line)
	if top.Command != "" {
		from = fmt.Sprintf("`%s` from `%s:%d`", top.Command, top.File, top.Line)
	}
	mostly := ""
	if len(r.ChildProcesses) > 1 {
		mostly = "mostly "
	}
	return fmt.Sprintf("%.0f%% of the run waits on child processes (%s%s).", r.ChildPct, mostly, from)
}

// childWaitNotes warns when hot functions mostly wait on child processes, taking at most three
// names so a long report stays readable.
func childWaitNotes(hot []Hot) []string {
	var names []string
	for _, h := range hot {
		if h.MostlyWaits() {
			names = append(names, "`"+h.Function+"`")
		}
	}
	if len(names) == 0 {
		return nil
	}
	if len(names) > 3 {
		names = names[:3]
	}
	return []string{fmt.Sprintf("Most of the time of %s goes to waiting (child processes, sleeps, blocked reads, locks, queues): porting does not shorten a wait.", strings.Join(names, ", "))}
}

// goTestWorkload recognizes the live Go runner. Go has no profiler to attach from outside, so
// the workload must be `go test`; the runner inserts -cpuprofile before the other test arguments.
// repoProfileLanguage is the repository's analyzed language, used only when the workload command
// names no profiler of its own (upstream's Lang::for_workload fallback).
func repoProfileLanguage(repo string) string {
	plan, err := analyze.Run(repo)
	if err != nil {
		return ""
	}
	return plan.Language
}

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
	// Upstream picks the profiler from the repository's language when the command names none.
	// Go profiles more languages than upstream, but Python and Go still need a specific command
	// shape, so the same fallback returns the hint that names the subcommand and repository.
	if !isGo && !isPy && !isRb && !isLua && !isBash && !isElixir && !isPS && !isJava && !isScala && !isDotnet && !isPhp && !isSwift && !isNative {
		switch repoProfileLanguage(repo) {
		case "python":
			return Report{}, fmt.Errorf("for Python, give the interpreter and script: `golang-anything profile %s -- python3 bench.py`", repo)
		case "go":
			return Report{}, fmt.Errorf("for Go, profile a benchmark or test: `golang-anything profile %s -- go test -run XXX -bench . ./pkg` (Go profiles only from inside the process; the runner adds -cpuprofile)", repo)
		}
	}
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
	var sourceMaps []ScriptMap
	var childProcesses []ChildProcess
	var childPct float64
	liveMS := 0.0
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
		rep.Notes = append(rep.Notes, childWaitNotes(rep.Hot)...)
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
		if isPy {
			summary := summarisePythonProfile(doc.Rows, repo, elapsed*1000)
			hot, samples = summary.Hot, summary.Samples
			childPct, childProcesses = summary.ChildPct, summary.ChildProcesses
			liveMS = elapsed * 1000
			n := applyNesting(repo, hot, doc.Graph)
			nesting = &n
		} else {
			hot, samples = summarisePython(doc.Rows, repo)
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
		var prof nodeCPUProfile
		if err := json.Unmarshal(raw, &prof); err != nil {
			return Report{}, fmt.Errorf("%s: %w", path, err)
		}
		hot, samples, sourceMaps, childPct, childProcesses = summariseMappedDetails(prof, repo)
		liveMS = elapsed * 1000
	}
	rep := Report{Command: opts.Command, Seconds: elapsed, Samples: samples, Hot: hot, Written: path, Nesting: nesting, SourceMaps: sourceMaps, ChildPct: childPct, ChildProcesses: childProcesses}
	if liveMS > 0 {
		rep.TotalMS = liveMS
		repoSelf := 0.0
		for _, h := range hot {
			repoSelf += h.SelfMS
		}
		if repoSelf > 0 {
			rep.RepoPct = math.Min(100, 100*repoSelf/liveMS)
		}
	}
	rep.Notes = append(rep.Notes, sourceMapNotes(sourceMaps)...)
	annotateUnits(repo, &rep, opts.Top)
	rep.Notes = append(rep.Notes, childWaitNotes(rep.Hot)...)
	return rep, nil
}

// annotateUnits links the hot functions to the plan's units. A profiler may name machine-code
// symbols without a source file; those rows are matched by export name before filtering.
func annotateUnits(repo string, rep *Report, top int) {
	if rep.Schema == "" {
		rep.Schema = ProfileSchema
	}
	plan, err := analyze.Run(repo)
	if err != nil {
		rep.Notes = append(rep.Notes, "could not read the plan: "+err.Error())
		return
	}
	rep.Language = plan.Language
	rep.Units = len(plan.Units)
	if len(rep.Compiled) == 0 {
		rep.Compiled = profileCompiled(repo, plan)
	}
	byUnit := map[string]analyze.Unit{}
	for _, u := range plan.Units {
		byUnit[u.ID] = u
	}
	// A Go unit is a package directory and a merged unit can own several files. Index every
	// file, first unit wins, so a frame in a secondary file is still attributed to its unit.
	byFile := map[string]analyze.Unit{}
	for _, u := range plan.Units {
		for _, file := range u.Files {
			if _, ok := byFile[file]; !ok {
				byFile[file] = u
			}
		}
	}
	for _, u := range plan.Units {
		if _, ok := byFile[u.ID]; !ok {
			byFile[u.ID] = u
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
		}
	}
	// Resolve ownership after every symbol/class mapping, then explain portability and the
	// next step from the same unit and export facts.
	for i := range rep.Hot {
		h := &rep.Hot[i]
		if h.File != "" && h.Unit == "" {
			if unit, ok := byFile[h.File]; ok {
				h.Unit = unit.ID
			}
		}
		unit, ok := byUnit[h.Unit]
		if !ok {
			continue
		}
		h.Portable, h.PortableReason = profilePortability(unit)
		if h.Calls > 0 && h.TotalMS > 0 {
			ns := h.TotalMS * 1e6 / float64(h.Calls)
			h.NsPerCall = &ns
		}
		if e, ok := profileExport(unit, h.Function, h.Line); ok {
			h.Exported = true
			h.Params = make([]string, 0, len(e.Params))
			for _, p := range e.Params {
				h.Params = append(h.Params, p.Name)
			}
			if rep.Language == "typescript" || rep.Language == "javascript" {
				h.JsOnly = e.Blocked
			}
		}
		h.Advice = profileAdviceWithRun(byFile, unit, h, rep.Pprof != nil, rep.Seconds*1000, len(rep.Command) > 0)
		if profileShouldBatch(h, len(rep.Command) > 0) {
			if batch := profileBatchParam(repo, h); batch != "" {
				h.Batch = batch
				h.Advice = profileBatchAdvice(byFile, h, unit)
			}
		}
		if advice := compiledAdvice(repo, h, rep.Compiled); advice != "" && !h.ProfileSeparately {
			h.Advice = advice
		}
	}
	for i := range rep.Hot {
		h := &rep.Hot[i]
		// ChildPct is the combined wait share (child processes, sleeps, locks and blocked reads),
		// as upstream writes it. BlockedPct is a diagnostic subset and must not be added twice.
		h.Ceiling = profileCeiling(h.TotalPct, h.ChildPct)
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

// profilePortability mirrors upstream's `portable` flag: a unit that exists and is neither keep
// nor blocked may move, even when it has no bridgeable export. The explanation stays separate so
// Go's Markdown keeps telling the reader why a row is not a port target.
func profilePortability(u analyze.Unit) (bool, string) {
	portable := u.Status != "keep" && u.Status != "blocked"
	return portable, profilePortableReason(u)
}

// profilePortableReason keeps the report's existing explanation shape: empty means the unit may
// move, while keep/blocked units and units with no bridgeable export say why they stay.
func profilePortableReason(u analyze.Unit) string {
	if u.Status == "keep" || u.Status == "blocked" {
		reason := "stays in the original"
		if len(u.Notes) > 0 {
			reason += ": " + strings.Join(u.Notes, "; ")
		}
		return reason
	}
	if u.Bridgeable == 0 {
		return "no export a bridge can carry"
	}
	return ""
}

func isProfileTopLevel(name string, line int) bool {
	return name == "<module>" || (line == 1 && strings.HasPrefix(name, "(anonymous)"))
}

// profileExport finds the exported function matching a frame, preferring the exact line when a
// unit has several definitions with the same name.
func profileExport(u analyze.Unit, name string, line int) (analyze.Export, bool) {
	var fallback *analyze.Export
	for i := range u.Exports {
		e := &u.Exports[i]
		if e.Name != name {
			continue
		}
		if e.Line == line {
			return *e, true
		}
		if fallback == nil {
			fallback = e
		}
	}
	if fallback != nil {
		return *fallback, true
	}
	return analyze.Export{}, false
}

// profileCallerAdvice turns a sampled caller edge into a porting suggestion only when the caller
// owns at least half of the callee's inclusive time and can cross the bridge itself. Keeping the
// caller's own share separate avoids blaming one of several callers for a shared callee.
func profileCallerAdvice(byFile map[string]analyze.Unit, h *Hot) string {
	if len(h.Callers) == 0 || h.TotalMS <= 0 {
		return ""
	}
	c := h.Callers[0]
	if c.Function == "" || c.Function == h.Function || strings.HasPrefix(c.Function, "(anonymous)") ||
		isProfileTopLevel(c.Function, c.Line) || c.TotalMS < 0.5*h.TotalMS {
		return ""
	}
	u, ok := byFile[c.File]
	if !ok {
		return ""
	}
	if profilePortableReason(u) != "" {
		return ""
	}
	if e, ok := profileExport(u, c.Function, c.Line); !ok || e.Blocked != "" {
		return ""
	}
	return fmt.Sprintf("Mostly called by `%s` (`%s:%d`): port `%s` together with `%s`, so one call into Go does the whole loop.",
		c.Function, c.File, c.Line, c.Function, h.Function)
}

// profileAdvice ports the bounded advice path from upstream's report_analyzed: unit ownership first,
// then the caller that pays for most of the function, then whether the export can cross the bridge.
// Sampled CPU reports use a distinct sentence because they have no call counts or wall-clock waits.
func profileAdvice(byFile map[string]analyze.Unit, unit analyze.Unit, h *Hot, sampled bool) string {
	return profileAdviceWithRun(byFile, unit, h, sampled, 0, false)
}

// profileAdviceWithRun is profileAdvice plus the live-run noise check from upstream's port_it:
// when a command actually ran and its measured time is available, a run under 100 ms or an
// export under 5% of the run is not strong enough to recommend a port without a longer sample.
func profileAdviceWithRun(byFile map[string]analyze.Unit, unit analyze.Unit, h *Hot, sampled bool, runMS float64, hasCommand bool) string {
	h.ProfileSeparately = false
	if h.MostlyBlocked() {
		return fmt.Sprintf("Hot, but %.0f%% of its time is spent waiting (a sleep, a blocked read, a lock, a queue or a thread): porting will not shorten a wait. Look at what it waits for.", *h.BlockedPct)
	}
	if h.MostlyWaits() {
		return fmt.Sprintf("Hot, but %.0f%% of its time waits on child processes. %s", *h.ChildPct, ChildAdvice)
	}
	if h.uncertainPoolMS > 0 && h.waitsMS+h.blockedMS+h.uncertainPoolMS >= 0.5*h.TotalMS {
		h.ProfileSeparately = true
		return "Several callers share Pool.map. cProfile combines their input preparation and worker waits. Profile this caller separately before deciding what to port."
	}
	if h.handsOff && h.SelfMS < 0.5*h.TotalMS {
		h.ProfileSeparately = true
		return "Hot, but most of its time is spent handing work to threads or a pool, and what runs there is not in this profile: profile the workers (a run of the function they call), or port what they call."
	}
	if isProfileTopLevel(h.Function, h.Line) {
		return "The file's top level: nothing calls it and there is nothing to port. See the functions it calls."
	}
	if unit.Status == "keep" || unit.Status == "blocked" || unit.Bridgeable == 0 {
		return fmt.Sprintf("Hot, but `%s` must stay in the source language (see `golang-anything analyze`).", unit.ID)
	}
	if advice := profileCallerAdvice(byFile, h); advice != "" {
		return advice
	}
	e, ok := profileExport(unit, h.Function, h.Line)
	if !ok {
		return fmt.Sprintf("Hot inside `%s`: port the exported function that calls it, with it.", unit.ID)
	}
	if e.Blocked != "" {
		return fmt.Sprintf("Hot, but `bridge` keeps `%s` in the source language: %s.", h.Function, e.Blocked)
	}
	pct := h.TotalPct
	if pct == 0 {
		pct = h.Share
	}
	if sampled {
		return fmt.Sprintf("`%s` accounts for %.0f%% of sampled CPU time. Check that the export represents your workload before trying `golang-anything bridge %s`.",
			h.Function, pct, unit.ID)
	}
	if hasCommand && runMS > 0 && (runMS < profileMinRunMS || pct < profileMinSharePct) {
		return fmt.Sprintf("Too little to call hot: %.0f%% of a %.0f ms run. Profile a longer workload (loop it, or give it a bigger input) before porting `%s`; if it still stands out, `golang-anything bridge %s`.",
			pct, runMS, h.Function, unit.ID)
	}
	return fmt.Sprintf("Hot and exported by `%s`: port it (`golang-anything bridge %s`), then check `golang-anything bench`.",
		unit.ID, unit.ID)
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
			ColumnNumber int    `json:"columnNumber"`
		} `json:"callFrame"`
		HitCount int `json:"hitCount"`
	} `json:"nodes"`
	Samples []int `json:"samples"`
}

// summarise turns samples into self time per function, keeping only the repository's own code.
// The two-value form stays for callers that only need the rows; Run also uses the source maps.
func summarise(prof cpuProfile, repo string) ([]Hot, int) {
	hot, samples, _ := summariseMapped(prof, repo)
	return hot, samples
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
	writeChildProcesses := func() {
		if summary := r.ChildSummary(); summary != "" {
			fmt.Fprintf(&b, "\n## Child processes\n\n%s %s\n", summary, ChildAdvice)
		}
		if len(r.ChildProcesses) > 0 {
			b.WriteString("\n| Command | Called from | Time |\n| --- | --- | ---: |\n")
			for _, c := range r.ChildProcesses {
				command := "-"
				if c.Command != "" {
					command = "`" + c.Command + "`"
				}
				fmt.Fprintf(&b, "| %s | `%s` (`%s:%d`) | %.0f%% (%.0f ms) |\n",
					command, c.Function, c.File, c.Line, c.Share, c.MS)
			}
		}
	}
	if len(r.Hot) == 0 {
		if r.Pprof != nil && r.TotalMS > 0 {
			b.WriteString("No hot function to port: no sampled function reached 1% of CPU time in the repository's own code.\n")
		} else {
			b.WriteString("Nothing in the repository ran: the workload never reached its own code.\n")
		}
		writeChildProcesses()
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
		case h.PortableReason != "":
			port = h.PortableReason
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
	if line := profileCeilingLine(r.Hot); line != "" {
		fmt.Fprintf(&b, "\n%s\n", line)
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
	writeChildProcesses()
	var advice strings.Builder
	seen := map[string]bool{}
	for _, h := range r.Hot {
		if h.Unit == "" || h.Advice == "" || isProfileTopLevel(h.Function, h.Line) {
			continue
		}
		key := fmt.Sprintf("%s\x00%d\x00%s", h.File, h.Line, h.Function)
		if seen[key] {
			continue
		}
		seen[key] = true
		pct := h.TotalPct
		if pct == 0 {
			pct = h.Share
		}
		fmt.Fprintf(&advice, "- **`%s`** (`%s:%d`) (%.0f%%): %s\n", h.Function, h.File, h.Line, pct, esc(h.Advice))
	}
	if advice.Len() > 0 {
		b.WriteString("\n## What to port\n\n")
		b.WriteString(advice.String())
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
