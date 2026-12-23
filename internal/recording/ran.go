package recording

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// RanField is the key under which recorded-from.json keeps the original's files that the
// recorded cases ran, as paths from the repository root. V8 coverage supplies them for TS/JS;
// the fingerprint covers them even when the import walk does not reach them.
const RanField = "ran"

// extensions returns the source extensions of a recording language, as upstream's
// Lang::extensions does. A file whose extension is in this set can be counted as ran.
func (language Language) extensions() []string {
	switch language {
	case "", LangTS:
		return []string{"ts", "mts", "cts", "js", "mjs", "cjs", "tsx", "jsx", "vue", "svelte", "astro"}
	case LangPython:
		return []string{"py"}
	case LangC:
		return []string{"c", "h"}
	case LangGo:
		return []string{"go"}
	case LangRuby:
		return []string{"rb"}
	case LangJava:
		return []string{"java"}
	case LangKotlin:
		return []string{"kt"}
	case LangPhp:
		return []string{"php"}
	case LangCSharp:
		return []string{"cs"}
	case LangPowerShell:
		return []string{"ps1", "psm1"}
	case LangSwift:
		return []string{"swift"}
	default:
		return nil
	}
}

// realPath resolves a directory to the absolute real path upstream uses as its canonical root,
// falling back to the absolute cleaned spelling when the directory cannot be resolved.
func realPath(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	path = filepath.Clean(path)
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}

func withinRoot(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	if err != nil || filepath.IsAbs(relative) {
		return false
	}
	return relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// ranIn resolves the saved `ran` paths to real files under the repository root. Paths that no
// longer exist, name a folder, or leave the root are dropped, as upstream's ran_in does.
func ranIn(saved map[string]any, manifest VerifyManifest) ([]string, bool) {
	raw, ok := saved[RanField].([]any)
	if !ok {
		return nil, false
	}
	root := realPath(manifest.Root)
	var ran []string
	for _, item := range raw {
		name, ok := item.(string)
		if !ok {
			continue
		}
		path := name
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, filepath.FromSlash(name))
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			continue
		}
		info, err := os.Stat(real)
		if err != nil || !info.Mode().IsRegular() || !withinRoot(root, real) {
			continue
		}
		ran = append(ran, real)
	}
	return ran, true
}

// RanFiles returns the files saved in recorded-from.json under `ran` that still exist, as
// absolute real paths. The second result is false when the recording has no `ran` array, which
// upstream reads as "unknown" rather than "none".
func RanFiles(crateDir string, manifest VerifyManifest) ([]string, bool) {
	saved, ok := readRecordedFrom(crateDir)
	if !ok {
		return nil, false
	}
	return ranIn(saved, manifest)
}

// ranRelative is the saved `ran` list as slash-separated paths from the repository root, ready
// for SnapshotFiles. Missing or non-file entries are dropped like in ran_in.
func ranRelative(saved map[string]any, manifest VerifyManifest) []string {
	ran, _ := ranIn(saved, manifest)
	root := realPath(manifest.Root)
	out := make([]string, 0, len(ran))
	for _, path := range ran {
		relative, err := filepath.Rel(root, path)
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			continue
		}
		out = append(out, filepath.ToSlash(relative))
	}
	return out
}

