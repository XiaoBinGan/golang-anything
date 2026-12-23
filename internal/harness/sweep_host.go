package harness

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/bridge"
	"github.com/XiaoBinGan/golang-anything/internal/contract"
	"github.com/XiaoBinGan/golang-anything/internal/fastbridge"
	"github.com/XiaoBinGan/golang-anything/internal/fingerprint"
	"github.com/XiaoBinGan/golang-anything/internal/recording"
	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

// This file adapts the Go crate layout to SweepHost. It covers the stages the
// repository already owns: the manifest, the recording lock, contract and
// source verification, the regular-file snapshot, the addon build and its
// freshness check. Batch code generation and the JavaScript sweep driver are
// not ported yet, so callers provide the driver (and, until the generated
// batch loader exists, can override the loader check).

// SweepTimingDriver is the part of SweepHost that runs the JavaScript sweep
// driver and returns its JSON timings.
type SweepTimingDriver func(opts BenchOptions, manifest SweepManifest, config SweepDriverConfig) ([]byte, error)

// SweepHostOptions supplies the stages a Go crate cannot yet provide itself.
// Nil hooks keep the repository's existing behaviour: a missing addon is
// built with fastbridge and index.cjs is compared with bridge.IndexSource.
// A timing driver has no default because the batch driver is not ported.
type SweepHostOptions struct {
	Timings     SweepTimingDriver
	Build       func(crateDir string, manifest SweepManifest) error
	CheckLoader func(crateDir string, manifest SweepManifest, target SweepTarget) error
}

// GoSweepHost implements SweepHost for a golang-anything crate. It uses the
// crate's golang-anything.json, cases.jsonl and recorded-from.json rather than
// a second, sweep-only metadata format.
type GoSweepHost struct {
	options SweepHostOptions
}

// NewGoSweepHost returns a host over the Go crate layout.
func NewGoSweepHost(options SweepHostOptions) *GoSweepHost {
	return &GoSweepHost{options: options}
}

var _ SweepHost = (*GoSweepHost)(nil)

// goCrateManifest is the part of golang-anything.json this host reads. Kind,
// language and the prepared batch fields are optional additions used by a
// crate that takes part in a sweep; older crates omit them and keep loading.
type goCrateManifest struct {
	Schema   string          `json:"schema"`
	Crate    string          `json:"crate"`
	Unit     string          `json:"unit"`
	Files    []string        `json:"files"`
	Kind     string          `json:"kind"`
	Language string          `json:"language"`
	Batches  []goCrateBatch  `json:"batches"`
	Exports  []goCrateExport `json:"exports"`
}

type goCrateBatch struct {
	Function     string `json:"function"`
	Parameter    string `json:"param"`
	Item         int    `json:"item"`
	Class        string `json:"class"`
	Arity        int    `json:"arity"`
	BooleanBytes bool   `json:"boolean_bytes"`
}

type goCrateExport struct {
	Name    string `json:"name"`
	File    string `json:"file"`
	Blocked string `json:"blocked"`
}

// Manifest reads golang-anything.json. An omitted kind means the N-API bridge
// the sweep requires; the original's language is inferred from the unit path
// when omitted.
func (h *GoSweepHost) Manifest(crateDir string) (SweepManifest, error) {
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return SweepManifest{}, fmt.Errorf("reading golang-anything.json: %w", err)
	}
	var doc goCrateManifest
	if err := json.Unmarshal(raw, &doc); err != nil {
		return SweepManifest{}, fmt.Errorf("golang-anything.json: %w", err)
	}
	manifest := SweepManifest{
		Kind:     doc.Kind,
		Language: doc.Language,
		crate:    doc.Crate,
		unit:     doc.Unit,
		files:    append([]string(nil), doc.Files...),
	}
	for _, batch := range doc.Batches {
		manifest.Batches = append(manifest.Batches, SweepBatch{
			Function: batch.Function, Parameter: batch.Parameter, Item: batch.Item,
			Class: batch.Class, Arity: batch.Arity, BooleanBytes: batch.BooleanBytes,
		})
	}
	if root, err := sweepOriginalRoot(crateDir, doc.Unit); err == nil {
		manifest.root = root
	}
	if manifest.Kind == "" {
		manifest.Kind = SweepKindNAPI
	}
	if manifest.Language == "" {
		manifest.Language = inferSweepLanguage(doc.Unit)
	}
	for _, export := range doc.Exports {
		file := export.File
		if file == "" {
			file = doc.Unit
		}
		manifest.Exports = append(manifest.Exports, SweepExport{Name: export.Name, File: file})
		if export.Blocked == "" {
			manifest.loaderExports = append(manifest.loaderExports, export.Name)
		}
	}
	return manifest, nil
}

