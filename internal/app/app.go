// Package app records what a whole program does and replays any build against it.
//
// `record` and `diff` prove one unit; this proves the program from the outside: run it with the same
// arguments, the same stdin and the same environment, twice, and keep what it wrote. A replay then
// says whether another build — a rewrite, a Go front door — behaves the same.
//
// The cases are JSON, not a bespoke test format: argv, stdin, env in; stdout, stderr, exit out. A
// person can read them, edit them and add the one invocation that broke production.
package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/effects"
)

// Dir is where a repository's app cases live.
const Dir = "golang-anything-cases"

// ReportFile is the replay report written below the resolved cases directory.
const ReportFile = "replay-report.md"

// Case is one invocation and what it did.
type Case struct {
	Name   string            `json:"name"`
	Argv   []string          `json:"argv"`
	Stdin  string            `json:"stdin,omitempty"`
	Env    map[string]string `json:"env,omitempty"`
	Exit   int               `json:"exit"`
	Stdout string            `json:"stdout,omitempty"`
	Stderr string            `json:"stderr,omitempty"`
	// Noisy marks a case whose output is not stable between runs (a timestamp, a pid): replay checks
	// the exit code only, and says so.
	Noisy bool `json:"noisy,omitempty"`
}

// Default is the set every CLI has: asking for help, asking for a version, and saying nothing.
var Default = [][]string{
	{"--help"},
	{"--version"},
	{},
}

// Options is one recording run.
type Options struct {
	Repo string
	// Command is the program: a path, or a name on PATH.
	Command string
	// Args are appended to every case, for a program that needs a subcommand prefix.
	Args []string
	// Extra cases come from a JSONL file of `{"name":…, "argv":[…], "stdin":…}`.
	Inputs string
	// Runs is how many times each case runs to notice output that is not stable.
	Runs int
	// Timeout bounds one run.
	Timeout time.Duration
	// Aliases are paths that mean "the program" in the recorded output: a front door passes a
	// fallback through to the original, which prints its own path, and the recording has <prog>.
	Aliases []string
	// Case replays only the recorded case with this exact name. Empty replays every case.
	Case string
	// Redact writes and returns failures as shapes only: case names are hashed
	// and the reason keeps only its category, never an output or argument.
	Redact bool
	// Effects is the invocation's effect configuration. Record merges it with
	// the saved effects object and saves the result when it is non-nil.
	Effects *effects.EffectsConfig
	// Name, Normalize, Stderr and ErrorBodies override the saved recording
	// configuration when non-empty; Record saves them with the cases so replay
	// and the helpers read the same settings.
	Name        string
	Normalize   []string
	Stderr      string
	ErrorBodies string
	// HTTP carries the server-mode record flags. A nil value keeps the saved
	// mode; a non-nil value may switch between CLI and server recording.
	HTTP *HTTPRecordFlags
	// FloatTolerance sets the numeric comparison tolerance for this and later replays; zero
	// removes it. FloatFiles names raw-float files compared within that tolerance (PATH=f32le
	// or PATH=f64le).
	FloatTolerance *float64
	FloatFiles     []string
	// Sandbox runs the original inside the host sandbox while recording: no
	// network, its repository read-only, and CPU and (on Linux) memory limits,
	// with its scratch and runtime cache folders writable. Replay and the
	// recorder's own work stay outside the sandbox.
	Sandbox bool
}

// Outcome is what a record or replay produced.
type Outcome struct {
	Cases   int      `json:"cases"`
	Passed  int      `json:"passed"`
	Failed  []string `json:"failed,omitempty"`
	Dir     string   `json:"dir"`
	Notes   []string `json:"notes,omitempty"`
	Seconds float64  `json:"seconds"`
}

