package harness

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type fakeSweepHost struct {
	calls   []string
	locked  int
	unlocks int

	lockErr     error
	manifest    SweepManifest
	manifestErr error

	snapshotVals  []string
	snapshotErrs  []error
	snapshotCalls int

	loaderErr error

	recording   *string
	invalid     string
	recordedErr error

	verify    SweepVerification
	verifyErr error

	builtErr  error
	staleVals []bool
	staleErrs []error
	staleCall int

	digestVals  []*string
	digestErrs  []error
	digestCalls int

	machine Machine

	output    []byte
	timingErr error
	timedOpts BenchOptions
	timingCfg SweepDriverConfig
	runs      int
}

func (f *fakeSweepHost) note(name string) { f.calls = append(f.calls, name) }
func (f *fakeSweepHost) atError(errs []error, i int) error {
	if i < len(errs) {
		return errs[i]
	}
	return nil
}
func (f *fakeSweepHost) atString(vals []string, i int, fallback string) string {
	if len(vals) == 0 {
		return fallback
	}
	if i >= len(vals) {
		return vals[len(vals)-1]
	}
	return vals[i]
}

func (f *fakeSweepHost) Lock(string) (func(), error) {
	f.note("lock")
	if f.lockErr != nil {
		return nil, f.lockErr
	}
	f.locked++
	return func() { f.unlocks++; f.note("unlock") }, nil
}
func (f *fakeSweepHost) Manifest(string) (SweepManifest, error) {
	f.note("manifest")
	return f.manifest, f.manifestErr
}
func (f *fakeSweepHost) Snapshot(string, SweepManifest) (string, error) {
	f.note("snapshot")
	i := f.snapshotCalls
	f.snapshotCalls++
	if err := f.atError(f.snapshotErrs, i); err != nil {
		return "", err
	}
	return f.atString(f.snapshotVals, i, "snapshot-before"), nil
}
func (f *fakeSweepHost) CheckLoader(string, SweepManifest, SweepTarget) error {
	f.note("loader")
	return f.loaderErr
}
func (f *fakeSweepHost) Recorded(string) (*string, string, error) {
	f.note("recorded")
	return f.recording, f.invalid, f.recordedErr
}
func (f *fakeSweepHost) Verify(string, SweepManifest) (SweepVerification, error) {
	f.note("verify")
	return f.verify, f.verifyErr
}
func (f *fakeSweepHost) EnsureBuilt(string, SweepManifest) error {
	f.note("build")
	return f.builtErr
}
func (f *fakeSweepHost) StaleBuild(string, SweepManifest) (bool, error) {
	f.note("stale")
	i := f.staleCall
	f.staleCall++
	if err := f.atError(f.staleErrs, i); err != nil {
		return false, err
	}
	if len(f.staleVals) == 0 {
		return false, nil
	}
	if i >= len(f.staleVals) {
		return f.staleVals[len(f.staleVals)-1], nil
	}
	return f.staleVals[i], nil
}
func (f *fakeSweepHost) OriginalDigests(string, SweepManifest) (*string, error) {
	f.note("digests")
	i := f.digestCalls
	f.digestCalls++
	if err := f.atError(f.digestErrs, i); err != nil {
		return nil, err
	}
	if len(f.digestVals) == 0 {
		return stringPtr("digest"), nil
	}
	if i >= len(f.digestVals) {
		return f.digestVals[len(f.digestVals)-1], nil
	}
	return f.digestVals[i], nil
}
func (f *fakeSweepHost) Machine(SweepManifest) Machine {
	f.note("machine")
	return f.machine
}
func (f *fakeSweepHost) RunTimings(opts BenchOptions, _ SweepManifest, config SweepDriverConfig) ([]byte, error) {
	f.note("timings")
	f.runs++
	f.timedOpts = opts
	f.timingCfg = config
	return f.output, f.timingErr
}

func baseSweepManifest() SweepManifest {
	return SweepManifest{
		Kind:     SweepKindNAPI,
		Language: SweepLanguageTS,
		Batches: []SweepBatch{
			{Function: "other", Parameter: "xs"},
			{Function: "sum", Parameter: "values", Item: 0, Class: "SumBatch", Arity: 1, BooleanBytes: true},
		},
		Exports: []SweepExport{
			{Name: "other", File: "src/other.ts"},
			{Name: "sum", File: "src/index.ts"},
		},
	}
}