func inferSweepLanguage(unit string) string {
	switch strings.ToLower(filepath.Ext(unit)) {
	case ".ts", ".tsx", ".mts", ".cts":
		return SweepLanguageTS
	default:
		return strings.TrimPrefix(strings.ToLower(filepath.Ext(unit)), ".")
	}
}

// Lock takes the recording lock for the crate. A folder without a crate
// manifest has no recording to protect, so Lock only creates the lock when
// golang-anything.json exists.
func (h *GoSweepHost) Lock(crateDir string) (func(), error) {
	return LockRecording(crateDir)
}

// LockRecording waits for the exclusive recording lock of a crate. A folder
// without a crate manifest has no recording to protect: the returned release
// is a no-op and nothing is written there.
func LockRecording(crateDir string) (func(), error) {
	lock, _, err := recordingLock(crateDir, true)
	if err != nil {
		return nil, err
	}
	if lock == nil {
		return func() {}, nil
	}
	return lock, nil
}

// TryLockRecording takes the recording lock without waiting. taken is false
// when another run holds it; a folder without a crate manifest also has
// nothing to lock and returns a no-op release.
func TryLockRecording(crateDir string) (unlock func(), taken bool, err error) {
	unlock, taken, err = recordingLock(crateDir, false)
	if err != nil {
		return nil, false, err
	}
	if unlock == nil {
		unlock = func() {}
	}
	return unlock, taken, nil
}

func recordingLock(crateDir string, wait bool) (func(), bool, error) {
	if info, err := os.Stat(filepath.Join(crateDir, "golang-anything.json")); err != nil || !info.Mode().IsRegular() {
		return nil, false, nil
	}
	dir := filepath.Join(crateDir, ".golang-anything")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, false, err
	}
	path := filepath.Join(dir, "recording.lock")
	if wait {
		unlock, err := lockRecordingFile(path)
		if err != nil {
			return nil, false, err
		}
		return unlock, true, nil
	}
	return tryLockRecordingFile(path)
}

// Snapshot fingerprints the contract files, the generated loader, the addon
// and the Go sources that produce it. The loader and addon must be regular
// files, not symlinks a JavaScript stand-in could hide behind.
func (h *GoSweepHost) Snapshot(crateDir string, manifest SweepManifest) (string, error) {
	for _, name := range []string{"index.cjs", "addon.node"} {
		info, err := os.Lstat(filepath.Join(crateDir, name))
		if err != nil || !info.Mode().IsRegular() {
			return "", fmt.Errorf("batch sweeps need a regular file for %s. Run refresh and rebuild", name)
		}
	}
	files := append([]string{}, contract.ContractFiles...)
	files = append(files,
		"index.cjs", "addon.node", "port.go", "answer.go", "wire.go", "cmd/portlib/main.go")
	return contract.Fingerprint(crateDir, files)
}

// CheckLoader compares index.cjs with the generated bridge loader. A caller
// whose batch generator writes a different loader replaces this hook through
// SweepHostOptions.
func (h *GoSweepHost) CheckLoader(crateDir string, manifest SweepManifest, target SweepTarget) error {
	if h.options.CheckLoader != nil {
		return h.options.CheckLoader(crateDir, manifest, target)
	}
	raw, err := os.ReadFile(filepath.Join(crateDir, "index.cjs"))
	if err != nil {
		return fmt.Errorf("reading index.cjs: %w", err)
	}
	exports := manifest.loaderExports
	if exports == nil {
		for _, export := range manifest.Exports {
			exports = append(exports, export.Name)
		}
	}
	if normalizeNewlines(string(raw)) != normalizeNewlines(bridge.IndexSource(exports)) {
		return fmt.Errorf(
			"batch sweeps require the generated index.cjs. Save any changes, then run `golang-anything bridge %s` and rebuild",
			quoteArg(crateDir))
	}
	return nil
}

// Recorded returns cases.jsonl when it exists and the first malformed case.
// A malformed outcome is withheld until verification, matching the order of
// RunSweep: the build diagnostic still runs before an outcome problem.
func (h *GoSweepHost) Recorded(crateDir string) (text *string, invalid string, err error) {
	raw, err := os.ReadFile(filepath.Join(crateDir, "cases.jsonl"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, "", nil
		}
		return nil, "", fmt.Errorf("reading cases.jsonl: %w", err)
	}
	value := string(raw)
	inspection := recording.InspectCases(value, recording.InspectionManifest{
		Language: recording.LangTS, Kind: SweepKindNAPI,
	}, false, crateDir)
	if len(inspection.Problems) > 0 {
		invalid = inspection.Problems[0]
	}
	return &value, invalid, nil
}

