package diff

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/gobuildcache"
	"github.com/XiaoBinGan/golang-anything/internal/toolchain"
)

// driverCacheEntry binds a cached driver binary to the source and toolchain that produced it.
// The binary checksum makes a replaced binary stale even when the key still names it.
type driverCacheEntry struct {
	Key    string `json:"key"`
	SHA256 string `json:"sha256"`
}

// driverBuildKey hashes the inputs that change the generated driver binary: the crate's Go build
// sources and module metadata, the selected Go toolchain, and environment choices that affect the
// build. Work files and the temporary cases recording are deliberately excluded: fuzz replaces
// cases.jsonl while the driver runs, so including it would rebuild on every call.
func driverBuildKey(crateDir string) (string, error) {
	goBin := toolchain.Go()
	version, err := exec.Command(goBin, "version").Output()
	if err != nil {
		return "", fmt.Errorf("identifying the Go toolchain: %w", err)
	}
	h := sha256.New()
	fmt.Fprintf(h, "toolchain\x00%s\x00%s\x00", goBin, strings.TrimSpace(string(version)))
	if path, err := exec.LookPath(goBin); err == nil {
		if info, err := os.Stat(path); err == nil {
			fmt.Fprintf(h, "toolchain-file\x00%s\x00%d\x00%d\x00", path, info.Size(), info.ModTime().UnixNano())
		}
	}
	fmt.Fprintf(h, "host\x00%s\x00%s\x00", runtime.GOOS, runtime.GOARCH)
	for _, name := range []string{
		"GOOS", "GOARCH", "CGO_ENABLED", "GOFLAGS", "GOWORK", "GOTOOLCHAIN", "GOEXPERIMENT", "GO111MODULE",
		"CC", "CXX", "CGO_CFLAGS", "CGO_CPPFLAGS", "CGO_CXXFLAGS", "CGO_LDFLAGS", "CGO_FFLAGS",
		"GO386", "GOAMD64", "GOARM", "GOARM64", "GOMIPS", "GOMIPS64", "GOPPC64", "GORISCV64", "GOWASM",
	} {
		fmt.Fprintf(h, "env\x00%s\x00%s\x00", name, os.Getenv(name))
	}
	if envFile, err := goEnvFile(); err == nil && envFile != "" {
		_ = hashDriverFile(h, envFile, "go-env")
	}

	err = filepath.WalkDir(crateDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".golang-anything", ".rust-anything", "work", "node_modules", "target":
				if path != crateDir {
					return filepath.SkipDir
				}
			}
			return nil
		}
		name := d.Name()
		if name == "go.mod" || name == "go.sum" || name == "go.work" || name == "go.work.sum" ||
			filepath.ToSlash(relPath(crateDir, path)) == "vendor/modules.txt" {
			return hashDriverFile(h, path, relPath(crateDir, path))
		}
		if strings.HasSuffix(name, "_test.go") {
			return nil
		}
		switch strings.ToLower(filepath.Ext(name)) {
		case ".go", ".s", ".c", ".cc", ".cpp", ".cxx", ".h", ".hh", ".hpp", ".syso":
			return hashDriverFile(h, path, relPath(crateDir, path))
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// goEnvFile is the persistent `go env -w` configuration, if the user has one. GOENV=off
// disables it; an unset GOENV uses the platform's default user config directory.
func goEnvFile() (string, error) {
	if env := os.Getenv("GOENV"); env != "" {
		if env == "off" {
			return "", nil
		}
		return env, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "go", "env"), nil
}

func relPath(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return rel
}

// hashDriverFile adds a path-length-content frame so two different file lists cannot hash the same.
func hashDriverFile(h io.Writer, path, label string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	fmt.Fprintf(h, "file\x00%s\x00%d\x00", filepath.ToSlash(label), info.Size())
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	_, err = io.WriteString(h, "\x00")
	return err
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func driverCachePaths(crateDir string) (dir, binary, manifest string) {
	dir = filepath.Join(crateDir, "work", "driver-cache")
	return dir, filepath.Join(dir, "godriver"), filepath.Join(dir, "godriver.json")
}

func validCachedDriver(binary, manifest, key string) bool {
	raw, err := os.ReadFile(manifest)
	if err != nil {
		return false
	}
	var entry driverCacheEntry
	if err := json.Unmarshal(raw, &entry); err != nil || entry.Key != key || len(entry.SHA256) != sha256.Size*2 {
		return false
	}
	sum, err := fileSHA256(binary)
	return err == nil && sum == entry.SHA256
}

// buildCachedDriver builds cmd/godriver into the cache unless a binary matching this exact
// source/toolchain key is already there. The build runs first and on its own: the case paths are
// arguments to the driver, not to the compiler.
func buildCachedDriver(crateDir string) (string, error) {
	key, err := driverBuildKey(crateDir)
	if err != nil {
		return "", err
	}
	dir, binary, manifest := driverCachePaths(crateDir)
	if validCachedDriver(binary, manifest, key) {
		return binary, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	tmp := filepath.Join(dir, fmt.Sprintf("godriver.build-%d", os.Getpid()))
	if err := os.Remove(tmp); err != nil && !os.IsNotExist(err) {
		return "", err
	}
	defer os.Remove(tmp)
	build := exec.Command(toolchain.Go(), "build", "-o", tmp, "./cmd/godriver")
	build.Dir = crateDir
	var stderr bytes.Buffer
	build.Stdout = os.Stderr
	build.Stderr = io.MultiWriter(os.Stderr, &stderr)
	if err := build.Run(); err != nil {
		if tail := strings.TrimSpace(stderr.String()); tail != "" {
			return "", fmt.Errorf("building the driver: %w\n%s", err, tail)
		}
		return "", fmt.Errorf("building the driver: %w", err)
	}
	sum, err := fileSHA256(tmp)
	if err != nil {
		return "", err
	}
	if err := os.Rename(tmp, binary); err != nil {
		return "", err
	}
	raw, err := json.Marshal(driverCacheEntry{Key: key, SHA256: sum})
	if err != nil {
		return "", err
	}
	tmpManifest := manifest + fmt.Sprintf(".tmp-%d", os.Getpid())
	if err := os.WriteFile(tmpManifest, raw, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmpManifest, manifest); err != nil {
		_ = os.Remove(tmpManifest)
		return "", err
	}
	return binary, nil
}

// driverCommand returns the cached, verified generated driver. A source change or a replaced
// binary misses the cache and is rebuilt; a dead work/godriver left by an older build is never
// executed on trust.
func driverCommand(crateDir string) (*exec.Cmd, error) {
	binary, err := buildCachedDriver(crateDir)
	if err != nil {
		return nil, err
	}
	return exec.Command(binary), nil
}

// A sealed cached build is an optional fast path for callers that can reuse it.
const driverCacheBinary = "godriver-cache"

func cachedDriverCommand(crateDir string) (*exec.Cmd, error) {
	return gobuildcache.Command(crateDir, "./cmd/godriver", driverCacheBinary)
}

func PrepareDriverCached(crateDir string) error {
	_, err := cachedDriverCommand(crateDir)
	return err
}

func RunDriverCached(crateDir string) ([]cases.Case, error) {
	if cmd, err := cachedDriverCommand(crateDir); err == nil && cmd != nil {
		return runDriverMode(crateDir, true)
	}
	return runDriver(crateDir)
}