func timingOutput(t *testing.T) []byte {
	t.Helper()
	return []byte(`{"cases":2,"trials":5,"recommended_size":2,"rows":[{` +
		`"size":1,"tail":0,"original_ns":12.5,"batch_ns":10,"speedup":1.25,"wins":5,` +
		`"samples":[{"original_ns":12.5,"batch_ns":10},{"original_ns":12.5,"batch_ns":10},` +
		`{"original_ns":12.5,"batch_ns":10},{"original_ns":12.5,"batch_ns":10},{"original_ns":12.5,"batch_ns":10}]}]}`)
}

func baseSweepHost(t *testing.T) *fakeSweepHost {
	t.Helper()
	recording := "{\"fn\":\"sum\",\"args\":[[1]]}\n{\"fn\":\"sum\",\"args\":[[2]]}\n"
	digest := "digest"
	return &fakeSweepHost{
		manifest:     baseSweepManifest(),
		snapshotVals: []string{"snapshot"},
		recording:    &recording,
		verify: SweepVerification{
			OK:              true,
			Cases:           2,
			Notes:           []string{"fingerprints verified"},
			OriginalDigests: &digest,
		},
		machine:    Machine{Cores: 8},
		output:     timingOutput(t),
		digestVals: []*string{&digest},
	}
}

func TestSweepRunPipelineBuildsConfigAndReport(t *testing.T) {
	host := baseSweepHost(t)
	root := t.TempDir()
	crate := filepath.Join(root, "crate with space")
	resolve := filepath.Join(root, "resolver")
	if err := os.Mkdir(resolve, 0o755); err != nil {
		t.Fatal(err)
	}
	sizes := "2,1"
	report, err := RunSweep(BenchOptions{
		CrateDir:    crate,
		MinMS:       250,
		ResolveFrom: resolve,
		NodeArgs:    []string{"--no-warnings", "--max-old-space-size=2048"},
	}, " sum ", &sizes, InputMCP, host)
	if err != nil {
		t.Fatal(err)
	}
	wantCalls := []string{"lock", "manifest", "snapshot", "loader", "recorded", "verify", "build", "stale", "machine", "timings", "snapshot", "digests", "stale", "unlock"}
	if !reflect.DeepEqual(host.calls, wantCalls) {
		t.Fatalf("calls = %v, want %v", host.calls, wantCalls)
	}
	if host.locked != 1 || host.unlocks != 1 || host.runs != 1 {
		t.Fatalf("locked=%d unlocks=%d runs=%d", host.locked, host.unlocks, host.runs)
	}
	wantConfig := SweepDriverConfig{
		Name: "sum", Item: 0, Class: "SumBatch", Arity: 1, Sizes: []int{2, 1}, BooleanBytes: true,
	}
	if !reflect.DeepEqual(host.timingCfg, wantConfig) {
		t.Fatalf("driver config = %#v, want %#v", host.timingCfg, wantConfig)
	}
	configJSON, err := json.Marshal(host.timingCfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"name":"sum"`, `"item":0`, `"class":"SumBatch"`, `"arity":1`, `"sizes":[2,1]`, `"booleanBytes":true`} {
		if !strings.Contains(string(configJSON), field) {
			t.Fatalf("driver config JSON missing %s: %s", field, configJSON)
		}
	}
	if host.timedOpts.CrateDir != crate || host.timedOpts.MinMS != 250 {
		t.Fatalf("timed options = %#v", host.timedOpts)
	}
	canonical, err := canonicalPath(resolve)
	if err != nil {
		t.Fatal(err)
	}
	if host.timedOpts.ResolveFrom != canonical {
		t.Fatalf("resolve_from = %q, want %q", host.timedOpts.ResolveFrom, canonical)
	}
	if !reflect.DeepEqual(host.timedOpts.NodeArgs, []string{"--no-warnings", "--max-old-space-size=2048"}) {
		t.Fatalf("node args = %v", host.timedOpts.NodeArgs)
	}
	if report.Schema != "golang-anything/batch-sweep@1" || report.Function != "sum" ||
		report.Parameter != "values" || report.OriginalFile != "src/index.ts" {
		t.Fatalf("report header = %#v", report)
	}
	if !reflect.DeepEqual(report.Machine, host.machine) || !reflect.DeepEqual(report.Notes, []string{"fingerprints verified"}) {
		t.Fatalf("machine/notes = %#v / %v", report.Machine, report.Notes)
	}
	if report.Cases != 2 || report.Trials != 5 || len(report.Rows) != 1 {
		t.Fatalf("timings = %#v", report.Timings)
	}
	if report.RecommendedSize == nil || *report.RecommendedSize != 2 {
		t.Fatalf("recommended size = %v", report.RecommendedSize)
	}
	// The report is assembled after the decoded timings, not copied from fields
	// with the wrong JSON names.
	if lines := report.Lines(); len(lines) == 0 || lines[len(lines)-1] != "A sustained win needs at least 4/5 faster trials and 1.05x median paired speedup at this size and every larger tested size." {
		t.Fatalf("report lines = %v", lines)
	}
}

func TestSweepRunEmptySizeListStaysAnEmptyJSONArray(t *testing.T) {
	host := baseSweepHost(t)
	if _, err := RunSweep(BenchOptions{CrateDir: t.TempDir(), MinMS: 1}, "sum", nil, InputCLI, host); err != nil {
		t.Fatal(err)
	}
	if host.timingCfg.Sizes == nil || len(host.timingCfg.Sizes) != 0 {
		t.Fatalf("sizes = %#v, want non-nil empty slice", host.timingCfg.Sizes)
	}
	raw, err := json.Marshal(host.timingCfg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"sizes":[]`) {
		t.Fatalf("config sizes not an empty array: %s", raw)
	}
}

