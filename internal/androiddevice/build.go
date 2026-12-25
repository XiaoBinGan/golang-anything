package androiddevice

import (
	"context"
	"debug/elf"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/XiaoBinGan/golang-anything/internal/toolchain"
)

// androidPageSize is the ELF segment alignment Android requires for 64-bit
// libraries. The NDK clang driver may already align to 16 KB, but the build
// states it explicitly and verifies the result before installing the library.
const androidPageSize = 16 * 1024

// pageAlignmentFlags is passed through CGO_LDFLAGS to the NDK linker. It is
// upstream android.rs's 16 KB segment alignment made explicit for the Go
// c-shared linker.
const pageAlignmentFlags = "-Wl,-z,max-page-size=16384 -Wl,-z,common-page-size=16384"

// DefaultABIs are built when no --abi is given: phones and emulators. The
// generated JVM driver needs API 26, so the 32-bit x86 emulator is opt-in.
var DefaultABIs = []ABI{Arm64, Armv7, X86_64}

// BuildOptions selects the bounded Go c-shared Android build. It builds the
// port's cmd/portlib package with the NDK's clang for each ABI and overlays a
// generated JNI shim into that package so the generated diff driver can call
// go_answer_into. The Java/Kotlin driver and its dexed JAR are produced by Diff.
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

