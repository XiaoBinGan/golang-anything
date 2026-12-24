package record

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/process"
	"github.com/XiaoBinGan/golang-anything/internal/recording"
)

const (
	// TestInputsFile is the captured calls file `record --from-tests` publishes. Its lines are the
	// same fn/args JSONL format as --inputs, with a `from` naming the test and source line.
	TestInputsFile = "test-inputs.jsonl"
	// CaptureMaxBytesEnv bounds the raw calls a test run may append. A positive Options.MaxBytes
	// wins over it.
	CaptureMaxBytesEnv = "GOLANG_ANYTHING_CAPTURE_MAX_BYTES"

	defaultCaptureMaxBytes    int64 = 1 << 30
	capturePerFunction              = 1000
	captureMaxSeenPerFunction       = 100000
	captureMaxSeenBytes             = 64 << 20
)

var captureRunSeq atomic.Uint64

func nextCaptureRunID() string {
	return fmt.Sprintf("%d-%d", os.Getpid(), captureRunSeq.Add(1))
}

// CaptureOptions is one `record --from-tests` capture. Go package units run under a build overlay,
// Python modules under a sitecustomize import hook, TypeScript/JavaScript modules under a Node
// loader hook, and Ruby modules under a TracePoint preload. The per-run file and sampling are shared
// by all four.
type CaptureOptions struct {
	CrateDir string
	Unit     analyze.Unit
	// Command is the original test command, e.g. go test ./....
	Command []string
	// Output receives the test command's stdout and stderr. Nil uses the process stderr, keeping
	// the caller's stdout for the recording summary.
	Output io.Writer
	// MaxBytes bounds the raw call file. Zero reads CaptureMaxBytesEnv or uses 1 GiB.
	MaxBytes int64
	// Timeout bounds the test command; zero leaves it unbounded.
	Timeout time.Duration
}

// Capture is what a test suite made available to `record`. PerFunction counts de-duplicated calls
// after sampling; Skipped explains exports the Go overlay could not instrument. TestsPassed is
// false when the test command exited unsuccessfully, but calls made before that are still kept.
type Capture struct {
	Inputs         string
	PerFunction    map[string]int
	Skipped        []string
	TestsPassed    bool
	StoppedAtBytes int64
}

// CappedNotice says where sampling stopped when the raw capture reached its byte cap.
func (c Capture) CappedNotice() string {
	if c.StoppedAtBytes <= 0 {
		return ""
	}
	return fmt.Sprintf("capture stopped at %s: later calls were not sampled", formatCaptureBytes(c.StoppedAtBytes))
}

func formatCaptureBytes(n int64) string {
	const (
		kib = 1024
		mib = kib * 1024
		gib = mib * 1024
	)
	switch {
	case n >= gib && n%gib == 0:
		return fmt.Sprintf("%d GiB", n/gib)
	case n >= mib && n%mib == 0:
		return fmt.Sprintf("%d MiB", n/mib)
	case n >= kib && n%kib == 0:
		return fmt.Sprintf("%d KiB", n/kib)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func captureMaxBytes(opts CaptureOptions) int64 {
	if opts.MaxBytes > 0 {
		return opts.MaxBytes
	}
	if raw := strings.TrimSpace(os.Getenv(CaptureMaxBytesEnv)); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
			return n
		}
	}
	return defaultCaptureMaxBytes
}