func TestSelectSweepTargetRejectsWrongBridgeAndMissingParts(t *testing.T) {
	base := baseSweepManifest()
	for _, m := range []SweepManifest{
		{Kind: "ffi", Language: SweepLanguageTS},
		{Kind: SweepKindNAPI, Language: "python"},
	} {
		if _, err := SelectSweepTarget(m, "/tmp/crate", "sum"); err == nil || err.Error() != "batch sweeps require a JS/TS N-API bridge" {
			t.Fatalf("bridge err = %v", err)
		}
	}
	_, err := SelectSweepTarget(base, "/tmp/crate with space", "missing")
	if err == nil || err.Error() != "no generated batch for `missing`. Add one with `golang-anything refresh '/tmp/crate with space' --batch missing:<parameter>` and rebuild" {
		t.Fatalf("missing batch err = %v", err)
	}
	noExport := base
	noExport.Exports = []SweepExport{{Name: "other", File: "other.ts"}}
	if _, err := SelectSweepTarget(noExport, "/tmp/crate", "sum"); err == nil || err.Error() != "missing batch function in the manifest" {
		t.Fatalf("missing export err = %v", err)
	}
	ambiguous := base
	ambiguous.Exports = append(append([]SweepExport{}, base.Exports...), SweepExport{Name: "sum", File: "src/sum.ts"})
	if _, err := SelectSweepTarget(ambiguous, "/tmp/crate", "sum"); err == nil || err.Error() != "ambiguous batch function in the manifest" {
		t.Fatalf("ambiguous export err = %v", err)
	}
	target, err := SelectSweepTarget(base, "/tmp/crate", "sum")
	if err != nil {
		t.Fatal(err)
	}
	if target.Batch.Function != "sum" || target.Batch.Parameter != "values" || target.Export.File != "src/index.ts" {
		t.Fatalf("target = %#v", target)
	}
}

func TestSweepRunValidatesRequestBeforeTouchingHost(t *testing.T) {
	cases := []struct {
		name     string
		opts     BenchOptions
		function string
		sizes    *string
		input    Input
		want     string
	}{
		{"empty function CLI", BenchOptions{CrateDir: "/tmp/c", MinMS: 1}, " ", nil, InputCLI, "--batch-sweep needs a non-empty function name"},
		{"empty function MCP", BenchOptions{CrateDir: "/tmp/c", MinMS: 1}, " ", nil, InputMCP, "`batch_sweep` must be a non-empty function name"},
		{"function with parameter", BenchOptions{CrateDir: "/tmp/c", MinMS: 1}, "sum:n", nil, InputCLI, "batch sweep takes the function name alone"},
		{"zero mins", BenchOptions{CrateDir: "/tmp/c", MinMS: 0}, "sum", nil, InputCLI, "use 1 to 10000 ms per size and side"},
		{"too many mins", BenchOptions{CrateDir: "/tmp/c", MinMS: 10001}, "sum", nil, InputCLI, "use 1 to 10000 ms per size and side"},
		{"bad size", BenchOptions{CrateDir: "/tmp/c", MinMS: 1}, "sum", stringPtr("0"), InputCLI, "use at most 16 different positive batch sizes"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := baseSweepHost(t)
			_, err := RunSweep(tc.opts, tc.function, tc.sizes, tc.input, host)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want containing %q", err, tc.want)
			}
			if len(host.calls) != 0 {
				t.Fatalf("host was touched before validation: %v", host.calls)
			}
		})
	}
	host := baseSweepHost(t)
	if _, err := RunSweep(BenchOptions{CrateDir: "/tmp/c", MinMS: 1}, "sum", nil, InputCLI, nil); err == nil || err.Error() != "batch sweep needs a host" {
		t.Fatalf("nil host err = %v", err)
	}
	if len(host.calls) != 0 {
		t.Fatalf("nil host touched fake: %v", host.calls)
	}
}

