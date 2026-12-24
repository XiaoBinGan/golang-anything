package androiddevice

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/diff"
	"github.com/XiaoBinGan/golang-anything/internal/recording"
)

// DiffOptions drives a prebuilt Android diff driver JAR. The driver is the
// upstream JVM contract: rustanything.RustAnythingDriver diff targets cases out
// with a -Drust-anything.lib.<name>=<remote so> property. Building that wrapper
// is outside this bounded path; the transport and comparison are complete.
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

type androidManifest struct {
	Crate   string `json:"crate"`
	Unit    string `json:"unit"`
	LibName string `json:"lib_name"`
}

func readAndroidManifest(crateDir string) (androidManifest, error) {
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return androidManifest{}, fmt.Errorf("reading Android manifest: %w", err)
	}
	var manifest androidManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return androidManifest{}, fmt.Errorf("reading Android manifest: %w", err)
	}
	return manifest, nil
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

// Diff runs the prebuilt JVM driver over adb and compares its answers with the
// recorded cases using the same outcome rules as the host diff.
func Diff(ctx context.Context, opts DiffOptions) (diff.Outcome, error) {
	crate, err := filepath.Abs(opts.CrateDir)
	if err != nil {
		return diff.Outcome{}, err
	}
	manifest, err := readAndroidManifest(crate)
	if err != nil {
		return diff.Outcome{}, err
	}
	language, err := androidLanguage(manifest.Unit)
	if err != nil {
		return diff.Outcome{}, err
	}
	if err := CheckLanguage(language); err != nil {
		return diff.Outcome{}, err
	}
	work := filepath.Join(crate, "work", "android-device", "diff")
	if err := os.MkdirAll(work, 0o755); err != nil {
		return diff.Outcome{}, err
	}
	driverJar := opts.DriverJar
	if driverJar == "" {
		driverJar = filepath.Join(work, "driver.jar")
	}
	if info, statErr := os.Stat(driverJar); statErr != nil || info.IsDir() {
		return diff.Outcome{}, fmt.Errorf("no Android diff driver at %s; provide --android-driver JAR exposing rustanything.RustAnythingDriver (driver wrapper generation is outside this bounded path)", driverJar)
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
	localOut := filepath.Join(work, "diff.json")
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