// CaptureFromTests runs the original's test command under an instrumentation that calls the unit's
// exported functions: a Go build overlay, a Python import hook, a Node loader hook, or a Ruby
// TracePoint preload. It writes the sampled calls to a per-run file and returns that path; source
// files are never edited. A failing test command is a successful capture with TestsPassed false,
// because the calls made before the failure are still evidence.
func CaptureFromTests(opts CaptureOptions) (Capture, error) {
	var out Capture
	if len(opts.Command) == 0 {
		return out, fmt.Errorf("--from-tests needs the test command after `--`, e.g. `-- go test ./...`")
	}
	language, ok := captureLanguage(opts.Unit)
	if !ok {
		return out, fmt.Errorf("--from-tests captures TypeScript/JavaScript, Python, Ruby and Go test suites; unit %q is not one of those", opts.Unit.ID)
	}
	crateDir, err := filepath.Abs(opts.CrateDir)
	if err != nil {
		return out, err
	}
	root := planRoot(crateDir, opts.Unit.Files[0])
	runID := nextCaptureRunID()
	runDir := filepath.Join(crateDir, "work", "from-tests")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return out, err
	}
	hookDir := filepath.Join(runDir, "_hook-"+runID)
	rawPath := filepath.Join(runDir, "test-calls."+runID+".raw.jsonl")
	inputsPath := filepath.Join(runDir, "test-inputs."+runID+".jsonl")
	_ = os.Remove(rawPath)
	defer os.Remove(rawPath)
	defer os.RemoveAll(hookDir)

	var names map[string]bool
	var skipped []string
	var overlay string
	var pyPlan *pythonCapturePlan
	var jsPlan *jsCapturePlan
	var rbPlan *rubyCapturePlan
	switch language {
	case "go":
		plan, err := prepareGoCapture(opts.Unit, root, hookDir)
		if err != nil {
			return out, err
		}
		names, skipped, overlay = plan.names, plan.skipped, plan.overlay
	case "python":
		pyPlan, err = preparePythonCapture(opts.Unit, root, hookDir)
		if err != nil {
			return out, err
		}
		names = pyPlan.names
	case "js":
		jsPlan, err = prepareJSCapture(opts.Unit, root, hookDir)
		if err != nil {
			return out, err
		}
		names, skipped = jsPlan.names, jsPlan.skipped
	case "ruby":
		rbPlan, err = prepareRubyCapture(opts.Unit, root, hookDir)
		if err != nil {
			return out, err
		}
		names, skipped = rbPlan.names, rbPlan.skipped
	}
	maxBytes := captureMaxBytes(opts)
	output := opts.Output
	if output == nil {
		output = os.Stderr
	}

	cmd := exec.Command(opts.Command[0], opts.Command[1:]...)
	cmd.Dir = root
	env := append(os.Environ(),
		"GOLANG_ANYTHING_CAPTURE="+rawPath,
		"GOLANG_ANYTHING_CAPTURE_MAX_BYTES="+strconv.FormatInt(maxBytes, 10),
		"CI=1",
		"PWD="+root,
	)
	if overlay != "" {
		if strings.ContainsAny(overlay, " \t\r\n") {
			return out, fmt.Errorf("Go capture passes its overlay in GOFLAGS, which cannot hold a path with a space: %s", overlay)
		}
		flags := "-overlay=" + overlay + " -count=1"
		if rest := strings.TrimSpace(os.Getenv("GOFLAGS")); rest != "" {
			flags = rest + " " + flags
		}
		env = append(env, "GOFLAGS="+flags)
	}
	if pyPlan != nil && len(pyPlan.names) > 0 {
		hookPath, err := filepath.Abs(filepath.Dir(pyPlan.hook))
		if err != nil {
			return out, err
		}
		pythonPath := hookPath
		if rest := os.Getenv("PYTHONPATH"); rest != "" {
			pythonPath += string(os.PathListSeparator) + rest
		}
		env = append(env,
			"PYTHONPATH="+pythonPath,
			"PYTHONDONTWRITEBYTECODE=1",
			"GOLANG_ANYTHING_CAPTURE_FUNCS="+pyPlan.want,
		)
	}
	if jsPlan != nil && len(jsPlan.names) > 0 {
		importFlag := "--import=" + captureFileURL(jsPlan.hook)
		options := strings.TrimSpace(os.Getenv("NODE_OPTIONS"))
		if options != "" {
			options += " "
		}
		env = append(env,
			"NODE_OPTIONS="+options+importFlag,
			"GOLANG_ANYTHING_CAPTURE_FUNCS="+jsPlan.want,
		)
	}
	if rbPlan != nil && len(rbPlan.names) > 0 {
		hookPath, err := filepath.Abs(filepath.Dir(rbPlan.hook))
		if err != nil {
			return out, err
		}
		rubyLib := hookPath
		if rest := os.Getenv("RUBYLIB"); rest != "" {
			rubyLib += string(os.PathListSeparator) + rest
		}
		rubyOpt := "-r" + rubyCaptureHook
		if rest := strings.TrimSpace(os.Getenv("RUBYOPT")); rest != "" {
			rubyOpt += " " + rest
		}
		env = append(env,
			"RUBYLIB="+rubyLib,
			"RUBYOPT="+rubyOpt,
			"GOLANG_ANYTHING_CAPTURE_FUNCS="+rbPlan.want,
		)
	}
	cmd.Env = env
	// Stream the suite's output to the caller while retaining only a bounded
	// tail here. RunOutputTo also stops the whole process group on a timeout,
	// so a test descendant that inherits the pipe cannot hold the capture past
	// its limit.
	result, runErr := process.RunOutputTo(cmd, output, output, opts.Timeout)
	if runErr != nil {
		if errors.Is(runErr, process.ErrCommandTimeout) {
			limit := process.Limit(opts.Timeout)
			if limit > 0 {
				return out, fmt.Errorf("the test command did not finish in %s: %w", limit, runErr)
			}
			return out, fmt.Errorf("the test command did not finish: %w", runErr)
		}
		return out, fmt.Errorf("running `%s`: %w", strings.Join(opts.Command, " "), runErr)
	}
	testsPassed := result.Success()

	text, perFunction, capped, err := sampleCapturedCalls(rawPath, names, maxBytes)
	if err != nil {
		return out, err
	}
	if err := os.WriteFile(inputsPath, text, 0o644); err != nil {
		return out, err
	}
	return Capture{
		Inputs:         inputsPath,
		PerFunction:    perFunction,
		Skipped:        skipped,
		TestsPassed:    testsPassed,
		StoppedAtBytes: capped,
	}, nil
}