func hasDrive(path string) bool {
	if len(path) < 3 {
		return false
	}
	c := path[0]
	return (c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z') && path[1] == ':' && (path[2] == '/' || path[2] == '\\')
}

func isLocalFileURL(value string) bool {
	if !strings.HasPrefix(value, "file://") {
		return false
	}
	rest := value[7:]
	host, _, hasSlash := strings.Cut(rest, "/")
	if host == "" || strings.EqualFold(host, "localhost") {
		return true
	}
	// Some V8 coverage reports percent-encode the whole absolute path.
	if hasSlash || !strings.Contains(rest, "%") {
		return false
	}
	decoded, err := url.PathUnescape(rest)
	if err != nil {
		return false
	}
	return (strings.HasPrefix(decoded, "/") && !strings.HasPrefix(decoded, "//")) || hasDrive(decoded)
}

// fileURLPath is the local path a file:// URL names, percent-decoded. An empty authority and
// localhost are local. On Windows the slash before a drive is dropped when the root is a drive
// path; under a Unix root it stays part of the path.
func fileURLPath(value, root string) (string, bool) {
	if !isLocalFileURL(value) {
		return "", false
	}
	rest := value[7:]
	if host, tail, hasSlash := strings.Cut(rest, "/"); strings.EqualFold(host, "localhost") {
		if hasSlash {
			rest = "/" + tail
		} else {
			rest = "/"
		}
	} else if host == "" && hasSlash {
		rest = "/" + tail
	}
	decoded, err := url.PathUnescape(rest)
	if err != nil {
		return "", false
	}
	if strings.HasPrefix(decoded, "/") && hasDrive(decoded[1:]) && hasDrive(root) {
		return decoded[1:], true
	}
	return decoded, true
}

func positiveCount(value any) bool {
	number, ok := value.(json.Number)
	if !ok {
		return false
	}
	count, err := strconv.ParseUint(string(number), 10, 64)
	return err == nil && count > 0
}

// ranInReports reads V8 coverage reports and returns the original's files that ran: under the
// repository root, not in node_modules or a Rust crate, with a source extension of the unit's
// language. Paths are canonical and sorted.
func ranInReports(reports []any, manifest VerifyManifest) []string {
	root := realPath(manifest.Root)
	extensions := make(map[string]bool)
	for _, extension := range manifest.Language.extensions() {
		extensions[extension] = true
	}
	seen := make(map[string]bool)
	for _, report := range reports {
		object, ok := report.(map[string]any)
		if !ok {
			continue
		}
		results, _ := object["result"].([]any)
		for _, result := range results {
			script, ok := result.(map[string]any)
			if !ok {
				continue
			}
			functions, _ := script["functions"].([]any)
			ran := false
			for _, fn := range functions {
				function, ok := fn.(map[string]any)
				if !ok {
					continue
				}
				ranges, _ := function["ranges"].([]any)
				for _, r := range ranges {
					coverage, ok := r.(map[string]any)
					if ok && positiveCount(coverage["count"]) {
						ran = true
						break
					}
				}
				if ran {
					break
				}
			}
			if !ran {
				continue
			}
			scriptURL, ok := script["url"].(string)
			if !ok {
				continue
			}
			named, ok := fileURLPath(scriptURL, root)
			if !ok {
				continue
			}
			path, err := filepath.EvalSymlinks(named)
			if err != nil {
				continue
			}
			if !withinRoot(root, path) {
				continue
			}
			relative, err := filepath.Rel(root, path)
			if err != nil {
				continue
			}
			extension := strings.TrimPrefix(filepath.Ext(path), ".")
			if !extensions[extension] {
				continue
			}
			if strings.Contains(filepath.ToSlash(relative), "node_modules/") {
				continue
			}
			inCrate := false
			for dir := filepath.Dir(path); dir != root && withinRoot(root, dir); dir = filepath.Dir(dir) {
				if info, err := os.Stat(filepath.Join(dir, "Cargo.toml")); err == nil && info.Mode().IsRegular() {
					inCrate = true
					break
				}
			}
			if !inCrate {
				seen[path] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for path := range seen {
		out = append(out, path)
	}
	sort.Strings(out)
	return out
}

// NodeRan returns the original's files that V8 coverage reports in dir show ran, as absolute
// real paths. A missing directory has no reports; an unreadable or malformed report fails the
// whole set, as upstream's node_ran does.
func NodeRan(dir string, manifest VerifyManifest) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []string{}, nil
		}
		return nil, fmt.Errorf("reading Node.js coverage directory %s: %w", dir, err)
	}
	var reports []any
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("inspecting Node.js coverage report %s: %w", path, err)
		}
		if !info.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("reading Node.js coverage report %s: %w", path, err)
		}
		report, err := decodeJSONValue(data)
		if err != nil {
			return nil, fmt.Errorf("parsing Node.js coverage report %s: %w", path, err)
		}
		reports = append(reports, report)
	}
	return ranInReports(reports, manifest), nil
}

// snapshotWithRan hashes the unit's files plus the ran files the import walk did not reach. Both
// lists are slash-separated paths from root; a file reached by both is hashed once, by its real
// path, matching upstream's snapshot_with.
func snapshotWithRan(root string, files, ran []string) (Snapshot, error) {
	realRoot := realPath(root)
	seen := make(map[string]bool, len(files)+len(ran))
	combined := make([]string, 0, len(files)+len(ran))
	key := func(relative string) string {
		path := filepath.Join(root, filepath.FromSlash(relative))
		if real, err := filepath.EvalSymlinks(path); err == nil {
			return real
		}
		if abs, err := filepath.Abs(path); err == nil {
			return abs
		}
		return path
	}
	for _, file := range files {
		k := key(file)
		if !seen[k] {
			seen[k] = true
			combined = append(combined, file)
		}
	}
	for _, file := range ran {
		k := key(file)
		if seen[k] {
			continue
		}
		if !withinRoot(realRoot, k) {
			continue
		}
		relative, err := filepath.Rel(realRoot, k)
		if err != nil {
			return Snapshot{}, err
		}
		seen[k] = true
		combined = append(combined, filepath.ToSlash(relative))
	}
	return SnapshotFiles(root, combined)
}

func manifestUnitFiles(manifest VerifyManifest) ([]string, bool, error) {
	if manifest.Files != nil {
		return manifest.Files, true, nil
	}
	return unitFiles(manifest.Root, manifest.Unit)
}

// OriginalDigests is the live evidence to compare across agent turns: the SHA-256 of every file
// the unit covers now, including imports that ran under V8 coverage and files `ran` saved. The
// second result is false when the unit or one of its files cannot be read.
func OriginalDigests(crateDir string, manifest VerifyManifest) (FileDigests, bool) {
	files, found, err := manifestUnitFiles(manifest)
	if err != nil || !found {
		return nil, false
	}
	var ran []string
	if saved, ok := readRecordedFrom(crateDir); ok {
		ran = ranRelative(saved, manifest)
	}
	files = ImportedClosure(manifest.Root, files, manifest.Language)
	snapshot, err := snapshotWithRan(manifest.Root, files, ran)
	if err != nil {
		return nil, false
	}
	return snapshot.Digests, true
}