// Verify adapts the Go recording checks: the contract hashes must still agree,
// every case must parse, and the original source must match the fingerprint
// recorded with the cases. OriginalDigests is that live fingerprint.
func (h *GoSweepHost) Verify(crateDir string, manifest SweepManifest) (SweepVerification, error) {
	var verdict SweepVerification
	var problems []string
	if _, err := contract.Check(crateDir, ""); err != nil {
		problems = append(problems, err.Error())
	}
	raw, err := os.ReadFile(filepath.Join(crateDir, "cases.jsonl"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			problems = append(problems, "cases.jsonl is missing: record the original first")
		} else {
			problems = append(problems, fmt.Sprintf("reading cases.jsonl: %v", err))
		}
	} else {
		inspection := recording.InspectCases(string(raw), inspectionManifestFor(manifest), false, crateDir)
		verdict.Cases = inspection.Cases
		problems = append(problems, inspection.Problems...)
	}

	var saved struct {
		SHA256 string `json:"sha256"`
		Legacy bool   `json:"legacy_recording"`
		Unit   string `json:"unit"`
	}
	meta, metaErr := os.ReadFile(filepath.Join(crateDir, "recorded-from.json"))
	if metaErr != nil {
		problems = append(problems, fmt.Sprintf("reading recorded-from.json: %v", metaErr))
	} else if err := json.Unmarshal(meta, &saved); err != nil {
		problems = append(problems, fmt.Sprintf("recorded-from.json: %v", err))
	} else {
		verdict.Legacy = saved.Legacy
		if saved.SHA256 == "" {
			problems = append(problems, "recorded-from.json has no original source fingerprint: record the original again")
		} else if digest, err := originalDigest(crateDir, manifest); err != nil {
			problems = append(problems, fmt.Sprintf("could not verify the original source files: %v", err))
		} else {
			verdict.OriginalDigests = &digest
			if digest != saved.SHA256 {
				problems = append(problems, "the original changed since `record`: its source fingerprint no longer matches recorded-from.json; record the original again")
			}
		}
	}
	verdict.Refusal = strings.Join(problems, "\n")
	verdict.OK = len(problems) == 0
	return verdict, nil
}

func inspectionManifestFor(manifest SweepManifest) recording.InspectionManifest {
	var names []string
	for _, export := range manifest.Exports {
		names = append(names, export.Name)
	}
	return recording.InspectionManifest{
		Language: recording.Language(manifest.Language),
		Kind:     manifest.Kind,
		Exports:  names,
	}
}

// EnsureBuilt builds the N-API addon when it is absent, or delegates to a
// caller's build hook. An existing addon is left alone: the snapshot before
// timing must still match the snapshot after it, and a stale existing build
// is reported by StaleBuild instead.
func (h *GoSweepHost) EnsureBuilt(crateDir string, manifest SweepManifest) error {
	if h.options.Build != nil {
		return h.options.Build(crateDir, manifest)
	}
	info, err := os.Lstat(filepath.Join(crateDir, "addon.node"))
	if err == nil {
		if !info.Mode().IsRegular() {
			return errors.New("addon.node is not a regular file: remove it before rebuilding")
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_, err = fastbridge.Run(fastbridge.Options{
		CrateDir: crateDir,
		Crate:    manifest.crate,
		Exports:  manifest.loaderExports,
	})
	return err
}

// StaleBuild reports whether a Go source, go.mod or go.sum is newer than the
// addon. Missing build inputs are skipped: go.mod and the generated C file do
// not exist in every minimal fixture.
func (h *GoSweepHost) StaleBuild(crateDir string, manifest SweepManifest) (bool, error) {
	addon := filepath.Join(crateDir, "addon.node")
	built, err := os.Stat(addon)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	inputs, err := sweepBuildInputs(crateDir)
	if err != nil {
		return false, err
	}
	for _, input := range inputs {
		info, err := os.Stat(input)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return false, err
		}
		if info.ModTime().After(built.ModTime()) {
			return true, nil
		}
	}
	return false, nil
}

func sweepBuildInputs(crateDir string) ([]string, error) {
	var inputs []string
	for _, name := range []string{"go.mod", "go.sum", "work/addon.c"} {
		inputs = append(inputs, filepath.Join(crateDir, filepath.FromSlash(name)))
	}
	// The addon links the crate's root package and cmd/portlib. Tests,
	// cmd/godriver and cmd/portctl do not enter that binary, so a change to
	// them must not call a healthy addon stale.
	for _, dir := range []string{crateDir, filepath.Join(crateDir, "cmd", "portlib")} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, err
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.Type().IsRegular() && strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
				inputs = append(inputs, filepath.Join(dir, name))
			}
		}
	}
	return inputs, nil
}

