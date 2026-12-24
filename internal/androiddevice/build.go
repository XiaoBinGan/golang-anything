package androiddevice

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/XiaoBinGan/golang-anything/internal/toolchain"
)

// DefaultABIs are built when no --abi is given: phones and emulators. The
// generated JVM driver needs API 26, so the 32-bit x86 emulator is opt-in.
var DefaultABIs = []ABI{Arm64, Armv7, X86_64}

// BuildOptions selects the bounded Go c-shared Android build. It builds the
// port's cmd/portlib package with the NDK's clang for each ABI. JNI method
// wrappers and the dexed diff driver remain a separate layer.
type BuildOptions struct {
	CrateDir string
	ABIs     []string
	API      int
	NDK      string
	Out      string
}

// BuiltLibrary is one c-shared library installed under jniLibs.
type BuiltLibrary struct {
	ABI  string `json:"abi"`
	Path string `json:"path"`
}

// BuildReport is the result of a bounded Android build.
type BuildReport struct {
	NDK       string         `json:"ndk"`
	API       int            `json:"api"`
	Libraries []BuiltLibrary `json:"libraries"`
}

type androidTarget struct {
	abi    ABI
	goarch string
	goarm  string
	prefix string
}

func targetFor(abi ABI) (androidTarget, error) {
	switch abi {
	case Arm64:
		return androidTarget{abi: abi, goarch: "arm64", prefix: "aarch64-linux-android"}, nil
	case Armv7:
		return androidTarget{abi: abi, goarch: "arm", goarm: "7", prefix: "armv7a-linux-androideabi"}, nil
	case X86_64:
		return androidTarget{abi: abi, goarch: "amd64", prefix: "x86_64-linux-android"}, nil
	case X86:
		return androidTarget{abi: abi, goarch: "386", prefix: "i686-linux-android"}, nil
	}
	return androidTarget{}, fmt.Errorf("unknown Android ABI `%s`", abi)
}

func ndkHostTag() string {
	switch runtime.GOOS {
	case "darwin":
		return "darwin-x86_64"
	case "windows":
		return "windows-x86_64"
	default:
		return "linux-x86_64"
	}
}

func validNDK(path string) error {
	bin := filepath.Join(path, "toolchains", "llvm", "prebuilt", ndkHostTag(), "bin")
	if !isDirectory(bin) {
		return fmt.Errorf("no toolchains/llvm/prebuilt/%s/bin", ndkHostTag())
	}
	return nil
}

func newestNDK(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	type candidate struct {
		key  versionKey
		path string
	}
	found := make([]candidate, 0, len(entries))
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if !isFile(filepath.Join(path, "source.properties")) || validNDK(path) != nil {
			continue
		}
		found = append(found, candidate{key: versionKeyOf(entry.Name()), path: path})
	}
	if len(found) == 0 {
		return ""
	}
	best := found[0]
	for _, item := range found[1:] {
		if best.key.compare(item.key) < 0 {
			best = item
		}
	}
	return best.path
}

// NDKRoot mirrors upstream's lookup order: explicit --ndk, the NDK environment
// variables, the SDK's newest complete ndk/ folder, then the usual SDK paths.
func NDKRoot(explicit string) (string, error) {
	if explicit != "" {
		if err := validNDK(explicit); err != nil {
			return "", fmt.Errorf("%s is not a usable Android NDK (%v)", explicit, err)
		}
		return explicit, nil
	}
	for _, name := range []string{"ANDROID_NDK_HOME", "ANDROID_NDK_ROOT"} {
		if value := os.Getenv(name); value != "" {
			if err := validNDK(value); err != nil {
				return "", fmt.Errorf("%s is set to %s, which is not a usable Android NDK (%v): point it at an installed NDK or unset it", name, value, err)
			}
			return value, nil
		}
	}
	for _, candidate := range sdkCandidates() {
		if candidate == "" {
			continue
		}
		if ndk := newestNDK(filepath.Join(candidate, "ndk")); ndk != "" {
			return ndk, nil
		}
	}
	return "", fmt.Errorf("Android NDK not found: set ANDROID_NDK_HOME, pass `--ndk <path>`, or install one with `sdkmanager \"ndk;28.0.13004108\"`")
}

func ndkLinker(bin string, target androidTarget, api int) (string, error) {
	name := fmt.Sprintf("%s%d-clang", target.prefix, api)
	if runtime.GOOS == "windows" {
		withExe := name + ".exe"
		if isFile(filepath.Join(bin, withExe)) {
			return filepath.Join(bin, withExe), nil
		}
		if isFile(filepath.Join(bin, name+".cmd")) {
			return filepath.Join(bin, name+".cmd"), nil
		}
	}
	path := filepath.Join(bin, name)
	if !isFile(path) {
		return "", fmt.Errorf("no NDK linker for API %d at %s; this NDK does not ship that API level, lower `--api` (minimum %d)", api, path, DefaultAPI)
	}
	return path, nil
}