// Record runs the program on the cases and stores them under <repo>/golang-anything-cases/.
func Record(opts Options) (Outcome, error) {
	repo, err := filepath.Abs(opts.Repo)
	if err != nil {
		return Outcome{}, err
	}
	config, err := LoadConfig(repo)
	if err != nil {
		return Outcome{}, err
	}
	savedEffects, err := config.EffectSettings()
	if err != nil {
		return Outcome{}, err
	}
	effectConfig := effects.Merge(savedEffects, opts.Effects)
	if err := checkDumped(effectConfig); err != nil {
		return Outcome{}, err
	}
	httpConfig, err := mergeHTTPRecordConfig(config, opts.HTTP)
	if err != nil {
		return Outcome{}, err
	}
	if httpConfig != nil {
		return recordHTTPMode(repo, config, opts, effectConfig, httpConfig, opts.HTTP)
	}
	if opts.HTTP != nil {
		if config == nil {
			fresh := NewConfig(filepath.Base(repo))
			config = &fresh
		}
		config.HTTP = nil
		if opts.HTTP.NoFresh {
			config.Fresh = nil
		} else if opts.HTTP.Fresh != nil {
			config.Fresh = append([]string{}, opts.HTTP.Fresh...)
		}
	}
	command, runArgs := config.RunCommand(opts.Command, opts.Args)
	saveSettings := false
	if opts.Name != "" || len(opts.Normalize) > 0 || opts.Stderr != "" || opts.ErrorBodies != "" || opts.FloatTolerance != nil || len(opts.FloatFiles) > 0 {
		if config == nil {
			fresh := NewConfig(filepath.Base(repo))
			fresh.Run = append([]string{command}, runArgs...)
			config = &fresh
		} else {
			copied := *config
			config = &copied
		}
		if opts.Name != "" {
			config.Name = opts.Name
		}
		config.Normalize = append(config.Normalize, opts.Normalize...)
		if opts.Stderr != "" {
			mode, err := ParseErrorText(opts.Stderr)
			if err != nil {
				return Outcome{}, fmt.Errorf("stderr: %w", err)
			}
			config.Stderr = mode
		}
		if opts.ErrorBodies != "" {
			mode, err := ParseErrorText(opts.ErrorBodies)
			if err != nil {
				return Outcome{}, fmt.Errorf("error_bodies: %w", err)
			}
			config.ErrorBodies = mode
		}
		if opts.FloatTolerance != nil {
			if *opts.FloatTolerance > 0 {
				value := *opts.FloatTolerance
				config.FloatTolerance = &value
			} else {
				config.FloatTolerance = nil
			}
		}
		if len(opts.FloatFiles) > 0 {
			if config.FloatFiles == nil {
				config.FloatFiles = map[string]string{}
			}
			for _, spec := range opts.FloatFiles {
				path, format, ok := strings.Cut(spec, "=")
				if !ok || path == "" || (format != "f32le" && format != "f64le") {
					return Outcome{}, fmt.Errorf("float_files: %q is not PATH=f32le or PATH=f64le", spec)
				}
				config.FloatFiles[path] = format
			}
		}
		saveSettings = true
	}
	normalizer, err := NewOutputNormalizer(config)
	if err != nil {
		return Outcome{}, err
	}
	timeout := config.Timeout(opts.Timeout)
	bin, err := resolve(command)
	if err != nil {
		return Outcome{}, err
	}
	dir := CasesDir(repo)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Outcome{}, err
	}
	argvs := append([][]string{}, Default...)
	var names []string
	for _, a := range Default {
		names = append(names, nameOf(a))
	}
	if opts.Inputs != "" {
		extra, err := readInputs(opts.Inputs)
		if err != nil {
			return Outcome{}, err
		}
		for _, c := range extra {
			argvs = append(argvs, c.Argv)
			names = append(names, c.Name)
		}
	}

	started := time.Now()
	runs := opts.Runs
	if runs < 2 {
		runs = 2 // twice: the second run is what says whether the output is stable
	}
	out := Outcome{Dir: dir}
	var cases []Case
	effectTexts := map[string][]byte{}
	var probes []dumpProbe
	for i, argv := range argvs {
		full := append(append([]string{}, runArgs...), argv...)
		var first Case
		var firstEffects []byte
		stable := true
		for run := 0; run < runs; run++ {
			runEffects := effectConfig
			if run == 0 {
				runEffects = withProbe(effectConfig)
			}
			var sandbox *appSandbox
			if opts.Sandbox {
				sandbox = &appSandbox{Repo: repo, Loopback: effectConfig != nil}
			}
			c, captured, err := runCaseWithEffects(bin, full, Case{Name: names[i]}, timeout, runEffects, repo, normalizer, sandbox)
			if err != nil {
				return Outcome{}, err
			}
			if captured != nil {
				if failure, failed := effects.DumpFailure(captured.text); failed {
					return Outcome{}, fmt.Errorf("case %s: --db-dump failed while recording (%s): fix the command, since a failed dump would be recorded as the database state to match",
						names[i], strings.TrimSuffix(strings.TrimPrefix(failure, "(db dump failed: "), ")"))
				}
			}
			if run == 0 {
				first = c
				if captured != nil {
					firstEffects = captured.text
					probes = append(probes, captured.probes...)
				}
				continue
			}
			if normalizer.Apply(c.Stdout) != normalizer.Apply(first.Stdout) ||
				normalizer.Apply(c.Stderr) != normalizer.Apply(first.Stderr) || c.Exit != first.Exit {
				stable = false
			}
			gotEffects, wantEffects := "", ""
			if captured != nil {
				gotEffects = string(captured.text)
			}
			if firstEffects != nil {
				wantEffects = string(firstEffects)
			}
			if normalizer.Apply(gotEffects) != normalizer.Apply(wantEffects) {
				stable = false
			}
		}
		first.Noisy = !stable
		if !stable {
			out.Notes = append(out.Notes, fmt.Sprintf("%s: output differs between two runs, so replay checks only the exit code", first.Name))
		}
		if firstEffects != nil {
			effectTexts[first.Name] = firstEffects
		}
		cases = append(cases, first)
	}
	if hasDumped(effectConfig) {
		dumped, err := judgeDumped(effectConfig, probes)
		if err != nil {
			return Outcome{}, err
		}
		out.Notes = append(out.Notes, dumpedLines(dumped)...)
	}
	raw, err := json.MarshalIndent(cases, "", "  ")
	if err != nil {
		return Outcome{}, err
	}
	if err := os.WriteFile(filepath.Join(dir, "cases.json"), append(raw, '\n'), 0o644); err != nil {
		return Outcome{}, err
	}
	for _, c := range cases {
		path := effectFilePath(dir, c.Name)
		if text, ok := effectTexts[c.Name]; ok {
			if err := os.WriteFile(path, text, 0o644); err != nil {
				return Outcome{}, err
			}
			continue
		}
		if err := removeIfPresent(path); err != nil {
			return Outcome{}, err
		}
	}
	meta := map[string]any{"command": command, "args": runArgs, "runs": runs, "recorded": time.Now().Format(time.RFC3339)}
	metaRaw, _ := json.MarshalIndent(meta, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), append(metaRaw, '\n'), 0o644); err != nil {
		return Outcome{}, err
	}
	if saveSettings || (effectConfig != nil && opts.Effects != nil) || opts.HTTP != nil {
		toSave := config
		if toSave == nil {
			fresh := NewConfig(filepath.Base(repo))
			fresh.Run = append([]string{command}, runArgs...)
			toSave = &fresh
		}
		if effectConfig != nil {
			if err := toSave.SetEffectSettings(effectConfig); err != nil {
				return Outcome{}, err
			}
		}
		if opts.Command != "" {
			toSave.Run = append([]string{command}, runArgs...)
		}
		if opts.HTTP != nil {
			toSave.HTTP = nil
			toSave.Recorded = nil
			if opts.HTTP.NoFresh {
				toSave.Fresh = nil
			} else if opts.HTTP.Fresh != nil {
				toSave.Fresh = append([]string{}, opts.HTTP.Fresh...)
			}
		}
		if err := toSave.Save(dir); err != nil {
			return Outcome{}, err
		}
		if opts.HTTP != nil && opts.HTTP.NoHTTP {
			if err := os.RemoveAll(filepath.Join(dir, HTTPDir, "files")); err != nil {
				return Outcome{}, err
			}
		}
	}
	out.Cases = len(cases)
	out.Passed = len(cases)
	out.Seconds = time.Since(started).Seconds()
	return out, nil
}

