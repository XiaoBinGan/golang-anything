// Package gobuildcache keeps a sealed, reusable build of one generated Go helper in a crate's
// work/ folder. Go's own cache still compiles packages, but `go run` links (and starts the go
// command) on every call; a generated driver or timer changes far less often than the cases it
// answers. The seal names both the source inputs and the linked binary, so a source edit or a
// replaced binary is rebuilt rather than trusted.
package gobuildcache

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"

	"github.com/XiaoBinGan/golang-anything/internal/fingerprint"
	"github.com/XiaoBinGan/golang-anything/internal/toolchain"
)

const (
	cacheVersion = 1
	sealSuffix   = ".seal"
)

type sealFile struct {
	Version int    `json:"version"`
	Sources string `json:"sources"`
	Binary  string `json:"binary"`
}

// Command returns a command for work/<name>, building ./<pkg> into it first when the seal is
// absent or no longer matches. pkg is a package path relative to crateDir, for example
// "./cmd/godriver". The returned command has no arguments yet; callers add the case/output paths.
func Command(crateDir, pkg, name string) (*exec.Cmd, error) {
	if filepath.Base(name) != name || name == "." || name == ".." {
		return nil, fmt.Errorf("cache name %q must be a single file name", name)
	}
	abs, err := filepath.Abs(crateDir)
	if err != nil {
		return nil, err
	}
	binary := filepath.Join(abs, "work", name)
	sealPath := binary + sealSuffix
	sources, err := SourcesFingerprint(abs)
	if err != nil {
		return nil, err
	}
	if CacheMatches(sealPath, binary, sources) {
		return exec.Command(binary), nil
	}

	if err := os.MkdirAll(filepath.Dir(binary), 0o755); err != nil {
		return nil, err
	}
	// Build beside the final file and rename only after a successful build. A failed compile must
	// not leave a half-written binary for the next run to discover.
	tmp := binary + ".new"
	_ = os.Remove(tmp)
	defer os.Remove(tmp)
	build := exec.Command(toolchain.Go(), "build", "-o", tmp, pkg)
	build.Dir = abs
	var stderr bytes.Buffer
	build.Stderr = &stderr
	if err := build.Run(); err != nil {
		return nil, fmt.Errorf("building %s: %w: %s", pkg, err, stderr.String())
	}
	raw, err := os.ReadFile(tmp)
	if err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, binary); err != nil {
		return nil, err
	}
	seal := sealFile{Version: cacheVersion, Sources: sources, Binary: fingerprint.Of(raw)}
	body, err := json.Marshal(seal)
	if err != nil {
		return nil, err
	}
	sealTmp := sealPath + ".new"
	if err := os.WriteFile(sealTmp, append(body, '\n'), 0o644); err != nil {
		return nil, err
	}
	if err := os.Rename(sealTmp, sealPath); err != nil {
		return nil, err
	}
	return exec.Command(binary), nil
}

// CacheMatches verifies the seal and the binary it names. A binary replaced by hand no longer
// matches its seal; a source edit no longer matches the recorded source fingerprint.
func CacheMatches(sealPath, binary, sources string) bool {
	raw, err := os.ReadFile(sealPath)
	if err != nil {
		return false
	}
	var seal sealFile
	if err := json.Unmarshal(raw, &seal); err != nil {
		return false
	}
	if seal.Version != cacheVersion || seal.Sources != sources {
		return false
	}
	info, err := os.Stat(binary)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return false
	}
	compiled, err := os.ReadFile(binary)
	if err != nil {
		return false
	}
	return seal.Binary == fingerprint.Of(compiled)
}

// SourcesFingerprint hashes every file that can affect a Go build in this crate, plus the nearest
// module files above it. work/ is the build output, target/, node_modules/, .git/ and the tool's
// own .golang-anything/ state are not source. cases.jsonl and recorded-from.json are deliberately
// not inputs: fuzz temporarily replaces the recording before asking the already-built driver to
// answer new calls.
func SourcesFingerprint(crateDir string) (string, error) {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "gobuildcache-v%d\x00%s\x00%s\x00%s\x00GOFLAGS=%s\x00GOOS=%s\x00GOARCH=%s\x00CGO_ENABLED=%s\x00",
		cacheVersion, runtime.GOOS, runtime.GOARCH, runtime.Version(),
		os.Getenv("GOFLAGS"), os.Getenv("GOOS"), os.Getenv("GOARCH"), os.Getenv("CGO_ENABLED"))
	err := filepath.WalkDir(crateDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			switch d.Name() {
			case "work", "target", "node_modules", ".git", ".golang-anything":
				if path != crateDir {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		base := d.Name()
		if base == "cases.jsonl" || base == "recorded-from.json" {
			return nil
		}
		return appendFingerprintFile(&buf, filepath.ToSlash(path), path)
	})
	if err != nil {
		return "", err
	}
	// go.mod/go.sum can live above the crate (the sample crates share this repository's module).
	// Include the first module found walking up, with go.work and its sum next to it.
	dir, err := filepath.Abs(crateDir)
	if err != nil {
		return "", err
	}
	for {
		names, readErr := os.ReadDir(dir)
		if readErr == nil {
			var modules []string
			for _, entry := range names {
				if entry.IsDir() {
					continue
				}
				switch entry.Name() {
				case "go.mod", "go.sum", "go.work", "go.work.sum":
					modules = append(modules, entry.Name())
				}
			}
			if len(modules) > 0 {
				sort.Strings(modules)
				for _, module := range modules {
					if err := appendFingerprintFile(&buf, "module:"+module, filepath.Join(dir, module)); err != nil {
						return "", err
					}
				}
				break
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return fingerprint.Of(buf.Bytes()), nil
}

func appendFingerprintFile(buf *bytes.Buffer, name, path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	fmt.Fprintf(buf, "%s\x00%d\x00", name, len(raw))
	buf.Write(raw)
	buf.WriteByte(0)
	return nil
}
