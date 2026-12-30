package recording

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

const (
	closureField     = "closure"
	closureVersion   = 2
	uncoveredVerdict = "the recording's fingerprint does not cover"
	legacyRecordHint = "rust-anything"
)

// legacyFingerprint computes the fingerprint rust-anything 5.2 and earlier took of a TS/JS unit:
// relative imports only, with every reached path kept exactly as the relative import spelled it.
func legacyFingerprint(manifest VerifyManifest) (Snapshot, bool) {
	files, found, err := unitFiles(manifest.Root, manifest.Unit)
	if err != nil || !found {
		return Snapshot{}, false
	}
	snapshot, err := SnapshotFiles(manifest.Root, legacyClosure(manifest.Root, files))
	if err != nil {
		return Snapshot{}, false
	}
	return snapshot, true
}

// legacyClosure is the import walk of rust-anything 5.2 and earlier. It follows only relative,
// non-type-only TS/JS imports and preserves `..` in reached path spellings, which matters for the
// old fingerprint. It exists only to check a recording made by that version.
func legacyClosure(root string, files []string) []string {
	seen := make(map[string]string, len(files))
	var todo []string
	add := func(file string) bool {
		file = filepath.ToSlash(file)
		key := legacyPathKey(file)
		if _, present := seen[key]; present {
			return false
		}
		seen[key] = file
		todo = append(todo, file)
		return true
	}
	for _, file := range files {
		add(file)
	}
	for len(todo) > 0 {
		file := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		raw, err := originalBytes(filepath.Join(root, filepath.FromSlash(file)))
		if err != nil {
			continue
		}
		text := strings.ToValidUTF8(string(raw), "\uFFFD")
		for _, imp := range tsClosureImports(filepath.Join(root, filepath.FromSlash(file)), text) {
			if !strings.HasPrefix(imp.specifier, ".") || imp.typeOnly {
				continue
			}
			found, ok := resolveLegacyTSImport(root, file, imp.specifier)
			if !ok {
				continue
			}
			add(found)
		}
	}
	out := make([]string, 0, len(seen))
	for _, file := range seen {
		out = append(out, file)
	}
	sort.Slice(out, func(i, j int) bool { return legacyPathLess(out[i], out[j]) })
	return out
}

// legacyComponents are the path components Rust's Path compares: repeated separators and "."
// are ignored, while ".." stays a component of its own.
func legacyComponents(path string) []string {
	path = filepath.ToSlash(path)
	parts := strings.Split(path, "/")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" && part != "." {
			out = append(out, part)
		}
	}
	return out
}

func legacyPathKey(path string) string {
	return strings.Join(legacyComponents(path), "/")
}

// legacyPathLess orders paths the way Rust's PathBuf does: component by component, with
// ParentDir before Normal. A raw spelling's "." does not take part in the order.
func legacyPathLess(left, right string) bool {
	a, b := legacyComponents(left), legacyComponents(right)
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] == b[i] {
			continue
		}
		if a[i] == ".." {
			return true
		}
		if b[i] == ".." {
			return false
		}
		return a[i] < b[i]
	}
	return len(a) < len(b)
}

var legacyTSTries = [...]string{
	"", ".ts", ".tsx", ".mts", ".cts", ".js", ".mjs", ".cjs",
	"/index.ts", "/index.tsx", "/index.js", "/index.mjs",
}

// resolveLegacyTSImport resolves spec from from the way the old walk did: append each tried
// suffix to the uncleaned relative path, then fall back from .js/.mjs/.cjs to .ts.
func resolveLegacyTSImport(root, from, spec string) (string, bool) {
	base := legacyJoin(legacyDir(from), filepath.ToSlash(spec))
	trimmed := strings.TrimSuffix(base, filepath.Ext(base))
	jsToTS := false
	switch strings.ToLower(filepath.Ext(base)) {
	case ".js", ".mjs", ".cjs":
		jsToTS = true
	}
	for _, suffix := range legacyTSTries {
		if found, ok := acceptLegacyTSImport(root, base+suffix); ok {
			return found, true
		}
	}
	if jsToTS {
		if found, ok := acceptLegacyTSImport(root, trimmed+".ts"); ok {
			return found, true
		}
	}
	return "", false
}

func acceptLegacyTSImport(root, relative string) (string, bool) {
	clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(relative)))
	if clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return "", false
	}
	for _, part := range strings.Split(clean, "/") {
		if part == "node_modules" {
			return "", false
		}
	}
	if !regularFile(filepath.Join(root, filepath.FromSlash(relative))) {
		return "", false
	}
	return filepath.ToSlash(relative), true
}

// legacyDir is Path::parent without cleaning `..` away, as Rust keeps it.
func legacyDir(file string) string {
	file = filepath.ToSlash(file)
	at := strings.LastIndexByte(file, '/')
	switch {
	case at < 0:
		return "."
	case at == 0:
		return "/"
	default:
		return file[:at]
	}
}

// legacyJoin is Path::join for a relative base and specifier, preserving `..` components.
func legacyJoin(dir, spec string) string {
	if dir == "" || dir == "." {
		return spec
	}
	if strings.HasSuffix(dir, "/") {
		return dir + spec
	}
	return dir + "/" + spec
}

// legacyVerdict decides whether a recording without a closure field was fingerprinted the old
// way and is still valid under it. handled is false when this is not such a recording. When
// handled is true, problem is empty if the old fingerprint still stands, or names the imports
// that old fingerprint never covered.
func legacyVerdict(saved map[string]any, manifest VerifyManifest, crateDir string) (problem string, handled bool) {
	recorded, _ := saved["fingerprint"].(string)
	if saved[closureField] != nil || (manifest.Language != "" && manifest.Language != LangTS) {
		return "", false
	}
	legacy, ok := legacyFingerprint(manifest)
	if !ok || legacy.Hash != recorded {
		return "", false
	}
	files, found, err := unitFiles(manifest.Root, manifest.Unit)
	if err != nil || !found {
		files = nil
	}
	covered := make(map[string]bool)
	for _, file := range legacyClosure(manifest.Root, files) {
		real, err := filepath.EvalSymlinks(filepath.Join(manifest.Root, filepath.FromSlash(file)))
		if err != nil {
			continue
		}
		if abs, err := filepath.Abs(real); err == nil {
			real = abs
		}
		covered[filepath.Clean(real)] = true
	}
	realRoot := realPath(manifest.Root)
	var uncovered []string
	for _, file := range ImportedClosure(manifest.Root, files, manifest.Language) {
		path := filepath.Join(realRoot, filepath.FromSlash(file))
		if real, err := filepath.EvalSymlinks(path); err == nil {
			path = real
		}
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}
		if covered[filepath.Clean(path)] {
			continue
		}
		relative, err := filepath.Rel(realRoot, path)
		if err != nil {
			relative = path
		}
		uncovered = append(uncovered, filepath.ToSlash(relative))
	}
	if len(uncovered) == 0 {
		return "", true
	}
	const shown = 3
	names := strings.Join(uncovered[:min(shown, len(uncovered))], ", ")
	if len(uncovered) > shown {
		names += fmt.Sprintf(" and %d more", len(uncovered)-shown)
	}
	return fmt.Sprintf(
		"%s imports %s through tsconfig `paths` or workspace packages that %s (%s): it was "+
			"recorded by an older %s. Re-run `%s record %s` so a change to them is noticed",
		manifest.Unit, countLines(uint64(len(uncovered)), "file"), uncoveredVerdict, names,
		legacyRecordHint, legacyRecordHint, crateDir,
	), true
}