// Replay runs another build against the recorded cases.
func Replay(opts Options) (Outcome, error) {
	repo, err := filepath.Abs(opts.Repo)
	if err != nil {
		return Outcome{}, err
	}
	config, err := LoadConfig(repo)
	if err != nil {
		return Outcome{}, err
	}
	effectConfig, err := config.EffectSettings()
	if err != nil {
		return Outcome{}, err
	}
	if err := checkDumped(effectConfig); err != nil {
		return Outcome{}, err
	}
	normalizer, err := NewOutputNormalizer(config)
	if err != nil {
		return Outcome{}, err
	}
	timeout := config.Timeout(opts.Timeout)
	command, runArgs := config.RunCommand(opts.Command, opts.Args)
	dir := CasesDir(repo)
	raw, err := os.ReadFile(filepath.Join(dir, "cases.json"))
	if err != nil {
		return Outcome{}, fmt.Errorf("nothing recorded here: run `golang-anything app record %s` first", opts.Repo)
	}
	aliases := append([]string{}, opts.Aliases...)
	if ev, err := Recorded(repo); err == nil && ev.Original != "" {
		aliases = append(aliases, ev.Original)
	}
	var cases []Case
	if err := json.Unmarshal(raw, &cases); err != nil {
		return Outcome{}, err
	}
	if opts.Case != "" {
		var selected []Case
		var names []string
		for _, c := range cases {
			names = append(names, c.Name)
			if c.Name == opts.Case {
				selected = append(selected, c)
			}
		}
		if len(selected) == 0 {
			return Outcome{}, fmt.Errorf("no case named %s; the cases are: %s", opts.Case, strings.Join(names, ", "))
		}
		cases = selected
	}
	bin, err := resolve(command)
	if err != nil {
		return Outcome{}, err
	}
	started := time.Now()
	out := Outcome{Cases: len(cases), Dir: dir}
	for _, want := range cases {
		got, captured, err := runCaseWithEffects(bin, append(append([]string{}, runArgs...), want.Argv...), want, timeout, effectConfig, repo, normalizer, nil, aliases...)
		if err != nil {
			return Outcome{}, err
		}
		expected, observed := want, got
		expected.Stdout = normalizer.Apply(expected.Stdout)
		expected.Stderr = normalizer.Apply(expected.Stderr)
		observed.Stdout = normalizer.Apply(observed.Stdout)
		observed.Stderr = normalizer.Apply(observed.Stderr)
		if why := compareMode(expected, observed, errorMode(config)); why != "" {
			out.Failed = append(out.Failed, fmt.Sprintf("%s: %s", want.Name, why))
			continue
		}
		if !want.Noisy {
			effectsPath := effectFilePath(dir, want.Name)
			expectedEffects, err := os.ReadFile(effectsPath)
			if err != nil && !os.IsNotExist(err) {
				return Outcome{}, err
			}
			if err == nil {
				actualEffects := ""
				if captured != nil {
					actualEffects = string(captured.text)
				}
				if normalizer.Apply(string(expectedEffects)) != normalizer.Apply(actualEffects) {
					out.Failed = append(out.Failed, fmt.Sprintf("%s: effects differs", want.Name))
					continue
				}
			}
		}
		out.Passed++
	}
	out.Seconds = time.Since(started).Seconds()
	if opts.Redact {
		redactOutcomeFailures(&out)
	}
	return writeReplayReportAndReturn(out)
}