// BuildAndroid compiles cmd/portlib once per ABI into
// <out>/<abi>/lib<name>.so, where name comes from the manifest and defaults to
// port, as upstream android.rs names its JNI library. Build failures remove
// the partial file; an earlier library at that path is replaced only after the
// new build succeeds.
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
	if _, _, err := CheckAndroidManifest(crate); err != nil {
		return BuildReport{}, err
	}
	if info, statErr := os.Stat(filepath.Join(crate, "cmd", "portlib", "main.go")); statErr != nil || info.IsDir() {
		return BuildReport{}, fmt.Errorf("%s has no cmd/portlib/main.go yet: run `golang-anything build --fast %s` once so the c-shared port source exists", crate, crate)
	}
	inputs, err := androidInputsDigest(crate)
	if err != nil {
		return BuildReport{}, err
	}
	record, present, err := loadAndroidBuildRecord(crate)
	if err != nil {
		return BuildReport{}, err
	}
	if !present || record.Inputs != inputs {
		record = emptyAndroidBuildRecord(inputs)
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
	libName, err := androidBuildLibraryName(crate)
	if err != nil {
		return BuildReport{}, err
	}
	overlay, err := androidJNIOverlay(crate)
	if err != nil {
		return BuildReport{}, err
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
		dest := filepath.Join(destDir, "lib"+libName+".so")
		tmp, err := os.CreateTemp(destDir, ".lib-*.so")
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
		cmd := exec.CommandContext(buildCtx, toolchain.Go(), "build", "-buildmode=c-shared", "-overlay="+overlay, "-o", tmpPath, "./cmd/portlib")
		cmd.Dir = crate
		cmd.Stdout = os.Stderr
		cmd.Stderr = os.Stderr
		env := append(os.Environ(),
			"CGO_ENABLED=1",
			"GOOS=android",
			"GOARCH="+target.goarch,
			"CC="+linker,
			"CGO_LDFLAGS="+pageAlignmentFlags,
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
		if err := checkPageSize(abi, tmpPath); err != nil {
			os.Remove(tmpPath)
			return BuildReport{}, err
		}
		current, err := androidInputsDigest(crate)
		if err != nil {
			os.Remove(tmpPath)
			return BuildReport{}, err
		}
		if current != inputs {
			os.Remove(tmpPath)
			return BuildReport{}, fmt.Errorf("the sources of %s changed while building; run the command again", crate)
		}
		artifact, err := fileSHA256(tmpPath)
		if err != nil {
			os.Remove(tmpPath)
			return BuildReport{}, err
		}
		if err := os.Rename(tmpPath, dest); err != nil {
			os.Remove(tmpPath)
			return BuildReport{}, err
		}
		record.Inputs = inputs
		record.Artifacts[abi.String()] = artifact
		if err := saveAndroidBuildRecord(crate, record); err != nil {
			return BuildReport{}, fmt.Errorf("recording what %s was built from: %w", dest, err)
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
	env := []string{"CGO_ENABLED=1", "GOOS=android", "GOARCH=" + target.goarch, "CC=" + linker, "CGO_LDFLAGS=" + pageAlignmentFlags, "GOWORK=off"}
	if target.goarm != "" {
		env = append(env, "GOARM="+target.goarm)
	}
	return env, nil
}

// checkPageSize verifies every LOAD segment of a 64-bit Android library is
// aligned to 16 KB. This is upstream android.rs's check_page_size, applied to
// the Go c-shared artifact directly instead of parsing llvm-readelf output.
func checkPageSize(abi ABI, library string) error {
	if abi != Arm64 && abi != X86_64 {
		return nil
	}
	file, err := elf.Open(library)
	if err != nil {
		return fmt.Errorf("checking %s: %w", library, err)
	}
	defer file.Close()

	loads := 0
	misaligned := 0
	firstAlignment := uint64(0)
	for _, program := range file.Progs {
		if program.Type != elf.PT_LOAD {
			continue
		}
		loads++
		if program.Align < androidPageSize {
			if misaligned == 0 {
				firstAlignment = program.Align
			}
			misaligned++
		}
	}
	if loads == 0 {
		return fmt.Errorf("checking %s: the library has no LOAD segments", library)
	}
	if misaligned > 0 {
		noun := "segments"
		verb := "are"
		if misaligned == 1 {
			noun = "segment"
			verb = "is"
		}
		return fmt.Errorf("checking %s: %d LOAD %s %s not 16 KB aligned (first alignment %d bytes)", library, misaligned, noun, verb, firstAlignment)
	}
	return nil
}

// androidJNIOverlay writes the generated JNI shim into the build work folder
// and returns a Go build overlay that adds it to cmd/portlib. The generated
// C file is never written into the crate's source tree, so two builds or an
// interrupted build cannot leave a stray C file behind and provenance sees
// only the user's inputs.
func androidJNIOverlay(crate string) (string, error) {
	work := filepath.Join(crate, "work", "android-device", "jni")
	if err := os.RemoveAll(work); err != nil {
		return "", err
	}
	if err := os.MkdirAll(work, 0o755); err != nil {
		return "", err
	}
	shim, err := filepath.Abs(filepath.Join(work, "android_jni_bridge.c"))
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(shim, []byte(androidJNIBridgeC), 0o644); err != nil {
		return "", err
	}
	// The overlay adds a Go-visible C source to cmd/portlib without touching
	// disk. Go canonicalizes paths on macOS, where /var is a link to
	// /private/var, so both sides of the mapping must be canonical or the
	// added file silently does not match the package being built.
	portlib := filepath.Join(crate, "cmd", "portlib")
	portlibResolved, err := filepath.EvalSymlinks(portlib)
	if err != nil {
		return "", fmt.Errorf("resolving cmd/portlib for the JNI overlay: %w", err)
	}
	shimResolved, err := filepath.EvalSymlinks(shim)
	if err != nil {
		return "", fmt.Errorf("resolving the generated JNI shim: %w", err)
	}
	for n := 0; ; n++ {
		name := "golang_anything_android_jni.c"
		if n > 0 {
			name = fmt.Sprintf("golang_anything_android_jni_%d.c", n)
		}
		virtual := filepath.Join(portlibResolved, name)
		if _, statErr := os.Stat(virtual); statErr == nil {
			continue
		}
		raw, marshalErr := json.Marshal(map[string]any{"Replace": map[string]string{virtual: shimResolved}})
		if marshalErr != nil {
			return "", marshalErr
		}
		overlay := filepath.Join(work, "overlay.json")
		if writeErr := os.WriteFile(overlay, append(raw, '\n'), 0o644); writeErr != nil {
			return "", writeErr
		}
		return overlay, nil
	}
}
