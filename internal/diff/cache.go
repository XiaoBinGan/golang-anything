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
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/toolchain"
)

// driverCacheSchema versions the cache key. The key covers every input that can change the
// generated driver's answer: Go sources, module files, build environment and the Go runtime that
// runs this tool. A cached executable is therefore reusable only for the exact build that made it.
const driverCacheSchema = "golang-anything/driver-cache@1"

// driverCacheSeal binds a cached executable to a key, its size, its mtime and its digest.
// The fast path reads the small seal and stats the binary; a replaced or rewritten binary no
// longer matches and has to prove its digest before it is trusted.
type driverCacheSeal struct {
	Key     string `json:"key"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"mod_time"`
	SHA256  string `json:"sha256"`
}

func writeDriverCacheSeal(cache, key, digest string) {
	info, err := os.Stat(cache)
	if err != nil {
		return
	}
	raw, err := json.Marshal(driverCacheSeal{Key: key, Size: info.Size(), ModTime: info.ModTime().UnixNano(), SHA256: digest})
	if err != nil {
		return
	}
	tmp := cache + ".seal.tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return
	}
	if err := os.Rename(tmp, cache+".seal"); err != nil {
		_ = os.Remove(tmp)
	}
}

// cacheSealValid reports whether cache is the executable this key built. A missing seal is a
// cache miss: a hand-placed binary under the expected name is never trusted on its own.
func cacheSealValid(cache, key string) bool {
	raw, err := os.ReadFile(cache + ".seal")
	if err != nil {
		return false
	}
	var seal driverCacheSeal
	if json.Unmarshal(raw, &seal) != nil || seal.Key != key || len(seal.SHA256) != sha256.Size*2 {
		return false
	}
	info, err := os.Stat(cache)
	if err != nil || !info.Mode().IsRegular() || info.Size() != seal.Size {
		return false
	}
	if info.ModTime().UnixNano() == seal.ModTime {
		return true
	}
	// The metadata changed: the same file may have been touched or replaced. Only its digest
	// can tell the two apart.
	loaded, err := os.ReadFile(cache)
	if err != nil || sha256Text(loaded) != seal.SHA256 {
		return false
	}
	writeDriverCacheSeal(cache, key, seal.SHA256)
	return true
}

// driverExecutionCommand returns the port's driver for one comparison. On the first run for a
// source state it compiles cmd/godriver into a content-addressed file; later comparisons in this
// run (and later runs with unchanged inputs) execute that file directly. Unlike the old
// work/godriver shortcut, a prebuilt file with a known name is never consulted, and a source edit
// changes the cache key so a stale binary cannot answer for the new port.
func driverExecutionCommand(crateDir string) (*exec.Cmd, error) {
	// Both the cache path and `go build -o` are resolved from crateDir; a relative path would be
	// applied twice (once as the build directory and once as the -o path).
	if abs, err := filepath.Abs(crateDir); err == nil {
		crateDir = abs
	}
	cache, err := driverCacheFile(crateDir)
	if err != nil {
		// Hashing is a cache concern, not a reason to lose the comparison: fall back to `go run`,
		// which still compiles the checked sources.
		return exec.Command(toolchain.Go(), "run", "./cmd/godriver"), nil
	}
	if cacheSealValid(cache, filepath.Base(cache)) {
		return exec.Command(cache), nil
	}
	if err := os.MkdirAll(filepath.Dir(cache), 0o755); err != nil {
		return exec.Command(toolchain.Go(), "run", "./cmd/godriver"), nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(cache), ".godriver-build-*")
	if err != nil {
		return nil, fmt.Errorf("preparing the port's driver cache: %w", err)
	}
	tmpName := tmp.Name()
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return nil, fmt.Errorf("preparing the port's driver cache: %w", err)
	}
	// go build writes a fresh executable at this path. It must not already exist.
	if err := os.Remove(tmpName); err != nil {
		return nil, fmt.Errorf("preparing the port's driver cache: %w", err)
	}
	build := exec.Command(toolchain.Go(), "build", "-o", tmpName, "./cmd/godriver")
	build.Dir = crateDir
	var compiler bytes.Buffer
	build.Stdout = &compiler
	build.Stderr = &compiler
	if err := build.Run(); err != nil {
		_ = os.Remove(tmpName)
		tail := strings.TrimSpace(compiler.String())
		if len(tail) > 2000 {
			tail = tail[len(tail)-2000:]
		}
		if tail != "" {
			return nil, fmt.Errorf("the port's driver failed: %w%s\n%s", err, goHint(err), tail)
		}
		return nil, fmt.Errorf("the port's driver failed: %w%s", err, goHint(err))
	}
	built, err := os.ReadFile(tmpName)
	if err != nil {
		_ = os.Remove(tmpName)
		return nil, fmt.Errorf("reading the port's driver: %w", err)
	}
	digest := sha256Text(built)
	if err := os.Rename(tmpName, cache); err != nil {
		// Another comparison may have installed the same content-addressed executable first
		// (Windows cannot rename over an existing file). Its contents are the same build, so use it.
		if info, statErr := os.Stat(cache); statErr == nil && info.Mode().IsRegular() {
			_ = os.Remove(tmpName)
			writeDriverCacheSeal(cache, filepath.Base(cache), digest)
			return exec.Command(cache), nil
		}
		_ = os.Remove(tmpName)
		return nil, fmt.Errorf("caching the port's driver: %w", err)
	}
	writeDriverCacheSeal(cache, filepath.Base(cache), digest)
	return exec.Command(cache), nil
}