// run1 runs one case without effect sinks; aliases are extra paths that mean the same program to the output.
func run1(bin string, argv []string, in Case, timeout time.Duration, aliases ...string) (Case, error) {
	return runWithEnv(bin, argv, in, timeout, nil, aliases...)
}

// runWithEnv runs one case and appends envAdditions before the case's own environment.
func runWithEnv(bin string, argv []string, in Case, timeout time.Duration, envAdditions []string, aliases ...string) (Case, error) {
	return runWithEnvSandbox(bin, argv, in, timeout, envAdditions, nil, aliases...)
}

// runWithEnvSandbox runs one case, optionally inside the host sandbox. The
// sandbox wraps only this original process; the recorder stays outside.
func runWithEnvSandbox(bin string, argv []string, in Case, timeout time.Duration, envAdditions []string, sandbox *appSandbox, aliases ...string) (Case, error) {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	cmd := exec.Command(bin, argv...)
	cmd.Stdin = strings.NewReader(in.Stdin)
	cmd.Env = os.Environ()
	cmd.Env = append(cmd.Env, envAdditions...)
	for k, v := range in.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cleanup, err := sandbox.wrap(cmd)
	if err != nil {
		return Case{}, err
	}
	defer cleanup()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	// A program that never exits must not hang the recorder: the timeout is part of the contract.
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		return Case{}, err
	}
	go func() { done <- cmd.Wait() }()
	select {
	case <-time.After(timeout):
		_ = cmd.Process.Kill()
		<-done
		return Case{Name: in.Name, Argv: argv, Stdin: in.Stdin, Env: in.Env,
			Exit: -9, Stderr: "timed out"}, nil
	case err := <-done:
		exit := 0
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				exit = ee.ExitCode()
			} else {
				return Case{}, err
			}
		}
		// The program's own path leaks into usage messages ("Usage of /abs/path"): normalise it, or
		// every replay of a different build fails on its location instead of its behaviour.
		prog := "<prog>"
		out, errOut := stdout.String(), stderr.String()
		for _, alias := range append([]string{bin}, aliases...) {
			if alias == "" {
				continue
			}
			out = strings.ReplaceAll(out, alias, prog)
			errOut = strings.ReplaceAll(errOut, alias, prog)
		}
		return Case{
			Name: in.Name, Argv: argv, Stdin: in.Stdin, Env: in.Env,
			Exit: exit, Stdout: out, Stderr: errOut,
		}, nil
	}
}

func errorMode(config *Config) ErrorText {
	if config == nil || config.Stderr == "" {
		return ErrorTextExact
	}
	return config.Stderr
}

