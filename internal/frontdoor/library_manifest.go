package frontdoor

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// libraryUnitManifest is the part of a bridged unit's golang-anything.json a
// library front door reads: the public API unit it ports, its language, and the
// exports the bridge deliberately kept in the original.
type libraryUnitManifest struct {
	Unit     string `json:"unit"`
	Language string `json:"language"`
	Crate    string `json:"crate_name"`
	JsOnly   []struct {
		Name string `json:"name"`
	} `json:"js_only"`
}

// libraryUnitInfo reads a unit crate's bridge manifest when it has one. A crate
// without a manifest remains valid for callers that wire the state by hand; a
// manifest that is present but malformed is reported rather than silently
// dropping the exports it says stayed in the original.
func libraryUnitInfo(crateDir string) (libraryUnitManifest, bool, error) {
	path := filepath.Join(crateDir, "golang-anything.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return libraryUnitManifest{}, false, nil
		}
		return libraryUnitManifest{}, true, fmt.Errorf("reading %s: %w", path, err)
	}
	var manifest libraryUnitManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return libraryUnitManifest{}, true, fmt.Errorf("parsing %s: %w", path, err)
	}
	return manifest, true, nil
}

// libraryManifestKept lists the non-empty export names a bridge kept in the
// original, in manifest order.
func libraryManifestKept(manifest libraryUnitManifest) []string {
	out := make([]string, 0, len(manifest.JsOnly))
	for _, kept := range manifest.JsOnly {
		if kept.Name != "" {
			out = append(out, kept.Name)
		}
	}
	return out
}

// cargoUnitCrateInfo reports how a wired unit crate must be linked into the
// front door: a crate with a Python module or a global allocator feature turns
// its defaults off so two units do not define the same native entry points.
func cargoUnitCrateInfo(crateDir string) (noDefaultFeatures bool) {
	raw, err := os.ReadFile(filepath.Join(crateDir, "Cargo.toml"))
	if err != nil {
		return false
	}
	inFeatures := false
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			header := trimmed
			if end := strings.IndexByte(header, ']'); end >= 0 {
				header = strings.TrimSpace(header[:end+1])
			}
			inFeatures = header == "[features]"
			continue
		}
		if !inFeatures {
			continue
		}
		key, ok := cargoDependencyKey(trimmed)
		if !ok {
			continue
		}
		if key == "python-module" || key == "global-allocator" {
			return true
		}
	}
	return false
}