// OriginalDigests fingerprints the original files named by the manifest. The
// encoding matches what record writes in recorded-from.json for a single-file
// TypeScript unit, so Verify can compare old and live values.
func (h *GoSweepHost) OriginalDigests(crateDir string, manifest SweepManifest) (*string, error) {
	digest, err := originalDigest(crateDir, manifest)
	if err != nil {
		return nil, err
	}
	return &digest, nil
}

func originalDigest(crateDir string, manifest SweepManifest) (string, error) {
	root := manifest.root
	if root == "" {
		var err error
		root, err = sweepOriginalRoot(crateDir, manifest.unit)
		if err != nil {
			return "", err
		}
	}
	files := append([]string(nil), manifest.files...)
	if len(files) == 0 && manifest.unit != "" {
		files = []string{manifest.unit}
	}
	if len(files) == 0 {
		return "", errors.New("manifest lists no original source files")
	}
	ordered := make([]string, len(files))
	copy(ordered, files)
	sort.Strings(ordered)
	if len(ordered) == 1 {
		raw, err := readSweepSource(root, ordered[0])
		if err != nil {
			return "", err
		}
		return fingerprint.Of(raw), nil
	}
	var combined bytes.Buffer
	for _, rel := range ordered {
		raw, err := readSweepSource(root, rel)
		if err != nil {
			return "", err
		}
		combined.WriteString(filepath.ToSlash(filepath.Clean(rel)))
		combined.WriteByte(0)
		combined.Write(raw)
		combined.WriteByte(0)
	}
	return fingerprint.Of(combined.Bytes()), nil
}

func readSweepSource(root, rel string) ([]byte, error) {
	clean := filepath.ToSlash(filepath.Clean(rel))
	if rel == "" || filepath.IsAbs(rel) || clean == ".." || strings.HasPrefix(clean, "../") {
		return nil, fmt.Errorf("source file %q is not a relative path inside the plan root", rel)
	}
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(clean)))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", rel, err)
	}
	return raw, nil
}

// sweepOriginalRoot walks up from the crate (which normally sits inside the
// ported repository) until the unit path exists. This is the same plan-root
// rule the CLI uses for record, refresh and scaffold.
func sweepOriginalRoot(crateDir, unit string) (string, error) {
	if unit == "" || filepath.IsAbs(unit) {
		return "", fmt.Errorf("unit %q is not a relative path under a plan root", unit)
	}
	clean := filepath.Clean(filepath.FromSlash(unit))
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("unit %q is outside its plan root", unit)
	}
	dir, err := filepath.Abs(crateDir)
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, clean)); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no folder above %s holds %s", crateDir, unit)
		}
		dir = parent
	}
}

// Machine reads the facts a sweep report quotes: core count, the running Node
// and the project's declared engines.node. Load is left unknown rather than
// guessed; MachineLines tells the reader that.
func (h *GoSweepHost) Machine(manifest SweepManifest) Machine {
	machine := Machine{Cores: runtime.NumCPU()}
	root := manifest.root
	raw, err := exec.Command("node", "--version").Output()
	if err != nil {
		return machine
	}
	machine.Node = strings.TrimSpace(string(raw))
	if root == "" {
		return machine
	}
	wanted := ts.WantedFor(root)
	if len(wanted) == 0 {
		return machine
	}
	machine.EnginesNode = wanted[0].Range
	if version, ok := ts.ParseVersion(machine.Node); ok {
		if matches, readable := ts.Satisfies(version, wanted[0].Range); readable {
			machine.NodeMatches = &matches
		}
	}
	return machine
}

// RunTimings runs the supplied JavaScript timing driver. Without one the
// sweep stops before Node is started.
func (h *GoSweepHost) RunTimings(opts BenchOptions, manifest SweepManifest, config SweepDriverConfig) ([]byte, error) {
	if h.options.Timings == nil {
		return nil, errors.New("batch sweep needs a timing driver: Go batch code generation and the JavaScript sweep driver are not ported yet")
	}
	return h.options.Timings(opts, manifest, config)
}

func normalizeNewlines(text string) string {
	return strings.ReplaceAll(text, "\r\n", "\n")
}