// compare says why two runs differ, or "" when they agree.
func compare(want, got Case) string {
	return compareMode(want, got, ErrorTextExact)
}

func compareMode(want, got Case, stderrMode ErrorText) string {
	if want.Exit != got.Exit {
		return fmt.Sprintf("exit %d, want %d", got.Exit, want.Exit)
	}
	if want.Noisy {
		return "" // the recorder already said this output is not stable
	}
	if want.Stdout != got.Stdout {
		return "stdout differs"
	}
	if !stderrMode.Equal(want.Stderr, got.Stderr) {
		return "stderr differs"
	}
	return ""
}

// nameOf turns an argv into a case name a person can read in a failure list.
func nameOf(argv []string) string {
	if len(argv) == 0 {
		return "no arguments"
	}
	return strings.Join(argv, " ")
}

// readInputs reads extra cases: one JSON object per line.
func readInputs(path string) ([]Case, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []Case
	for i, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var c Case
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, i+1, err)
		}
		if c.Name == "" {
			c.Name = nameOf(c.Argv)
		}
		out = append(out, c)
	}
	return out, nil
}

// resolve finds the program, and refuses a path that does not exist rather than failing later.
func resolve(command string) (string, error) {
	if command == "" {
		return "", fmt.Errorf("no command: pass --command, the program to record")
	}
	if strings.ContainsRune(command, filepath.Separator) {
		abs, err := filepath.Abs(command)
		if err != nil {
			return "", err
		}
		if _, err := os.Stat(abs); err != nil {
			return "", fmt.Errorf("%s: %w", command, err)
		}
		return abs, nil
	}
	path, err := exec.LookPath(command)
	if err != nil {
		return "", fmt.Errorf("%s is not on PATH: pass --command with a path", command)
	}
	return path, nil
}

// Evidence is what a recording says: the original's path and the cases it ran.
type Evidence struct {
	Original string `json:"original"`
	Cases    []Case `json:"cases"`
}

// Recorded reads a repository's recording, for the commands that build on it.
func Recorded(repo string) (Evidence, error) {
	dir := CasesDir(repo)
	raw, err := os.ReadFile(filepath.Join(dir, "cases.json"))
	if err != nil {
		return Evidence{}, fmt.Errorf("nothing recorded here: run `golang-anything app record %s` first", repo)
	}
	var cases []Case
	if err := json.Unmarshal(raw, &cases); err != nil {
		return Evidence{}, err
	}
	out := Evidence{Cases: cases}
	if raw, err := os.ReadFile(filepath.Join(dir, "meta.json")); err == nil {
		var meta struct {
			Command string `json:"command"`
		}
		if json.Unmarshal(raw, &meta) == nil {
			out.Original = meta.Command
		}
	}
	return out, nil
}

// writeReplayReport publishes a deterministic report beside the recording. Unlike the
// human summary it omits elapsed time, so replaying the same build twice leaves the file equal.
func writeReplayReportAndReturn(out Outcome) (Outcome, error) {
	if err := writeReplayReport(out); err != nil {
		return out, err
	}
	return out, nil
}

func writeReplayReport(out Outcome) error {
	var b strings.Builder
	b.WriteString("# App replay\n\n")
	fmt.Fprintf(&b, "Passed: %d/%d\n\n", out.Passed, out.Cases)
	if len(out.Failed) == 0 {
		b.WriteString("Every case matches.\n")
	} else {
		b.WriteString("## Failing cases\n")
		for _, failure := range out.Failed {
			fmt.Fprintf(&b, "\n- %s\n", failure)
		}
	}
	for _, note := range out.Notes {
		fmt.Fprintf(&b, "\nnote: %s\n", note)
	}
	path := filepath.Join(out.Dir, ReportFile)
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// Markdown is the table record and replay print.
func (o Outcome) Markdown() string {
	var b strings.Builder
	if len(o.Failed) == 0 {
		fmt.Fprintf(&b, "%d/%d cases replay identically in %.2fs.\n", o.Passed, o.Cases, o.Seconds)
	} else {
		fmt.Fprintf(&b, "%d/%d cases replay identically; %d differ:\n", o.Passed, o.Cases, len(o.Failed))
		sorted := append([]string{}, o.Failed...)
		sort.Strings(sorted)
		for _, f := range sorted {
			fmt.Fprintf(&b, "- %s\n", f)
		}
	}
	for _, n := range o.Notes {
		fmt.Fprintf(&b, "note: %s\n", n)
	}
	return b.String()
}