// BuildAndroid compiles cmd/portlib once per ABI into <out>/<abi>/libport.so.
// Build failures remove the partial file; an earlier library at that path is
// replaced only after the new build succeeds.
func BuildAndroid(ctx context.Context, opts BuildOptions) (BuildReport, error) {
	if opts.API == 0 {
		opts.API = DefaultAPI
	}
	if opts.API < DefaultAPI {
		return BuildReport{}, fmt.Errorf("--api %d is too low: the generated Java runtime needs API %d+ (java.util.Optional, java.util.function, ThreadLocal.withInitial)", opts.API, DefaultAPI)
	}
	crate, err := filepath.Abs(opts.CrateDir)
	if err != nil {
		return BuildReport{}, err
	}
	if info, statErr := os.Stat(filepath.Join(crate, "cmd", "portlib", "main.go")); statErr != nil || info.IsDir() {
		return BuildReport{}, fmt.Errorf("%s has no cmd/portlib/main.go yet: run `golang-anything build --fast %s` once so the c-shared port source exists", crate, crate)
	}
	abiNames := opts.ABIs
	if len(abiNames) == 0 {
		abiNames = make([]string, 0, len(DefaultABIs))
		for _, abi := range DefaultABIs {
			abiNames = append(abiNames, abi.String())
		}
	}
	abis := make([]ABI, 0, len(abiNames))
	seen := map[ABI]bool{}
	for _, name := range abiNames {
		abi, err := ParseABI(name)
		if err != nil {
			return BuildReport{}, err
		}
		if !seen[abi] {
			seen[abi] = true
			abis = append(abis, abi)
		}
	}
	ndk, err := NDKRoot(opts.NDK)
	if err != nil {
		return BuildReport{}, err
	}
	bin := filepath.Join(ndk, "toolchains", "llvm", "prebuilt", ndkHostTag(), "bin")
	out := opts.Out
	if out == "" {
		out = filepath.Join(crate, "jniLibs")
	}
	if abs, absErr := filepath.Abs(out); absErr == nil {
		out = abs
	}
	report := BuildReport{NDK: ndk, API: opts.API}
	for _, abi := range abis {
		target, err := targetFor(abi)
		if err != nil {
			return BuildReport{}, err
		}
		linker, err := ndkLinker(bin, target, opts.API)
		if err != nil {
			return BuildReport{}, err
		}
		destDir := filepath.Join(out, abi.String())
		if err := os.MkdirAll(destDir, 0o755); err != nil {
			return BuildReport{}, err
		}
		dest := filepath.Join(destDir, "libport.so")
		tmp, err := os.CreateTemp(destDir, ".libport-*.so")
		if err != nil {
			return BuildReport{}, err
		}
		tmpPath := tmp.Name()
		if err := tmp.Close(); err != nil {
			os.Remove(tmpPath)
			return BuildReport{}, err
		}
		_ = os.Remove(tmpPath)
		buildCtx, cancel := context.WithTimeout(ctx, buildTimeout)
		cmd := exec.CommandContext(buildCtx, toolchain.Go(), "build", "-buildmode=c-shared", "-o", tmpPath, "./cmd/portlib")
		cmd.Dir = crate
		cmd.Stdout = os.Stderr
		cmd.Stderr = os.Stderr
		env := append(os.Environ(),
			"CGO_ENABLED=1",
			"GOOS=android",
			"GOARCH="+target.goarch,
			"CC="+linker,
			"GOWORK=off",
		)
		if target.goarm != "" {
			env = append(env, "GOARM="+target.goarm)
		}
		cmd.Env = env
		err = cmd.Run()
		cancel()
		if err != nil {
			os.Remove(tmpPath)
			return BuildReport{}, fmt.Errorf("go build --target %s: %w", abi, err)
		}
		if err := os.Rename(tmpPath, dest); err != nil {
			os.Remove(tmpPath)
			return BuildReport{}, err
		}
		report.Libraries = append(report.Libraries, BuiltLibrary{ABI: abi.String(), Path: dest})
	}
	return report, nil
}

// BuildEnv returns the environment keys the bounded build adds for one ABI. It
// is exported for command planners and tests that need to reproduce the build
// without starting a compiler.
func BuildEnv(ndk string, api int, abi ABI) ([]string, error) {
	target, err := targetFor(abi)
	if err != nil {
		return nil, err
	}
	linker, err := ndkLinker(filepath.Join(ndk, "toolchains", "llvm", "prebuilt", ndkHostTag(), "bin"), target, api)
	if err != nil {
		return nil, err
	}
	env := []string{"CGO_ENABLED=1", "GOOS=android", "GOARCH=" + target.goarch, "CC=" + linker, "GOWORK=off"}
	if target.goarm != "" {
		env = append(env, "GOARM="+target.goarm)
	}
	return env, nil
}
