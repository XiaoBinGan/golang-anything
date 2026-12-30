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
	// Remove and Files change the fresh snapshot before the case runs.
	Remove []string          `json:"remove,omitempty"`
	Files  map[string]string `json:"files,omitempty"`
	// Written and Removed are files the case created or changed, and snapshot
	// files it deleted. They are only present for cases that ran in a fresh
	// working directory.
	Written map[string]string `json:"written,omitempty"`
	Removed []string          `json:"removed,omitempty"`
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
	// Fresh lists repository files or folders snapshotted for CLI cases. Every
	// run starts from a private copy of the snapshot; nil keeps the saved list.
	Fresh []string
	// NoFresh clears the saved CLI fresh paths and removes their snapshot.
	NoFresh bool
}

// Outcome is what a record or replay produced.
type Outcome struct {
	Cases  int      `json:"cases"`
	Passed int      `json:"passed"`
	Failed []string `json:"failed,omitempty"`
	Dir    string   `json:"dir"`
	Notes  []string `json:"notes,omitempty"`
	// Stale names previously recorded cases this recording replaced or removed.
	Stale []string `json:"stale,omitempty"`
	// Kept names cases preserved because no recording wrote them.
	Kept []string `json:"kept,omitempty"`
	// ErrorText holds the record-time messages about error-text comparison
	// settings that were saved or belong to the other app kind.
	ErrorText []string `json:"error_text,omitempty"`
	Seconds   float64  `json:"seconds"`
	// Inputs is how many --inputs cases were recorded; a line repeating an
	// earlier case is not run again and is reported in DuplicateInputs.
	Inputs          int      `json:"inputs,omitempty"`
	DuplicateInputs []string `json:"duplicate_inputs,omitempty"`
	// TimedOut names cases that did not answer within the timeout and were not
	// recorded. They are an error unless RUST_ANYTHING_ALLOW_DROPPED accepts
	// the smaller recording.
	TimedOut []string `json:"timed_out,omitempty"`
	// SameFailure is the last line of standard error when every recorded case
	// failed with the same nonzero exit code and the same error output.
	SameFailure string `json:"same_failure,omitempty"`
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
	previousRecorded := []string{}
	if config != nil {
		previousRecorded = append(previousRecorded, config.Recorded...)
		copied := *config
		config = &copied
	}
	if opts.NoFresh {
		if config == nil {
			fresh := NewConfig(filepath.Base(repo))
			config = &fresh
		}
		config.Fresh = nil
	} else if opts.Fresh != nil {
		if config == nil {
			fresh := NewConfig(filepath.Base(repo))
			config = &fresh
		}
		config.Fresh = append([]string{}, opts.Fresh...)
	}
	command, runArgs := config.RunCommand(opts.Command, opts.Args)
	var errorTextLines []string
	if opts.Name != "" || len(opts.Normalize) > 0 || opts.Stderr != "" || opts.ErrorBodies != "" || opts.FloatTolerance != nil || len(opts.FloatFiles) > 0 {
		if config == nil {
			fresh := NewConfig(filepath.Base(repo))
			fresh.Run = append([]string{command}, runArgs...)
			config = &fresh
		}
		if opts.Name != "" {
			config.Name = opts.Name
		}
		for _, name := range opts.Normalize {
			// "json" is the CLI alias of key-order; the recording stores the
			// canonical name, as upstream's builtin list does.
			if name == "json" {
				name = "key-order"
			}
			config.Normalize = append(config.Normalize, name)
		}
		errorTextLines, err = applyRecordErrorText(config, opts.Stderr, opts.ErrorBodies, false)
		if err != nil {
			return Outcome{}, err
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
	planned := make([]Case, 0, len(Default))
	for _, argv := range Default {
		planned = append(planned, Case{Name: nameOf(argv), Argv: append([]string{}, argv...)})
	}
	// A repeated --inputs line is not run again. Built-in cases are not in this
	// map: a caller may name an input that deliberately exercises the same
	// arguments as one of them.
	seen := map[string]string{}
	inputsRecorded := 0
	var duplicateInputs []string
	if opts.Inputs != "" {
		extra, err := readInputs(opts.Inputs)
		if err != nil {
			return Outcome{}, err
		}
		for _, c := range extra {
			label := c.Name
			if label == "" {
				label = nameOf(c.Argv)
				if len(c.Argv) == 0 {
					label = "(no arguments)"
				}
			}
			key := caseKey(c)
			if first, ok := seen[key]; ok {
				duplicateInputs = append(duplicateInputs, label+" ("+first+")")
				continue
			}
			seen[key] = label
			inputsRecorded++
			planned = append(planned, c)
		}
	}
	existing, err := readRecordedCases(dir)
	if err != nil {
		return Outcome{}, err
	}

	var freshPaths []string
	if config != nil {
		freshPaths = append(freshPaths, config.Fresh...)
	}
	snapshotSource := ""
	if len(freshPaths) > 0 {
		stage, err := os.MkdirTemp(dir, ".fresh-stage-*")
		if err != nil {
			return Outcome{}, err
		}
		defer os.RemoveAll(stage)
		snapshotSource = filepath.Join(stage, "snapshot")
		if err := snapshotHTTPFresh(repo, freshPaths, snapshotSource); err != nil {
			return Outcome{}, err
		}
	}

	started := time.Now()
	runs := opts.Runs
	if runs < 2 {
		runs = 2 // twice: the second run is what says whether the output is stable
	}
	out := Outcome{Dir: dir}
	var cases []Case
	var timedOutNames []string
	effectTexts := map[string][]byte{}
	var probes []dumpProbe
	for _, plan := range planned {
		needsWork := snapshotSource != "" || len(plan.Remove) > 0 || len(plan.Files) > 0
		baseWords := resolveFreshWords(repo, append(append([]string{}, runArgs...), plan.Argv...))
		var first Case
		var firstEffects []byte
		stable := true
		timedOut := false
		for run := 0; run < runs; run++ {
			runEffects := effectConfig
			if run == 0 {
				runEffects = withProbe(effectConfig)
			}
			var sandbox *appSandbox
			if opts.Sandbox {
				sandbox = &appSandbox{Repo: repo, Loopback: effectConfig != nil}
			}
			workDir := ""
			var before map[string]string
			if needsWork {
				workDir, before, err = prepareFreshRun(snapshotSource, plan)
				if err != nil {
					return Outcome{}, err
				}
			}
			c, captured, runErr := runCaseWithEffects(bin, baseWords, plan, timeout, runEffects, repo, normalizer, sandbox, workDir)
			if needsWork && runErr == nil {
				c.Written, c.Removed, runErr = freshChanges(workDir, before)
			}
			if workDir != "" {
				_ = os.RemoveAll(workDir)
			}
			if runErr != nil {
				return Outcome{}, runErr
			}
			if isTimeoutCase(c) {
				timedOut = true
				break
			}
			if captured != nil {
				if failure, failed := effects.DumpFailure(captured.text); failed {
					return Outcome{}, fmt.Errorf("case %s: --db-dump failed while recording (%s): fix the command, since a failed dump would be recorded as the database state to match",
						plan.Name, strings.TrimSuffix(strings.TrimPrefix(failure, "(db dump failed: "), ")"))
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
				normalizer.Apply(c.Stderr) != normalizer.Apply(first.Stderr) || c.Exit != first.Exit ||
				!equalStringMaps(c.Written, first.Written) || !equalStrings(c.Removed, first.Removed) {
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
		if timedOut {
			timedOutNames = append(timedOutNames, plan.Name)
			continue
		}
		first.Noisy = !stable
		if !stable {
			out.Notes = append(out.Notes, fmt.Sprintf("%s: output differs between two runs, so replay checks only the exit code", first.Name))
		}
		if firstEffects != nil {
			effectTexts[first.Name] = firstEffects
		}
		first.Argv = append([]string{}, plan.Argv...)
		first.Files = plan.Files
		first.Remove = append([]string{}, plan.Remove...)
		cases = append(cases, first)
	}
	if len(timedOutNames) > 0 && !allowDroppedRecording() {
		return Outcome{}, incompleteRecordingError(timedOutNames, len(cases), len(previousRecorded) > 0)
	}
	out.TimedOut = timedOutNames
	leaked := leakedEnvironmentSecrets(cases, effectTexts)
	if len(leaked) > 0 {
		return Outcome{}, fmt.Errorf("the recording holds the value of an environment variable whose name says it is a secret, in %s: it would be committed with the cases. Record with `env -u NAME` for each variable named, or change the inputs. Nothing was written", strings.Join(leaked, ", "))
	}
	if hasDumped(effectConfig) {
		dumped, err := judgeDumped(effectConfig, probes)
		if err != nil {
			return Outcome{}, err
		}
		out.Notes = append(out.Notes, dumpedLines(dumped)...)
	}

	// The recording owns the cases it just wrote. A case the previous
	// recording wrote and this one did not is stale and is removed; a case no
	// recording wrote (a person put it in cases.json) stays.
	writtenNames := map[string]bool{}
	newNames := make([]string, 0, len(cases))
	for _, c := range cases {
		writtenNames[c.Name] = true
		newNames = append(newNames, c.Name)
	}
	existingNames := map[string]bool{}
	for _, c := range existing {
		existingNames[c.Name] = true
	}
	staleSet := map[string]bool{}
	staleNames := make([]string, 0)
	for _, name := range previousRecorded {
		// A case already gone is forgotten, not reported stale. Only a case
		// still on disk that the previous recording owned is removed now.
		if !writtenNames[name] && existingNames[name] && !staleSet[name] {
			staleSet[name] = true
			staleNames = append(staleNames, name)
		}
	}
	sort.Strings(staleNames)
	keptNames := make([]string, 0)
	keptCases := make([]Case, 0)
	for _, c := range existing {
		if writtenNames[c.Name] || staleSet[c.Name] {
			continue
		}
		keptNames = append(keptNames, c.Name)
		keptCases = append(keptCases, c)
	}
	sort.Strings(keptNames)
	sort.Slice(keptCases, func(i, j int) bool { return keptCases[i].Name < keptCases[j].Name })
	allCases := append(append([]Case{}, cases...), keptCases...)
	raw, err := json.MarshalIndent(allCases, "", "  ")
	if err != nil {
		return Outcome{}, err
	}

	toSave := config
	if toSave == nil {
		fresh := NewConfig(filepath.Base(repo))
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
	}
	toSave.Fresh = append([]string{}, freshPaths...)
	toSave.Recorded = append([]string{}, newNames...)
	configRaw, err := configBytes(*toSave)
	if err != nil {
		return Outcome{}, err
	}
	meta := map[string]any{"command": command, "args": runArgs, "runs": runs, "recorded": time.Now().Format(time.RFC3339)}
	metaRaw, _ := json.MarshalIndent(meta, "", "  ")
	publish := &recordingPublish{
		dir:    dir,
		files:  map[string][]byte{"cases.json": append(raw, '\n'), "meta.json": append(metaRaw, '\n'), ConfigFile: configRaw},
		remove: []string{},
	}
	for _, c := range cases {
		name := filepath.Base(effectFilePath(dir, c.Name))
		if text, ok := effectTexts[c.Name]; ok {
			publish.files[name] = text
		} else {
			publish.remove = append(publish.remove, name)
		}
	}
	for _, name := range staleNames {
		publish.remove = append(publish.remove, filepath.Base(effectFilePath(dir, name)))
	}
	if snapshotSource != "" {
		publish.dirReplace = FreshDir
		publish.dirContents = snapshotSource
	} else {
		publish.removeDir = FreshDir
	}
	if err := publish.commit(); err != nil {
		return Outcome{}, err
	}
	if opts.HTTP != nil && opts.HTTP.NoHTTP {
		if err := os.RemoveAll(filepath.Join(dir, HTTPDir, "files")); err != nil {
			return Outcome{}, err
		}
	}
	out.Cases = len(cases)
	out.Passed = len(cases)
	out.Stale = staleNames
	out.Kept = keptNames
	out.ErrorText = errorTextLines
	out.Inputs = inputsRecorded
	out.DuplicateInputs = duplicateInputs
	out.SameFailure = sameFailure(cases)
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
	if opts.Command != "" && len(opts.Args) == 0 && config != nil && len(config.Run) > 1 {
		// An explicit --command swaps the program under test; the recorded leading arguments
		// remain part of the original command line, just as upstream keeps run args separate
		// from each case's examples.
		runArgs = append(append([]string{}, config.Run[1:]...), opts.Args...)
	}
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
	freshSnapshot := ""
	if config != nil && len(config.Fresh) > 0 {
		freshSnapshot = filepath.Join(dir, FreshDir)
		if info, statErr := os.Stat(freshSnapshot); statErr != nil || !info.IsDir() {
			return Outcome{}, fmt.Errorf("no %s: record again to snapshot the fresh files", freshSnapshot)
		}
	}
	started := time.Now()
	out := Outcome{Cases: len(cases), Dir: dir}
	for _, want := range cases {
		compareFiles := freshSnapshot != "" || len(want.Files) > 0 || len(want.Remove) > 0 ||
			len(want.Written) > 0 || len(want.Removed) > 0
		words := resolveFreshWords(repo, append(append([]string{}, runArgs...), want.Argv...))
		workDir := ""
		var before map[string]string
		if compareFiles {
			workDir, before, err = prepareFreshRun(freshSnapshot, want)
			if err != nil {
				return Outcome{}, err
			}
		}
		got, captured, runErr := runCaseWithEffects(bin, words, want, timeout, effectConfig, repo, normalizer, nil, workDir, aliases...)
		if compareFiles && runErr == nil {
			got.Written, got.Removed, runErr = freshChanges(workDir, before)
		}
		if workDir != "" {
			_ = os.RemoveAll(workDir)
		}
		if runErr != nil {
			return Outcome{}, runErr
		}
		expected, observed := want, got
		expected.Stdout = normalizer.Apply(expected.Stdout)
		expected.Stderr = normalizer.Apply(expected.Stderr)
		observed.Stdout = normalizer.Apply(observed.Stdout)
		observed.Stderr = normalizer.Apply(observed.Stderr)
		if why := compareCase(expected, observed, errorMode(config), compareFiles); why != "" {
			out.Failed = append(out.Failed, fmt.Sprintf("%s: %s", want.Name, why))
			continue
		}
		// A dump that failed records no database state. Identical failure text is not a
		// comparison, so a replay must say the state was not compared even when the bytes match.
		if captured != nil {
			if failure, failed := effects.DumpFailure(captured.text); failed {
				out.Failed = append(out.Failed, fmt.Sprintf("%s: effects: %s: the database state was not compared", want.Name, failure))
				continue
			}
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
	return runWithEnvSandbox(bin, argv, in, timeout, envAdditions, nil, "", aliases...)
}

// runWithEnvSandbox runs one case, optionally inside the host sandbox. The
// sandbox wraps only this original process; the recorder stays outside.
func runWithEnvSandbox(bin string, argv []string, in Case, timeout time.Duration, envAdditions []string, sandbox *appSandbox, workDir string, aliases ...string) (Case, error) {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	cmd := exec.Command(bin, argv...)
	if workDir != "" {
		cmd.Dir = workDir
	}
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
	configureHTTPReplayProcess(cmd)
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
		killHTTPReplayProcess(cmd.Process)
		<-done
		return Case{Name: in.Name, Argv: recordedArgv(in, argv), Stdin: in.Stdin, Env: in.Env,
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
			Name: in.Name, Argv: recordedArgv(in, argv), Stdin: in.Stdin, Env: in.Env,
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
	return compareCase(want, got, ErrorTextExact, false)
}

func compareCase(want, got Case, stderrMode ErrorText, files bool) string {
	if why := compareMode(want, got, stderrMode); why != "" || !files {
		return why
	}
	return compareCaseFiles(want, got)
}

func compareMode(want, got Case, stderrMode ErrorText) string {
	if want.Exit != got.Exit {
		return fmt.Sprintf("exit %d, want %d", got.Exit, want.Exit)
	}
	if want.Noisy {
		return "" // the recorder already said this output is not stable
	}
	if why := textDifference("stdout", want.Stdout, got.Stdout); why != "" {
		return why
	}
	if !stderrMode.Equal(want.Stderr, got.Stderr) {
		if want.Stderr != "" && got.Stderr != "" {
			return fmt.Sprintf("stderr differs (text, error message; exit code %d matches)", want.Exit)
		}
		return fmt.Sprintf("stderr differs (lines missing, error text on one side only; exit code %d matches)", want.Exit)
	}
	return ""
}

// textDifference keeps the existing field name first and adds the cause the
// report can act on: line endings or JSON written differently.
func textDifference(field, want, got string) string {
	if want == got {
		return ""
	}
	if cause := lineEndingDifference(want, got); cause != "" {
		return fmt.Sprintf("%s differs (%s)", field, cause)
	}
	if sameStructuredJSON(want, got) {
		return fmt.Sprintf("%s differs (formatting)", field)
	}
	return field + " differs"
}

const sameJSONAdvice = "Same JSON value, written differently (spacing, key order or final newline). If formatting is not part of the contract, record with --normalize key-order."

// replayFailureNotes derives the report notes upstream puts under a failure.
func replayFailureNotes(failed []string) []string {
	var notes []string
	for _, failure := range failed {
		if strings.Contains(failure, "error message; exit code ") {
			code := between(failure, "error message; exit code ", " matches")
			if code != "" {
				notes = append(notes, "The exit code ("+code+") and standard output match; only standard error differs.")
			}
		} else if strings.Contains(failure, "error message; status ") {
			code := between(failure, "error message; status ", " matches")
			if code != "" {
				notes = append(notes, "The status ("+code+") and headers match; only the body differs.")
			}
		}
		if strings.Contains(failure, " (formatting)") {
			notes = append(notes, sameJSONAdvice)
		}
	}
	return notes
}

func between(text, before, after string) string {
	_, rest, ok := strings.Cut(text, before)
	if !ok {
		return ""
	}
	value, _, ok := strings.Cut(rest, after)
	if !ok {
		return ""
	}
	return value
}

// errorTextGuidance is the whole-run advice printed after failures that differ
// only on error text the configured comparison could loosen.
func errorTextGuidance(failed []string) []string {
	cli, http := 0, 0
	for _, failure := range failed {
		switch {
		case strings.Contains(failure, "error message; exit code "):
			cli++
		case strings.Contains(failure, "error message; status "):
			http++
		}
	}
	var lines []string
	if cli > 0 {
		subject := "1 case fails only on its error text"
		if cli != 1 {
			subject = fmt.Sprintf("%d cases fail only on their error text", cli)
		}
		lines = append(lines, subject+": the exit code, standard output and files match. If the wording is part of the contract, print the original's text (see the report); if not, record with --stderr status-only.")
	}
	if http > 0 {
		subject := "1 case fails only on its error body"
		if http != 1 {
			subject = fmt.Sprintf("%d cases fail only on their error body", http)
		}
		lines = append(lines, subject+": the status and headers match. If the wording is part of the contract, answer with the original's body (see the report); if not, record with --error-bodies status-only.")
	}
	return lines
}

// isTimeoutCase recognizes the run result the recorder makes when a case did
// not answer within its timeout. Unix exit codes cannot themselves be -9.
func isTimeoutCase(c Case) bool {
	return c.Exit == -9 && c.Stderr == "timed out" && c.Stdout == ""
}

// allowDroppedRecording mirrors upstream's escape hatch for a recording that
// lost cases to timeouts. The cases that did answer are kept either way.
func allowDroppedRecording() bool {
	value := os.Getenv("RUST_ANYTHING_ALLOW_DROPPED")
	return value != "" && value != "0"
}

func incompleteRecordingError(timedOut []string, cases int, hadRecording bool) error {
	names := strings.Join(timedOut, ", ")
	kept := ""
	if hadRecording {
		kept = ", and the cases recorded before were kept"
	}
	if cases == 0 {
		return fmt.Errorf("recorded 0 cases (%d did not answer: %s)%s. Fix the app or the inputs and record again, or set RUST_ANYTHING_ALLOW_DROPPED=1 to accept the smaller recording",
			len(timedOut), names, kept)
	}
	return fmt.Errorf("%d of %d cases did not answer (timed out or no response) and were not recorded: %s. The %d that did are written%s. Fix the app or the inputs and record again, or set RUST_ANYTHING_ALLOW_DROPPED=1 to accept the smaller recording",
		len(timedOut), len(timedOut)+cases, names, cases, kept)
}

// sameFailure reports the last non-empty line of standard error when two or
// more recorded cases all failed with the same nonzero exit code and the same
// error output. That usually means the original never ran.
func sameFailure(cases []Case) string {
	if len(cases) < 2 {
		return ""
	}
	first := cases[0]
	if first.Exit == 0 {
		return ""
	}
	for _, c := range cases[1:] {
		if c.Exit != first.Exit || c.Stderr != first.Stderr {
			return ""
		}
	}
	lines := strings.Split(first.Stderr, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return line
		}
	}
	return ""
}

// leakedEnvironmentSecrets names secret-looking environment variables whose
// values would be committed inside the cases (or their effects). Only names
// are returned, never values.
func leakedEnvironmentSecrets(cases []Case, effectTexts map[string][]byte) []string {
	processEnv := os.Environ()
	var found []string
	for _, c := range cases {
		seenEnv := map[string]bool{}
		texts := []string{c.Stdout, c.Stderr, c.Stdin, strings.Join(c.Argv, "\n")}
		if effects := effectTexts[c.Name]; len(effects) > 0 {
			texts = append(texts, string(effects))
		}
		for _, text := range c.Files {
			texts = append(texts, text)
		}
		for _, text := range c.Written {
			texts = append(texts, text)
		}
		for _, value := range c.Env {
			texts = append(texts, value)
		}
		entries := append(append([]string{}, processEnv...), envFromMap(c.Env)...)
		for _, entry := range entries {
			name, value, ok := strings.Cut(entry, "=")
			if !ok || seenEnv[name] || !secretNameHolds(name) || len([]rune(value)) < 8 {
				continue
			}
			for _, text := range texts {
				if strings.Contains(text, value) {
					seenEnv[name] = true
					found = append(found, c.Name+" ($"+name+")")
					break
				}
			}
		}
	}
	sort.Strings(found)
	return found
}

func envFromMap(env map[string]string) []string {
	entries := make([]string, 0, len(env))
	for name, value := range env {
		entries = append(entries, name+"="+value)
	}
	return entries
}

func secretNameHolds(name string) bool {
	upper := strings.ToUpper(name)
	for _, part := range []string{"SECRET", "TOKEN", "PASSWORD", "PASSWD", "PASSPHRASE", "CREDENTIAL", "API_KEY", "PRIVATE_KEY"} {
		if strings.Contains(upper, part) {
			return true
		}
	}
	return false
}

// caseKey identifies what makes two invocations the same case: its arguments,
// stdin, environment and the files/removals it starts from. Output and the
// case's name are not part of it.
func caseKey(c Case) string {
	env := make([]string, 0, len(c.Env))
	for k, v := range c.Env {
		env = append(env, k+"="+v)
	}
	sort.Strings(env)
	remove := append([]string{}, c.Remove...)
	sort.Strings(remove)
	files := make([]string, 0, len(c.Files))
	for path, text := range c.Files {
		files = append(files, path+"\x00"+text)
	}
	sort.Strings(files)
	raw, _ := json.Marshal(struct {
		Argv   []string
		Stdin  string
		Env    []string
		Remove []string
		Files  []string
	}{c.Argv, c.Stdin, env, remove, files})
	return string(raw)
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
	Original string   `json:"original"`
	Run      []string `json:"run,omitempty"`
	Cases    []Case   `json:"cases"`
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
			Command string   `json:"command"`
			Args    []string `json:"args"`
		}
		if json.Unmarshal(raw, &meta) == nil {
			out.Original = meta.Command
			if meta.Command != "" {
				out.Run = append([]string{meta.Command}, meta.Args...)
			}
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
	for _, note := range replayFailureNotes(out.Failed) {
		fmt.Fprintf(&b, "\nnote: %s\n", note)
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
	for _, line := range errorTextGuidance(o.Failed) {
		fmt.Fprintln(&b, line)
	}
	if len(o.Stale) > 0 {
		fmt.Fprintf(&b, "Removed stale cases: %s\n", strings.Join(o.Stale, ", "))
	}
	if len(o.Kept) > 0 {
		fmt.Fprintf(&b, "Kept cases not written by this recording: %s\n", strings.Join(o.Kept, ", "))
	}
	for _, line := range o.ErrorText {
		fmt.Fprintln(&b, line)
	}
	return b.String()
}

// recordedArgv keeps the case's own arguments. A recorded run array is applied
// again at replay, so the command prefix must not be stored in every case.
func recordedArgv(in Case, full []string) []string {
	if in.Argv != nil {
		return append([]string{}, in.Argv...)
	}
	return append([]string{}, full...)
}