func TestSweepRunPreflightErrorsStopBeforeTimingAndReleaseLock(t *testing.T) {
	digest := "digest"
	refused := SweepVerification{Refusal: "recording is stale"}
	noDigests := SweepVerification{OK: true, Cases: 2}
	cases := []struct {
		name  string
		setup func(*fakeSweepHost)
		want  string
	}{
		{"manifest error", func(h *fakeSweepHost) { h.manifestErr = errors.New("no manifest") }, "no manifest"},
		{"wrong bridge", func(h *fakeSweepHost) { h.manifest.Kind = "ffi" }, "batch sweeps require a JS/TS N-API bridge"},
		{"snapshot error", func(h *fakeSweepHost) { h.snapshotErrs = []error{errors.New("index.cjs is a symlink")} }, "index.cjs is a symlink"},
		{"loader error", func(h *fakeSweepHost) { h.loaderErr = errors.New("index.cjs is not generated") }, "index.cjs is not generated"},
		{"recording read error", func(h *fakeSweepHost) { h.recordedErr = errors.New("cannot read cases") }, "cannot read cases"},
		{"invalid recording", func(h *fakeSweepHost) { h.invalid = "recording has malformed fingerprints" }, "recording has malformed fingerprints"},
		{"size above recording", func(h *fakeSweepHost) { h.recording = stringPtr("{\"fn\":\"sum\",\"args\":[[1]]}\n") }, "batch size 2 is more than the 1 recorded call"},
		{"verification error", func(h *fakeSweepHost) { h.verifyErr = errors.New("verify crashed") }, "verify crashed"},
		{"verification refusal", func(h *fakeSweepHost) { h.verify = refused }, "recording is stale"},
		{"legacy recording", func(h *fakeSweepHost) { h.verify.Legacy = true }, "record the original with fingerprints before a batch sweep"},
		{"no cases", func(h *fakeSweepHost) { h.verify.Cases = 0 }, "record the original with fingerprints before a batch sweep"},
		{"build error", func(h *fakeSweepHost) { h.builtErr = errors.New("cargo failed") }, "cargo failed"},
		{"stale build", func(h *fakeSweepHost) { h.staleVals = []bool{true} }, "stale build. Run `golang-anything build` before timing"},
		{"stale check error", func(h *fakeSweepHost) { h.staleErrs = []error{errors.New("cannot stat addon")} }, "cannot stat addon"},
		{"missing original digests", func(h *fakeSweepHost) { h.verify = noDigests }, "could not verify the original source files"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := baseSweepHost(t)
			host.verify.OriginalDigests = &digest
			tc.setup(host)
			sizes := "2"
			_, err := RunSweep(BenchOptions{CrateDir: t.TempDir(), MinMS: 1}, "sum", &sizes, InputCLI, host)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want containing %q", err, tc.want)
			}
			if host.runs != 0 {
				t.Fatalf("timing ran after a failed preflight: %v", host.calls)
			}
			if host.locked != 1 || host.unlocks != 1 {
				t.Fatalf("lock release: locked=%d unlocks=%d, calls=%v", host.locked, host.unlocks, host.calls)
			}
		})
	}
}

func TestSweepRunShortsBeforeLaterPreflightAfterBounds(t *testing.T) {
	host := baseSweepHost(t)
	host.invalid = "bad recording"
	if _, err := RunSweep(BenchOptions{CrateDir: t.TempDir(), MinMS: 1}, "sum", nil, InputCLI, host); err == nil || err.Error() != "bad recording" {
		t.Fatalf("invalid recording err = %v", err)
	}
	for _, call := range []string{"verify", "build", "stale", "machine", "timings"} {
		for _, got := range host.calls {
			if got == call {
				t.Fatalf("%s ran after invalid recording: %v", call, host.calls)
			}
		}
	}
}

