package harness

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/state"
)

// This file ports the orchestration half of upstream src/harness/sweep.rs.
// The project inspection, recording verification, build checks and Node
// driver are supplied by a SweepHost. Keeping those behind one boundary lets
// this package enforce the ordering and invariants of the sweep before those
// stages are wired to the Go recorder and N-API toolchain.

// BenchOptions is the options a batch sweep shares with bench in upstream
// harness.rs. MinMS is the minimum measured time per size and side.
type BenchOptions struct {
	CrateDir    string
	MinMS       int
	ResolveFrom string
	NodeArgs    []string
}

// Manifest kind and language values accepted by a batch sweep. They are the
// lowercase spellings of upstream's Kind::Napi and Lang::Ts.
const (
	SweepKindNAPI   = "napi"
	SweepLanguageTS = "ts"
)

// SweepBatch is one generated batch as a sweep needs to see it. Item, Class,
// Arity and BooleanBytes come from the batch spec prepared from the port, and
// are passed unchanged to the JS driver.
type SweepBatch struct {
	Function     string
	Parameter    string
	Item         int
	Class        string
	Arity        int
	BooleanBytes bool
}

// SweepExport is one export in the manifest. File is the original that was
// recorded, and is quoted in the report.
type SweepExport struct {
	Name string
	File string
}

// SweepManifest is the part of the unit manifest used by a sweep. Batches
// already reflect the generated batch and its prepared spec.
type SweepManifest struct {
	Kind     string
	Language string
	Batches  []SweepBatch
	Exports  []SweepExport

	// The concrete Go host also needs the parts of golang-anything.json that
	// a sweep does not report: the original's root files and the crate import
	// path used to rebuild the addon. They stay private so the sweep-facing
	// API is the same one the upstream-shaped hosts implement.
	crate         string
	unit          string
	root          string
	files         []string
	loaderExports []string
}

// SweepTarget is the generated batch and original export selected for one
// function.
type SweepTarget struct {
	Batch  SweepBatch
	Export SweepExport
}

// SweepDriverConfig is the sweep object the JS driver receives. Empty sizes
// ask the driver to choose its default ladder; non-empty sizes are sent in
// the caller's order.
type SweepDriverConfig struct {
	Name         string `json:"name"`
	Item         int    `json:"item"`
	Class        string `json:"class"`
	Arity        int    `json:"arity"`
	Sizes        []int  `json:"sizes"`
	BooleanBytes bool   `json:"booleanBytes"`
}

// SweepVerification is the recording check a sweep requires. OriginalDigests
// must be present before timing and must not change while it runs.
type SweepVerification struct {
	OK              bool
	Refusal         string
	Legacy          bool
	Cases           int
	Notes           []string
	OriginalDigests *string
}

// SweepHost supplies the upstream stages that belong to recording, contract
// verification, the build and the JS driver. Implementations may use Node
// and the filesystem; the orchestration in RunSweep only calls this interface,
// so it can be tested in full without those runtimes.
type SweepHost interface {
	// Lock prevents a recording, build or another sweep from racing this one.
	// The returned function releases it and is called on every exit path.
	Lock(crateDir string) (func(), error)
	// Manifest reads the unit manifest. Inspect recording still has to run
	// after the generated loader and build checks below.
	Manifest(crateDir string) (SweepManifest, error)
	// Snapshot fingerprints the inputs that a sweep must not change: contract
	// files, the generated loader and the built addon. It also checks that the
	// loader and addon are regular files, not symlinks to JS stand-ins.
	Snapshot(crateDir string, manifest SweepManifest) (string, error)
	// CheckLoader verifies that index.cjs is the generated loader for target.
	CheckLoader(crateDir string, manifest SweepManifest, target SweepTarget) error
	// Recorded returns the recording text and, when present, why it is
	// invalid. A missing recording is represented by a nil text.
	Recorded(crateDir string) (text *string, invalid string, err error)
	// Verify runs the full recording verification. Its refusal is returned
	// as the sweep error when OK is false.
	Verify(crateDir string, manifest SweepManifest) (SweepVerification, error)
	// EnsureBuilt builds the addon when needed.
	EnsureBuilt(crateDir string, manifest SweepManifest) error
	// StaleBuild reports whether the addon is older than its inputs.
	StaleBuild(crateDir string, manifest SweepManifest) (bool, error)
	// OriginalDigests returns the digests of the original source files.
	OriginalDigests(crateDir string, manifest SweepManifest) (*string, error)
	// Machine describes the machine the timings will run on.
	Machine(manifest SweepManifest) Machine
	// RunTimings runs the JS driver with config and returns the JSON timings.
	RunTimings(opts BenchOptions, manifest SweepManifest, config SweepDriverConfig) ([]byte, error)
}

// SelectSweepTarget checks that the manifest is a JS/TS N-API bridge, finds
// the generated batch for function and finds its one original export. crateDir
// is only used to make the refresh hint directly runnable.
func SelectSweepTarget(manifest SweepManifest, crateDir, function string) (SweepTarget, error) {
	if manifest.Kind != SweepKindNAPI || manifest.Language != SweepLanguageTS {
		return SweepTarget{}, errors.New("batch sweeps require a JS/TS N-API bridge")
	}
	batchIndex := -1
	for i, batch := range manifest.Batches {
		if batch.Function == function {
			batchIndex = i
			break
		}
	}
	if batchIndex < 0 {
		return SweepTarget{}, fmt.Errorf(
			"no generated batch for `%s`. Add one with `golang-anything refresh %s --batch %s:<parameter>` and rebuild",
			function, sweepCLIPath(crateDir), function)
	}
	exportIndex := -1
	exports := 0
	for i, export := range manifest.Exports {
		if export.Name != function {
			continue
		}
		exports++
		if exportIndex < 0 {
			exportIndex = i
		}
	}
	if exportIndex < 0 {
		return SweepTarget{}, errors.New("missing batch function in the manifest")
	}
	if exports > 1 {
		return SweepTarget{}, errors.New("ambiguous batch function in the manifest")
	}
	return SweepTarget{Batch: manifest.Batches[batchIndex], Export: manifest.Exports[exportIndex]}, nil
}

