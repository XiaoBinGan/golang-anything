package androiddevice

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/diff"
	"github.com/XiaoBinGan/golang-anything/internal/recording"
)

// DiffOptions drives the generated Android JNI diff driver. A caller may still
// name an explicit DriverJar (the old override); the default is generated from
// the manifest's language and symbols, compiled with javac and dexed with d8,
// so no externally supplied driver is needed.
type DiffOptions struct {
	CrateDir       string
	Serial         string
	DriverJar      string
	TargetsPath    string
	CasesPath      string
	JniLibs        string
	LibName        string
	Tolerance      float64
	Shown          int
	Messages       bool
	IgnoreKnown    bool
	IgnoreKeyOrder bool
}

var diffResultRun atomic.Uint64

// freshDiffResult names the file one device diff writes its answers to. A
// fixed name would let a pull that silently wrote nothing reuse the previous
// run's answers; upstream's fresh_result gives every run its own path. Old
// result files are left alone unless they are the plain legacy name or are
// older than ten minutes, since another diff may still be running.
func freshDiffResult(work string) string {
	stem := "diff-android"
	own := stem + ".json"
	prefix := stem + "-"
	if entries, err := os.ReadDir(work); err == nil {
		for _, entry := range entries {
			name := entry.Name()
			old := false
			if info, err := entry.Info(); err == nil {
				old = time.Since(info.ModTime()) > 10*time.Minute
			}
			if name == own || old && strings.HasPrefix(name, prefix) && strings.HasSuffix(name, ".json") {
				_ = os.Remove(filepath.Join(work, name))
			}
		}
	}
	return filepath.Join(work, fmt.Sprintf("%s-%x-%x-%d.json", stem, os.Getpid(), time.Now().UnixNano(), diffResultRun.Add(1)))
}

func androidLanguage(unit string) (recording.Language, error) {
	ext := strings.ToLower(filepath.Ext(unit))
	switch ext {
	case ".java":
		return "java", nil
	case ".kt", ".kts":
		return "kotlin", nil
	case ".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs":
		return "typescript", nil
	case ".py", ".pyi":
		return "python", nil
	case ".rb", ".rake":
		return "ruby", nil
	case ".go":
		return "go", nil
	case ".rs":
		return "rust", nil
	case ".c", ".cc", ".cpp", ".cxx", ".hpp", ".hh":
		return "c", nil
	case ".cs":
		return "csharp", nil
	case ".php":
		return "php", nil
	case ".swift":
		return "swift", nil
	case ".scala", ".sc":
		return "scala", nil
	case ".ex", ".exs":
		return "elixir", nil
	}
	if ext == "" {
		ext = "unknown"
	}
	return "", fmt.Errorf("--profile android needs a JVM crate (Java or Kotlin), not %s", ext)
}

// androidBuildLibraryName is the file name an Android build installs. A
// manifest that names a JNI library uses it; a crate without one keeps the
// generic libport.so name. Diff uses androidLibName for the same choice, so a
// build and the following diff look for the same file.
func androidBuildLibraryName(crateDir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return "port", nil
		}
		return "", fmt.Errorf("reading Android manifest: %w", err)
	}
	var manifest androidManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return "", fmt.Errorf("reading Android manifest: %w", err)
	}
	name := androidLibName(manifest, crateDir)
	if !validLibName(name) {
		return "", fmt.Errorf("invalid library name `%s`", name)
	}
	return name, nil
}

func androidLibName(manifest androidManifest, crateDir string) string {
	name := manifest.LibName
	if name == "" {
		name = manifest.Crate
		if i := strings.LastIndex(name, "/"); i >= 0 {
			name = name[i+1:]
		}
		name = strings.TrimSuffix(name, ".git")
		name = strings.ReplaceAll(name, "-", "_")
	}
	if name == "" {
		name = filepath.Base(crateDir)
		name = strings.ReplaceAll(name, "-", "_")
	}
	return name
}

func validLibName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}
	return true
}

