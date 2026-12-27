package record

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// goRecorderCacheSchema versions the recorder cache key. The generated recorder is a fresh module
// on every record; compiling it with `go run` made every recording pay the Go command's build
// startup. A content-addressed executable keeps that work across recordings without trusting a
// binary just because it has a familiar filename.
const goRecorderCacheSchema = "golang-anything/go-recorder-cache@1"

// goRecorderCommand returns the generated recorder for these sources. The first call for a source
// state builds it; later calls execute the cached file. A changed generated driver, unit source,
// module file or build environment changes the key, so stale code cannot answer.
func goRecorderCommand(ctx context.Context, driverDir, work, packageDir string) (*exec.Cmd, error) {
	cache, err := goRecorderCacheFile(driverDir, work, packageDir)
	if err != nil {
		// Hashing only serves reuse. `go run` remains the safe fallback for an unreadable input.
		cmd := exec.CommandContext(ctx, "go", "run", "-mod=mod", ".")
		cmd.Dir = driverDir
		return cmd, nil
	}
	cmd := exec.CommandContext(ctx, cache)
	cmd.Dir = driverDir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if info, statErr := os.Stat(cache); statErr == nil && info.Mode().IsRegular() && info.Size() > 0 {
		return cmd, nil
	}
	if err := os.MkdirAll(filepath.Dir(cache), 0o755); err != nil {
		cmd := exec.CommandContext(ctx, "go", "run", "-mod=mod", ".")
		cmd.Dir = driverDir
		return cmd, nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(cache), ".go-recorder-build-*")
	if err != nil {
		cmd := exec.CommandContext(ctx, "go", "run", "-mod=mod", ".")
		cmd.Dir = driverDir
		return cmd, nil
	}
	tmpName := tmp.Name()
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return nil, fmt.Errorf("preparing the Go recorder cache: %w", err)
	}
	if err := os.Remove(tmpName); err != nil {
		return nil, fmt.Errorf("preparing the Go recorder cache: %w", err)
	}
	build := exec.CommandContext(ctx, "go", "build", "-mod=mod", "-o", tmpName, ".")
	build.Dir = driverDir
	build.Env = append(os.Environ(), "GOWORK=off")
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		_ = os.Remove(tmpName)
		return nil, fmt.Errorf("recording the Go package failed: building its recorder: %w", err)
	}
	if err := os.Rename(tmpName, cache); err != nil {
		if info, statErr := os.Stat(cache); statErr == nil && info.Mode().IsRegular() {
			_ = os.Remove(tmpName)
			return cmd, nil
		}
		_ = os.Remove(tmpName)
		return nil, fmt.Errorf("caching the Go recorder: %w", err)
	}
	return cmd, nil
}

func goRecorderCacheFile(driverDir, work, packageDir string) (string, error) {
	key, err := goRecorderFingerprint(driverDir, packageDir)
	if err != nil {
		return "", err
	}
	name := "go-recorder-" + key
	goos := runtime.GOOS
	if value := os.Getenv("GOOS"); value != "" {
		goos = value
	}
	if goos == "windows" {
		name += ".exe"
	}
	return filepath.Join(work, "cache", name), nil
}

func goRecorderFingerprint(driverDir, packageDir string) (string, error) {
	driverAbs, err := filepath.Abs(driverDir)
	if err != nil {
		return "", err
	}
	packageAbs, err := filepath.Abs(packageDir)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	field := func(label, value string) {
		fmt.Fprintf(h, "%s\x00%d\x00%s\x00", label, len(value), value)
	}
	field("schema", goRecorderCacheSchema)
	field("runtime", runtime.Version())
	field("goos", runtime.GOOS)
	field("goarch", runtime.GOARCH)
	for _, name := range []string{"GOOS", "GOARCH", "CGO_ENABLED", "GOFLAGS", "GOTOOLCHAIN", "GOROOT", "GOEXPERIMENT", "GOAMD64", "GOARM", "GOARM64"} {
		value, ok := os.LookupEnv(name)
		field("env/"+name, fmt.Sprintf("%t:%s", ok, value))
	}

	seen := map[string]bool{}
	var files []string
	add := func(path string) {
		clean := filepath.Clean(path)
		if !seen[clean] {
			seen[clean] = true
			files = append(files, clean)
		}
	}
	// The whole generated module: go.mod/go.sum, the recorder main, and for a standalone unit the
	// copied package sources.
	if err := filepath.WalkDir(driverAbs, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path != driverAbs && (d.Name() == ".git" || d.Name() == "work") {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() {
			add(path)
		}
		return nil
	}); err != nil {
		return "", err
	}
	// For a package inside a larger module the driver imports the original package rather than
	// copying it. Hash that package's non-test Go files too.
	entries, err := os.ReadDir(packageAbs)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.Type().IsRegular() && strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			add(filepath.Join(packageAbs, name))
		}
	}
	// Module and workspace files decide dependency resolution. GOWORK is forced off for recording,
	// but go.work is still useful to include when present so external duplicate copies do not share
	// a key accidentally.
	for dir := packageAbs; ; dir = filepath.Dir(dir) {
		for _, name := range []string{"go.mod", "go.sum", "go.work", "go.work.sum"} {
			path := filepath.Join(dir, name)
			if info, statErr := os.Stat(path); statErr == nil && info.Mode().IsRegular() {
				add(path)
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
	}
	sort.Strings(files)
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		rel, err := filepath.Rel(driverAbs, path)
		if err != nil {
			rel = path
		}
		field("path", filepath.ToSlash(rel))
		sum := sha256.Sum256(raw)
		field("sha256", hex.EncodeToString(sum[:]))
	}
	_, _ = io.WriteString(h, "end")
	return hex.EncodeToString(h.Sum(nil)), nil
}