// sweepCLIPath is upstream's cli_path for a refresh hint: a bare path where
// safe, otherwise a quoted POSIX word. A leading dash gets ./ so it is not
// parsed as an option.
func sweepCLIPath(path string) string {
	if strings.HasPrefix(path, "-") {
		path = "./" + path
	}
	return quoteArg(path)
}

// RunSweep performs upstream's batch sweep up to and including report
// assembly. It validates the request before touching the project, holds the
// host lock for the whole run, verifies and builds before timing, checks that
// nothing changed during timing, and accepts only complete five-trial timings.
//
// The host boundary is deliberate: the Go port has no recorder verification,
// generated N-API loader or batch JS driver yet. RunSweep ports their required
// order and checks without starting Node.
func RunSweep(opts BenchOptions, function string, list *string, input Input, host SweepHost) (Report, error) {
	if err := ValidateFunction(function, input); err != nil {
		return Report{}, err
	}
	function = strings.TrimSpace(function)
	sizes, err := Sizes(list)
	if err != nil {
		return Report{}, err
	}
	if opts.MinMS < 1 || opts.MinMS > 10000 {
		return Report{}, errors.New("use 1 to 10000 ms per size and side")
	}
	if host == nil {
		return Report{}, errors.New("batch sweep needs a host")
	}
	dir, err := filepath.Abs(opts.CrateDir)
	if err != nil {
		return Report{}, err
	}
	unlock, err := host.Lock(dir)
	if err != nil {
		return Report{}, err
	}
	if unlock != nil {
		defer unlock()
	}

	manifest, err := host.Manifest(dir)
	if err != nil {
		return Report{}, err
	}
	target, err := SelectSweepTarget(manifest, dir, function)
	if err != nil {
		return Report{}, err
	}
	before, err := host.Snapshot(dir, manifest)
	if err != nil {
		return Report{}, err
	}
	if err := host.CheckLoader(dir, manifest, target); err != nil {
		return Report{}, err
	}
	recording, invalid, err := host.Recorded(dir)
	if err != nil {
		return Report{}, err
	}
	if invalid != "" {
		return Report{}, errors.New(invalid)
	}
	if err := CheckSizes(recording, function, sizes); err != nil {
		return Report{}, err
	}
	verified, err := host.Verify(dir, manifest)
	if err != nil {
		return Report{}, err
	}
	if !verified.OK {
		return Report{}, errors.New(verified.Refusal)
	}
	if verified.Legacy || verified.Cases == 0 {
		return Report{}, errors.New("record the original with fingerprints before a batch sweep")
	}
	if err := host.EnsureBuilt(dir, manifest); err != nil {
		return Report{}, err
	}
	stale, err := host.StaleBuild(dir, manifest)
	if err != nil {
		return Report{}, err
	}
	if stale {
		return Report{}, errors.New("stale build. Run `golang-anything build` before timing")
	}

	resolveFrom := ""
	if opts.ResolveFrom != "" {
		resolveFrom, err = canonicalPath(opts.ResolveFrom)
		if err != nil {
			return Report{}, fmt.Errorf("resolving %s: %w", opts.ResolveFrom, err)
		}
	}
	timed := opts
	timed.CrateDir = dir
	timed.ResolveFrom = resolveFrom
	config := SweepDriverConfig{
		Name:         function,
		Item:         target.Batch.Item,
		Class:        target.Batch.Class,
		Arity:        target.Batch.Arity,
		Sizes:        sizes,
		BooleanBytes: target.Batch.BooleanBytes,
	}
	if verified.OriginalDigests == nil {
		return Report{}, errors.New("could not verify the original source files")
	}
	machine := host.Machine(manifest)
	output, err := host.RunTimings(timed, manifest, config)
	if err != nil {
		return Report{}, err
	}

	after, err := host.Snapshot(dir, manifest)
	if err != nil {
		return Report{}, err
	}
	if after != before {
		return Report{}, errors.New("inputs changed or could not be verified during the sweep. Record and build again")
	}
	digests, err := host.OriginalDigests(dir, manifest)
	if err != nil {
		return Report{}, err
	}
	if digests == nil || *digests != *verified.OriginalDigests {
		return Report{}, errors.New("inputs changed or could not be verified during the sweep. Record and build again")
	}
	stale, err = host.StaleBuild(dir, manifest)
	if err != nil {
		return Report{}, err
	}
	if stale {
		return Report{}, errors.New("inputs changed or could not be verified during the sweep. Record and build again")
	}

	var timings Timings
	if err := json.Unmarshal(output, &timings); err != nil {
		return Report{}, err
	}
	if len(timings.Rows) == 0 || timings.Cases <= 0 || timings.Trials != 5 {
		return Report{}, errors.New("incomplete batch timings")
	}
	return Report{
		Schema:       state.Schema("batch-sweep"),
		Function:     function,
		Parameter:    target.Batch.Parameter,
		OriginalFile: target.Export.File,
		Machine:      machine,
		Notes:        slices.Clone(verified.Notes),
		Timings:      timings,
	}, nil
}