// Diff generates the Java/Kotlin JNI driver, dexes it into driver.jar, runs it
// under adb, and compares its answers with the recorded cases using the same
// outcome rules as the host diff. An explicit DriverJar still overrides the
// generated driver, but it is never required.
func Diff(ctx context.Context, opts DiffOptions) (diff.Outcome, error) {
	crate, err := filepath.Abs(opts.CrateDir)
	if err != nil {
		return diff.Outcome{}, err
	}
	manifest, err := readAndroidManifest(crate)
	if err != nil {
		return diff.Outcome{}, err
	}
	language, err := androidManifestLanguage(manifest)
	if err != nil {
		return diff.Outcome{}, err
	}
	if err := CheckLanguage(language); err != nil {
		return diff.Outcome{}, err
	}
	if !validAndroidKind(manifest.Kind) {
		return diff.Outcome{}, fmt.Errorf("--profile android needs a JNI crate (manifest kind jni or ffi), not %q", manifest.Kind)
	}
	symbols, explicit, err := manifestSymbols(manifest)
	if err != nil {
		return diff.Outcome{}, err
	}
	work, err := WorkDir(crate, "diff")
	if err != nil {
		return diff.Outcome{}, err
	}
	targets := opts.TargetsPath
	if targets == "" {
		targets = filepath.Join(work, "targets.json")
		if _, statErr := os.Stat(targets); statErr != nil {
			if err := os.WriteFile(targets, []byte("{}\n"), 0o644); err != nil {
				return diff.Outcome{}, err
			}
		}
	}
	if info, statErr := os.Stat(targets); statErr != nil || info.IsDir() {
		return diff.Outcome{}, fmt.Errorf("Android diff targets are not a file: %s", targets)
	}
	casesPath := opts.CasesPath
	if casesPath == "" {
		casesPath = filepath.Join(crate, "cases.jsonl")
	}
	recorded, err := cases.Read(casesPath)
	if err != nil {
		return diff.Outcome{}, fmt.Errorf("no cases to compare: %w", err)
	}
	if len(recorded) == 0 {
		return diff.Outcome{}, fmt.Errorf("no cases to compare: %s is empty", casesPath)
	}
	libName := opts.LibName
	if libName == "" {
		libName = androidLibName(manifest, crate)
	}
	if !validLibName(libName) {
		return diff.Outcome{}, fmt.Errorf("invalid library name `%s`", libName)
	}
	device, err := Connect(ctx, opts.Serial)
	if err != nil {
		return diff.Outcome{}, err
	}
	defer device.Close()
	rawABI, err := device.ABI(ctx)
	if err != nil {
		return diff.Outcome{}, err
	}
	abi, err := ParseABI(rawABI)
	if err != nil {
		return diff.Outcome{}, err
	}
	base := opts.JniLibs
	if base == "" {
		base = filepath.Join(crate, "jniLibs")
	}
	lib := filepath.Join(base, abi.String(), "lib"+libName+".so")
	if info, statErr := os.Stat(lib); statErr != nil || info.IsDir() {
		return diff.Outcome{}, fmt.Errorf("no %s for the device ABI %s; run `golang-anything build %s --profile android --abi %s` first", lib, abi, crate, abi)
	}
	if err := requireCurrentLibrary(crate, lib, abi); err != nil {
		return diff.Outcome{}, err
	}
	driverJar := opts.DriverJar
	if driverJar == "" {
		sources, sourceErr := GenerateDriverSources(language, libName, symbols, explicit)
		if sourceErr != nil {
			return diff.Outcome{}, sourceErr
		}
		paths, sourceErr := writeDriverSources(work, sources)
		if sourceErr != nil {
			return diff.Outcome{}, sourceErr
		}
		classes := filepath.Join(work, "classes")
		if err := os.MkdirAll(classes, 0o755); err != nil {
			return diff.Outcome{}, err
		}
		// Java 8 bytecode keeps the generated driver loadable by d8 across
		// Android build-tools versions; the source uses no newer language APIs.
		javacArgs := append([]string{"-encoding", "UTF-8", "-source", "8", "-target", "8", "-d", classes}, paths...)
		if err := runTool(ctx, "javac", javacArgs, "javac (Android JNI driver)"); err != nil {
			return diff.Outcome{}, err
		}
		driverJar, err = Package(ctx, classes, nil, work)
		if err != nil {
			return diff.Outcome{}, err
		}
	} else if info, statErr := os.Stat(driverJar); statErr != nil || info.IsDir() {
		return diff.Outcome{}, fmt.Errorf("Android diff driver is not a file: %s", driverJar)
	}
	driverAbs, err := filepath.Abs(driverJar)
	if err != nil {
		return diff.Outcome{}, err
	}
	targetsAbs, err := filepath.Abs(targets)
	if err != nil {
		return diff.Outcome{}, err
	}
	casesAbs, err := filepath.Abs(casesPath)
	if err != nil {
		return diff.Outcome{}, err
	}
	remoteJar, err := device.Push(ctx, driverAbs, "driver.jar")
	if err != nil {
		return diff.Outcome{}, err
	}
	remoteTargets, err := device.Push(ctx, targetsAbs, "targets.json")
	if err != nil {
		return diff.Outcome{}, err
	}
	remoteCases, err := device.Push(ctx, casesAbs, "cases.jsonl")
	if err != nil {
		return diff.Outcome{}, err
	}
	remoteLib, err := device.Push(ctx, lib, "port.so")
	if err != nil {
		return diff.Outcome{}, err
	}
	remoteOut := device.Dir + "/diff.json"
	properties := []Property{{Key: "rust-anything.lib." + libName, Value: remoteLib}}
	if opts.Messages {
		properties = append(properties, Property{Key: "rust-anything.messages", Value: "true"})
	}
	if opts.IgnoreKeyOrder {
		properties = append(properties, Property{Key: "rust-anything.keyorder", Value: "sort"})
	}
	if err := device.Driver(ctx, remoteJar, properties, "diff", []string{remoteTargets, remoteCases, remoteOut, "0"}, ""); err != nil {
		return diff.Outcome{}, err
	}
	localOut := freshDiffResult(work)
	if err := device.Pull(ctx, remoteOut, localOut); err != nil {
		return diff.Outcome{}, err
	}
	answers, err := readDriverAnswers(localOut)
	if err != nil {
		return diff.Outcome{}, err
	}
	return diff.CompareOutcome(crate, recorded, answers, diff.Options{
		Tolerance: opts.Tolerance, Shown: opts.Shown, Messages: opts.Messages, IgnoreKnown: opts.IgnoreKnown,
	})
}