// captureLanguage picks the instrumentation from the unit's first source file. Every helper below
// still validates the files it reads, so a mixed or unusual unit gets a concrete error rather than
// an unrelated hook silently doing nothing.
func captureLanguage(unit analyze.Unit) (string, bool) {
	if len(unit.Files) == 0 {
		return "", false
	}
	first := unit.Files[0]
	switch {
	case strings.EqualFold(filepath.Ext(first), ".go"):
		return "go", true
	case strings.EqualFold(filepath.Ext(first), ".py"):
		return "python", true
	case isJSFile(first):
		return "js", true
	case isRubyFile(first):
		return "ruby", true
	}
	return "", false
}

// captureFileURL turns a hook path into the file URL NODE_OPTIONS can carry without quoting. Node
// parses NODE_OPTIONS into options, so a raw path containing a space would split into two options.
func captureFileURL(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	slashed := filepath.ToSlash(abs)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed
	}
	return (&url.URL{Scheme: "file", Path: slashed}).String()
}

type captureReservoir struct {
	seed  uint64
	seen  uint64
	slots []string
}

func captureHash(text string) uint64 {
	const (
		offset = 0xcbf29ce484222325
		prime  = 0x100000001b3
	)
	h := uint64(offset)
	for i := 0; i < len(text); i++ {
		h ^= uint64(text[i])
		h *= prime
	}
	return h
}