func TestSweepRunRejectsChangedInputsAndPostflightErrors(t *testing.T) {
	digestA, digestB := "digest-a", "digest-b"
	cases := []struct {
		name  string
		setup func(*fakeSweepHost)
		want  string
	}{
		{"timing error", func(h *fakeSweepHost) { h.timingErr = errors.New("node failed") }, "node failed"},
		{"snapshot changed", func(h *fakeSweepHost) { h.snapshotVals = []string{"before", "after"} }, "inputs changed or could not be verified during the sweep. Record and build again"},
		{"snapshot error", func(h *fakeSweepHost) {
			h.snapshotErrs = []error{nil, errors.New("index.cjs vanished")}
			h.snapshotVals = []string{"before", "after"}
		}, "index.cjs vanished"},
		{"digest changed", func(h *fakeSweepHost) { h.digestVals = []*string{&digestB} }, "inputs changed or could not be verified during the sweep. Record and build again"},
		{"digest disappeared", func(h *fakeSweepHost) { h.digestVals = []*string{nil} }, "inputs changed or could not be verified during the sweep. Record and build again"},
		{"digest error", func(h *fakeSweepHost) {
			h.digestErrs = []error{errors.New("cannot hash sources")}
			h.digestVals = []*string{&digestA}
		}, "cannot hash sources"},
		{"became stale", func(h *fakeSweepHost) { h.staleVals = []bool{false, true} }, "inputs changed or could not be verified during the sweep. Record and build again"},
		{"stale error after run", func(h *fakeSweepHost) {
			h.staleErrs = []error{nil, errors.New("cannot stat addon after run")}
			h.staleVals = []bool{false}
		}, "cannot stat addon after run"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := baseSweepHost(t)
			host.verify.OriginalDigests = &digestA
			host.digestVals = []*string{&digestA}
			tc.setup(host)
			_, err := RunSweep(BenchOptions{CrateDir: t.TempDir(), MinMS: 1}, "sum", nil, InputCLI, host)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want containing %q", err, tc.want)
			}
			if host.runs != 1 {
				t.Fatalf("runs = %d, want 1", host.runs)
			}
			if host.unlocks != 1 {
				t.Fatalf("unlocks = %d, want 1", host.unlocks)
			}
		})
	}
}

func TestSweepRunRejectsIncompleteTimings(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"malformed", `{"cases":`},
		{"empty rows", `{"cases":2,"trials":5,"recommended_size":null,"rows":[]}`},
		{"zero cases", `{"cases":0,"trials":5,"recommended_size":null,"rows":[{"size":1}]}`},
		{"four trials", `{"cases":2,"trials":4,"recommended_size":null,"rows":[{"size":1}]}`},
		{"six trials", `{"cases":2,"trials":6,"recommended_size":null,"rows":[{"size":1}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := baseSweepHost(t)
			host.output = []byte(tc.raw)
			_, err := RunSweep(BenchOptions{CrateDir: t.TempDir(), MinMS: 1}, "sum", nil, InputCLI, host)
			if err == nil {
				t.Fatal("incomplete timings accepted")
			}
			if tc.name != "malformed" && err.Error() != "incomplete batch timings" {
				t.Fatalf("err = %v", err)
			}
			if host.unlocks != 1 {
				t.Fatalf("unlocks = %d, want 1", host.unlocks)
			}
		})
	}
}

func TestSweepRunRejectsMissingResolveFromBeforeTiming(t *testing.T) {
	host := baseSweepHost(t)
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	_, err := RunSweep(BenchOptions{CrateDir: t.TempDir(), MinMS: 1, ResolveFrom: missing}, "sum", nil, InputCLI, host)
	if err == nil || !strings.Contains(err.Error(), "resolving "+missing) {
		t.Fatalf("resolve err = %v", err)
	}
	if host.runs != 0 {
		t.Fatalf("timing ran with missing resolve_from: %v", host.calls)
	}
	if host.unlocks != 1 {
		t.Fatalf("unlocks = %d, want 1", host.unlocks)
	}
}

func TestSweepRunLockFailureDoesNotReleaseSomeoneElsesLock(t *testing.T) {
	host := baseSweepHost(t)
	host.lockErr = errors.New("recording is running")
	_, err := RunSweep(BenchOptions{CrateDir: t.TempDir(), MinMS: 1}, "sum", nil, InputCLI, host)
	if err == nil || err.Error() != "recording is running" {
		t.Fatalf("err = %v", err)
	}
	if host.unlocks != 0 || len(host.calls) != 1 || host.calls[0] != "lock" {
		t.Fatalf("lock failure calls = %v, unlocks = %d", host.calls, host.unlocks)
	}
}