// requireCurrentLibrary refuses a library older than any source the Android
// build consumes. A diff against an older library would prove the previous
// port, not the one in the crate.
func requireCurrentLibrary(crateDir, lib string, abi ABI) error {
	info, err := os.Stat(lib)
	if err != nil {
		return fmt.Errorf("reading %s: %w", lib, err)
	}
	newer, err := newestAndroidSource(crateDir, info.ModTime())
	if err != nil {
		return err
	}
	if newer != "" {
		return fmt.Errorf("%s is older than the crate's sources (%s), so diff would test the previous port; run `golang-anything build %s --profile android --abi %s` first", lib, newer, crateDir, abi)
	}
	record, present, err := loadAndroidBuildRecord(crateDir)
	if err != nil {
		return err
	}
	if !present {
		// A library installed by an older build or copied into place has no
		// content record; the mtime check above still applies.
		return nil
	}
	want, ok := record.Artifacts[abi.String()]
	if !ok {
		return fmt.Errorf("%s has no record of the %s library the last build made; run `golang-anything build %s --profile android --abi %s` first", lib, abi, crateDir, abi)
	}
	inputs, err := androidInputsDigest(crateDir)
	if err != nil {
		return err
	}
	if inputs != record.Inputs {
		return fmt.Errorf("%s was built from other contents than the crate's sources have now, so diff would test the previous port; run `golang-anything build %s --profile android --abi %s` first", lib, crateDir, abi)
	}
	got, err := fileSHA256(lib)
	if err != nil {
		return fmt.Errorf("reading %s: %w", lib, err)
	}
	if got != want {
		return fmt.Errorf("%s is not the %s library the last build made; run `golang-anything build %s --profile android --abi %s` first", lib, abi, crateDir, abi)
	}
	return nil
}

// newestAndroidSource returns the path of the newest build input modified
// after the library, or "" when the library is current. Work folders, installed
// libraries and dependency caches are outputs, not inputs to the port build.
func newestAndroidSource(crateDir string, libraryTime time.Time) (string, error) {
	var newest string
	var newestTime time.Time
	err := filepath.WalkDir(crateDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if path == crateDir {
				return nil
			}
			switch entry.Name() {
			case ".git", ".golang-anything", ".rust-anything", "jniLibs", "node_modules", "target", "vendor", "work":
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() || !androidBuildInput(path) {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.ModTime().After(libraryTime) && (newest == "" || info.ModTime().After(newestTime)) {
			newest = path
			newestTime = info.ModTime()
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("checking Android library freshness: %w", err)
	}
	return newest, nil
}

func androidBuildInput(path string) bool {
	switch filepath.Base(path) {
	case "go.mod", "go.sum", "go.work", "golang-anything.json":
		return true
	}
	switch filepath.Ext(path) {
	case ".go", ".c", ".cc", ".cpp", ".cxx", ".h", ".hh", ".hpp", ".s", ".S", ".java", ".kt", ".kts":
		return true
	}
	return false
}

func readDriverAnswers(path string) ([]cases.Case, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil, fmt.Errorf("Android driver (diff): %s is empty", path)
	}
	if trimmed[0] == '[' {
		var answers []cases.Case
		if err := json.Unmarshal([]byte(trimmed), &answers); err != nil {
			return nil, fmt.Errorf("Android driver (diff): %w", err)
		}
		return answers, nil
	}
	if trimmed[0] == '{' {
		var wrapper struct {
			Answers []cases.Case `json:"answers"`
			Cases   []cases.Case `json:"cases"`
			Results []cases.Case `json:"results"`
		}
		if err := json.Unmarshal([]byte(trimmed), &wrapper); err == nil {
			if wrapper.Answers != nil {
				return wrapper.Answers, nil
			}
			if wrapper.Cases != nil {
				return wrapper.Cases, nil
			}
			if wrapper.Results != nil {
				return wrapper.Results, nil
			}
			// A single object is also a valid one-answer file.
			var one cases.Case
			if err := json.Unmarshal([]byte(trimmed), &one); err == nil {
				return []cases.Case{one}, nil
			}
		}
		// Multiple JSON objects separated by newlines are JSONL, not one
		// malformed JSON object.
		return cases.Read(path)
	}
	return cases.Read(path)
}

func unmarshalJSON(raw []byte, out any) error {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	return dec.Decode(out)
}

func cutLine(text string) (string, string) {
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		return strings.TrimSuffix(text[:i], "\r"), text[i+1:]
	}
	return strings.TrimSuffix(text, "\r"), ""
}