func captureSplitMix64(x uint64) uint64 {
	z := x + 0x9e3779b97f4a7c15
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func newCaptureReservoir(name string) *captureReservoir {
	return &captureReservoir{seed: captureHash(name)}
}

// offer is a deterministic reservoir over the whole run, not the first N calls. A workload that
// walks one data source in order therefore still contributes calls from across the run.
func (r *captureReservoir) offer(line string) {
	r.seen++
	if len(r.slots) < capturePerFunction {
		r.slots = append(r.slots, line)
		return
	}
	pick := captureSplitMix64(r.seed^r.seen) % r.seen
	if pick < uint64(capturePerFunction) {
		r.slots[pick] = line
	}
}

// sampleCapturedCalls reads the raw append-only JSONL, keeps only exported functions with an args
// array, removes calls that differ only by their source metadata, and samples per function.
func sampleCapturedCalls(rawPath string, exported map[string]bool, maxBytes int64) ([]byte, map[string]int, int64, error) {
	perFunction := map[string]int{}
	file, err := os.Open(rawPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, perFunction, 0, nil
		}
		return nil, nil, 0, err
	}
	defer file.Close()
	reader := bufio.NewReaderSize(file, 1<<20)
	seen := map[uint64]bool{}
	reservoirs := map[string]*captureReservoir{}
	capped := false
	for {
		lineBytes, readErr := reader.ReadBytes('\n')
		line := strings.TrimSpace(string(lineBytes))
		if line != "" {
			var object map[string]json.RawMessage
			if json.Unmarshal([]byte(line), &object) == nil {
				var marker bool
				if raw, ok := object["__ga_capped"]; ok && json.Unmarshal(raw, &marker) == nil && marker {
					capped = true
				} else {
					var fn string
					var args json.RawMessage
					if raw, ok := object["fn"]; ok {
						_ = json.Unmarshal(raw, &fn)
					}
					args = object["args"]
					trimmedArgs := bytes.TrimSpace(args)
					if fn != "" && exported[fn] && len(trimmedArgs) > 0 && trimmedArgs[0] == '[' {
						delete(object, "from")
						canonical, marshalErr := json.Marshal(object)
						if marshalErr == nil {
							key := captureHash(fn + "\x00" + string(canonical))
							if !seen[key] {
								seen[key] = true
								r := reservoirs[fn]
								if r == nil {
									r = newCaptureReservoir(fn)
									reservoirs[fn] = r
								}
								r.offer(line)
							}
						}
					}
				}
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return nil, nil, 0, fmt.Errorf("reading raw capture %s: %w", rawPath, readErr)
		}
	}
	if info, statErr := os.Stat(rawPath); statErr == nil && info.Size() >= maxBytes {
		capped = true
	}
	names := make([]string, 0, len(reservoirs))
	for name := range reservoirs {
		names = append(names, name)
	}
	sort.Strings(names)
	var out bytes.Buffer
	for _, name := range names {
		r := reservoirs[name]
		perFunction[name] = len(r.slots)
		for _, line := range r.slots {
			out.WriteString(line)
			out.WriteByte('\n')
		}
	}
	stopped := int64(0)
	if capped {
		stopped = maxBytes
	}
	return out.Bytes(), perFunction, stopped, nil
}

// PublishTestInputs atomically replaces <crate>/test-inputs.jsonl with the captured calls, so a
// reader sees the previous capture or the new one, never a partial file.
func PublishTestInputs(crateDir, from string) error {
	raw, err := os.ReadFile(from)
	if err != nil {
		return fmt.Errorf("reading %s: %w", from, err)
	}
	dest := filepath.Join(crateDir, TestInputsFile)
	tmp := filepath.Join(crateDir, fmt.Sprintf(".%s.%s.tmp", TestInputsFile, nextCaptureRunID()))
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", tmp, err)
	}
	defer os.Remove(tmp)
	if err := os.Rename(tmp, dest); err != nil {
		return fmt.Errorf("replacing %s with %s: %w", dest, tmp, err)
	}
	return nil
}

// WithOwnInputs puts the caller's --inputs before the captured calls, stamping each own line with
// its file and line. Captured calls already carry their test source and stay unchanged.
func WithOwnInputs(crateDir, own, captured string) (string, error) {
	if own == "" {
		return captured, nil
	}
	raw, err := os.ReadFile(own)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", own, err)
	}
	text := strings.TrimPrefix(string(raw), "\ufeff")
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	var out strings.Builder
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			out.WriteString(line)
			out.WriteByte('\n')
			continue
		}
		from := map[string]any{"source": "inputs", "file": own, "line": i + 1}
		out.WriteString(recording.WithFrom(line, from))
		out.WriteByte('\n')
	}
	body, err := os.ReadFile(captured)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", captured, err)
	}
	out.Write(body)
	runDir := filepath.Join(crateDir, "work", "from-tests")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return "", err
	}
	combined := filepath.Join(runDir, "record-inputs."+nextCaptureRunID()+".jsonl")
	if err := os.WriteFile(combined, []byte(out.String()), 0o644); err != nil {
		return "", err
	}
	return combined, nil
}