// driverCacheFile names the executable for the crate's current driver inputs.
func driverCacheFile(crateDir string) (string, error) {
	key, err := driverFingerprint(crateDir)
	if err != nil {
		return "", err
	}
	name := "godriver-" + key
	goos := runtime.GOOS
	if value := os.Getenv("GOOS"); value != "" {
		goos = value
	}
	if goos == "windows" {
		name += ".exe"
	}
	return filepath.Join(crateDir, "work", "cache", name), nil
}

// driverFingerprint hashes the driver and the packages it links, not this tool's own binary.
// Files are sorted so filesystem walk order cannot change a cache hit into a miss.
func driverFingerprint(crateDir string) (string, error) {
	abs, err := filepath.Abs(crateDir)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	field := func(label, value string) {
		fmt.Fprintf(h, "%s\x00%d\x00%s\x00", label, len(value), value)
	}
	field("schema", driverCacheSchema)
	field("runtime", runtime.Version())
	field("goos", runtime.GOOS)
	field("goarch", runtime.GOARCH)
	for _, name := range []string{"GOOS", "GOARCH", "CGO_ENABLED", "GOFLAGS", "GOWORK", "GOTOOLCHAIN", "GOROOT", "GOEXPERIMENT", "GOAMD64", "GOARM", "GOARM64"} {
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
	err = filepath.WalkDir(abs, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path == abs {
				return nil
			}
			switch d.Name() {
			case "work", ".git", ".golang-anything", "node_modules", "__pycache__":
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		switch d.Name() {
		case "go.mod", "go.sum":
			add(path)
			return nil
		}
		if strings.HasSuffix(d.Name(), ".go") && !strings.HasSuffix(d.Name(), "_test.go") {
			add(path)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	// Module and workspace files above the crate determine dependency resolution for `go build`.
	for dir := abs; ; dir = filepath.Dir(dir) {
		for _, name := range []string{"go.work", "go.work.sum", "go.mod", "go.sum"} {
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
		rel, err := filepath.Rel(abs, path)
		if err != nil {
			rel = path
		}
		field("path", filepath.ToSlash(rel))
		field("sha256", sha256Text(raw))
	}
	_, _ = io.WriteString(h, "end")
	return hex.EncodeToString(h.Sum(nil)), nil
}

func sha256Text(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// cachedDriverCommand is the shared driver cache used by fuzz, gate and diff. One
// content-addressed executable serves all of them, so a gate does not compile the same
// generated driver twice under two cache names.
func cachedDriverCommand(crateDir string) (*exec.Cmd, error) {
	return driverExecutionCommand(crateDir)
}

// DriverCachePath returns the content-addressed driver executable, building it on a miss.
func DriverCachePath(crateDir string) (string, error) {
	cmd, err := driverExecutionCommand(crateDir)
	if err != nil {
		return "", err
	}
	return cmd.Path, nil
}

// PrepareDriverCached builds the driver before a long-running caller needs it. Fuzz starts this
// while the original is being observed, so a cold compile shares the wall clock with Node.
func PrepareDriverCached(crateDir string) error {
	_, err := DriverCachePath(crateDir)
	return err
}

// RunDriverCached answers the crate's recorded cases through the shared driver cache.
func RunDriverCached(crateDir string) ([]cases.Case, error) {
	return runDriverMode(crateDir, true)
}
