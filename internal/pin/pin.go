// Package pin ports the pinned clock/random configuration from rust-anything's src/pin.rs.
package pin

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	File   = "pinned.json"
	NowMS  = "RUST_ANYTHING_NOW_MS"
	Seed   = "RUST_ANYTHING_SEED"
	Case   = "RUST_ANYTHING_CASE"
	Helper = "src/port/pinned.rs"
)

// Pin holds the fixed clock and PRNG seed for a recording.
type Pin struct {
	NowMS int64  `json:"now_ms"`
	Seed  uint32 `json:"seed"`
}

// Default returns upstream's default pin.
func Default() Pin { return Pin{NowMS: 1_700_000_000_000, Seed: 1} }

// Supported reports whether pinning applies to a manifest language/kind pair.
func Supported(language, kind string) bool {
	return language == "python" || (language == "typescript" && kind == "napi")
}

// Load reads pinned.json. A missing file is not pinned; malformed or non-UTF-8 is an error.
func Load(crateDir string) (*Pin, error) {
	path := filepath.Join(crateDir, File)
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !json.Valid(raw) {
		return nil, fmt.Errorf("reading %s (`now_ms`, `seed`): invalid JSON", path)
	}
	var p Pin
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("reading %s (`now_ms`, `seed`): %w", path, err)
	}
	return &p, nil
}

// Save atomically writes pinned.json.
func Save(crateDir string, p Pin) error {
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	path := filepath.Join(crateDir, File)
	tmp, err := os.CreateTemp(crateDir, ".pinned-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(raw)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(name, path)
	}
	if werr != nil {
		_ = os.Remove(name)
	}
	return werr
}

// Disable removes pinned.json when present.
func Disable(crateDir string) error {
	err := os.Remove(filepath.Join(crateDir, File))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// ApplyEnviron sets or clears pinned variables in an environment slice.
func ApplyEnviron(env []string, p *Pin) []string {
	out := make([]string, 0, len(env)+3)
	for _, item := range env {
		name, _, _ := strings.Cut(item, "=")
		if name == NowMS || name == Seed || name == Case {
			continue
		}
		out = append(out, item)
	}
	if p != nil {
		out = append(out, NowMS+"="+strconv.FormatInt(p.NowMS, 10), Seed+"="+strconv.FormatUint(uint64(p.Seed), 10), "TZ=UTC")
	}
	return out
}

// Standard returns the pinned environment values, or nil when not pinned.
func Standard(crateDir string) (map[string]string, error) {
	p, err := Load(crateDir)
	if err != nil || p == nil {
		return nil, err
	}
	return map[string]string{NowMS: strconv.FormatInt(p.NowMS, 10), Seed: strconv.FormatUint(uint64(p.Seed), 10), "TZ": "UTC"}, nil
}
