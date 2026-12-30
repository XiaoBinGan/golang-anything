package recording

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

// ImportedClosure returns the files of a unit and every repository file their static imports
// reach, directly or through another import. It follows TS/JS imports (including tsconfig paths
// and workspace packages), Python imports, and Ruby require_relative, each file once by its real
// path. Type-only TS imports, dependencies, build output, and files outside root are left out.
// Import reading is best effort: an unreadable file contributes no imports but stays in the
// result, so SnapshotFiles still reports it.
func ImportedClosure(root string, files []string, language Language) []string {
	switch language {
	case "", LangTS:
		return tsImportClosure(root, files)
	case LangPython:
		return pythonImportClosure(root, files)
	case LangRuby:
		return rubyImportClosure(root, files)
	default:
		return append([]string(nil), files...)
	}
}

// SnapshotOf hashes a unit together with the repository files its imports reach. It is the
// snapshot a recording keeps after the static import walk, before V8 `ran` files are added.
// A Go snapshot covers the package and its first-party module imports, keyed from the nearest
// module root; its package folder is taken from the selected files.
func SnapshotOf(root string, files []string, language Language) (Snapshot, error) {
	if language == LangGo && len(files) > 0 {
		first := files[0]
		if !filepath.IsAbs(first) {
			first = filepath.Join(realPath(root), filepath.FromSlash(first))
		}
		rootPath := realPath(root)
		folder, err := filepath.Rel(rootPath, filepath.Dir(first))
		if err != nil {
			return Snapshot{}, err
		}
		manifest := VerifyManifest{
			InspectionManifest: InspectionManifest{Language: LangGo},
			Root:               rootPath,
			Unit:               filepath.ToSlash(folder),
		}
		return snapshotForManifest(manifest, files, nil)
	}
	return SnapshotFiles(root, ImportedClosure(root, files, language))
}

// repositoryClosure walks import edges from files. Paths returned by imports are absolute; the
// result is sorted, slash-separated paths from the canonical repository root. Every reached file
// is checked against root and the blocked directory names before it is queued.
func repositoryClosure(root string, files []string, blocked map[string]bool, imports func(file string, source []byte) []string) []string {
	canonicalRoot := realPath(root)
	seen := make(map[string]bool, len(files))
	var result []string
	var todo []string
	add := func(path string) {
		key := filepath.Clean(path)
		if real, err := filepath.EvalSymlinks(key); err == nil {
			key = real
		}
		if seen[key] {
			return
		}
		seen[key] = true
		todo = append(todo, key)
		relative, err := filepath.Rel(canonicalRoot, key)
		if err != nil {
			relative = key
		}
		result = append(result, filepath.ToSlash(relative))
	}
	for _, file := range files {
		path := file
		if !filepath.IsAbs(path) {
			path = filepath.Join(canonicalRoot, filepath.FromSlash(file))
		}
		add(path)
	}
	for len(todo) > 0 {
		file := todo[0]
		todo = todo[1:]
		source, err := originalBytes(file)
		if err != nil {
			continue
		}
		for _, found := range imports(file, source) {
			real, err := filepath.EvalSymlinks(found)
			if err != nil {
				continue
			}
			if !insideImportRoot(canonicalRoot, real, blocked) {
				continue
			}
			add(real)
		}
	}
	sort.Strings(result)
	return result
}

// insideImportRoot reports whether a real path is under the repository and passes no directory
// named in blocked.
func insideImportRoot(root, path string, blocked map[string]bool) bool {
	relative, err := filepath.Rel(root, path)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return false
	}
	for _, part := range strings.Split(filepath.ToSlash(relative), "/") {
		if blocked[part] {
			return false
		}
	}
	return true
}

func regularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// tsImportClosure ports gate::with_local_imports: aliases come from the tsconfig nearest each
// starting file (first pattern wins), and workspace packages come from the repository's
// package.json files. Imports resolve through aliases first, then relative/absolute paths or
// workspace packages, with Node's .js-to-.ts source fallbacks.
func tsImportClosure(root string, files []string) []string {
	canonicalRoot := realPath(root)
	aliases := tsAliasesForFiles(canonicalRoot, files)
	workspace := tsWorkspaceSources(canonicalRoot)
	blocked := map[string]bool{"node_modules": true}
	return repositoryClosure(canonicalRoot, files, blocked, func(file string, source []byte) []string {
		text := strings.ToValidUTF8(string(source), "\uFFFD")
		var found []string
		for _, imp := range tsClosureImports(file, text) {
			if imp.typeOnly {
				continue
			}
			if target, ok := resolveTSImport(canonicalRoot, aliases, workspace, filepath.Dir(file), imp.specifier); ok {
				found = append(found, target)
			}
		}
		return found
	})
}

// tsClosureImport is one literal import the closure needs to follow.
type tsClosureImport struct {
	specifier string
	typeOnly  bool
}

type tsWorkspaceSource struct {
	name string
	src  string
}

func tsAliasesForFiles(root string, files []string) ts.PathAliases {
	entries := make([]ts.PathAlias, 0)
	seen := map[string]bool{}
	for _, file := range files {
		path := file
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, filepath.FromSlash(file))
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			continue
		}
		dir := filepath.ToSlash(filepath.Dir(relative))
		if dir == "." {
			dir = ""
		}
		nearest := (ts.PathAliases{}).Nearest(root, dir)
		for _, entry := range nearest.Entries {
			if !seen[entry.Pattern] {
				seen[entry.Pattern] = true
				entries = append(entries, entry)
			}
		}
	}
	return ts.PathAliases{Entries: entries}
}

func tsWorkspaceSources(root string) []tsWorkspaceSource {
	workspace, err := ts.Discover(root)
	if err != nil {
		return nil
	}
	var sources []tsWorkspaceSource
	for _, pkg := range workspace.Packages {
		if pkg.Dir == "" || pkg.Name == "" {
			continue
		}
		src := root
		if pkg.SrcRoot != "" {
			src = filepath.Join(root, filepath.FromSlash(pkg.SrcRoot))
		}
		sources = append(sources, tsWorkspaceSource{name: pkg.Name, src: src})
	}
	return sources
}

func resolveTSImport(root string, aliases ts.PathAliases, workspace []tsWorkspaceSource, dir, spec string) (string, bool) {
	first := func(base string) (string, bool) {
		for _, candidate := range tsSourceCandidates(base) {
			if regularFile(candidate) {
				return candidate, true
			}
		}
		return "", false
	}
	for _, base := range aliases.Candidates(spec) {
		if found, ok := first(filepath.Join(root, filepath.FromSlash(base))); ok {
			return found, true
		}
	}
	var path string
	switch {
	case strings.HasPrefix(spec, "."):
		path = filepath.Join(dir, filepath.FromSlash(spec))
	case strings.HasPrefix(spec, "/"):
		path = filepath.FromSlash(spec)
	default:
		for _, target := range tsWorkspaceTargets(workspace, spec) {
			if found, ok := first(target); ok {
				return found, true
			}
		}
		return "", false
	}
	if regularFile(path) {
		return path, true
	}
	return first(path)
}

func tsWorkspaceTargets(packages []tsWorkspaceSource, spec string) []string {
	for _, pkg := range packages {
		if spec == pkg.name {
			return []string{filepath.Join(pkg.src, "index")}
		}
		if rest, ok := strings.CutPrefix(spec, pkg.name+"/"); ok {
			target := filepath.Join(pkg.src, filepath.FromSlash(rest))
			return []string{target, filepath.Join(target, "index")}
		}
	}
	return nil
}

// tsSourceCandidates is gate::source_candidates: the path itself and the source extensions
// record's resolve hook tries, replacing .mjs/.cjs/.jsx with .mts/.cts/.tsx first.
func tsSourceCandidates(path string) []string {
	text := filepath.ToSlash(path)
	for _, replacement := range [][2]string{{".mjs", ".mts"}, {".cjs", ".cts"}, {".jsx", ".tsx"}} {
		if stem, ok := strings.CutSuffix(text, replacement[0]); ok {
			return []string{path, filepath.FromSlash(stem + replacement[1])}
		}
	}
	stem, _ := strings.CutSuffix(text, ".js")
	var out []string
	for _, suffix := range []string{"", ".ts", ".tsx", ".mts", ".js", ".mjs", "/index.ts", "/index.mts", "/index.js"} {
		out = append(out, filepath.FromSlash(stem+suffix))
	}
	return out
}

var pythonImportOnce sync.Once
var pythonImportCache *regexp.Regexp

func pythonImport() *regexp.Regexp {
	pythonImportOnce.Do(func() {
		pythonImportCache = regexp.MustCompile(`(?m)^[ \t]*(?:from[ \t]+(\.*)([\w.]*)[ \t]+import[ \t]+\(?([\w, \t]+)|import[ \t]+([\w., \t]+))`)
	})
	return pythonImportCache
}

func pythonImportClosure(root string, files []string) []string {
	blocked := map[string]bool{"node_modules": true, ".git": true, "site-packages": true, "__pycache__": true}
	return repositoryClosure(root, files, blocked, func(file string, source []byte) []string {
		if !utf8.Valid(source) {
			return nil
		}
		here := filepath.Dir(file)
		var found []string
		for _, match := range pythonImport().FindAllStringSubmatch(string(source), -1) {
			if modules := match[4]; modules != "" {
				for _, raw := range strings.Split(modules, ",") {
					module := strings.Fields(raw)
					if len(module) == 0 {
						continue
					}
					found = append(found, pythonModuleFiles(here, module[0])...)
					found = append(found, pythonModuleFiles(root, module[0])...)
				}
				continue
			}
			dots := len(match[1])
			module := match[2]
			bases := []string{here, root}
			if dots > 0 {
				base := here
				for i := 1; i < dots; i++ {
					parent := filepath.Dir(base)
					if parent == "" {
						parent = root
					}
					base = parent
				}
				bases = []string{base}
			}
			for _, base := range bases {
				found = append(found, pythonModuleFiles(base, module)...)
				// from pkg import sub: a name that is itself a module.
				for _, raw := range strings.Split(match[3], ",") {
					name := strings.Fields(raw)
					if len(name) == 0 {
						continue
					}
					found = append(found, pythonModuleFiles(base, module+"."+name[0])...)
				}
			}
		}
		return found
	})
}

func pythonModuleFiles(base, dotted string) []string {
	parts := strings.Split(dotted, ".")
	nonempty := false
	for _, part := range parts {
		if part != "" {
			nonempty = true
			break
		}
	}
	if !nonempty {
		return nil
	}
	path := base
	for _, part := range parts {
		if part != "" {
			path = filepath.Join(path, part)
		}
	}
	var found []string
	for _, candidate := range []string{path + ".py", filepath.Join(path, "__init__.py")} {
		if regularFile(candidate) {
			found = append(found, candidate)
		}
	}
	return found
}

var rubyRequireRelativeOnce sync.Once
var rubyRequireRelativeCache *regexp.Regexp

func rubyRequireRelative() *regexp.Regexp {
	rubyRequireRelativeOnce.Do(func() {
		rubyRequireRelativeCache = regexp.MustCompile(`(?m)^[ \t]*require_relative[ \t(]+['"]([^'"]+)['"]`)
	})
	return rubyRequireRelativeCache
}

func rubyImportClosure(root string, files []string) []string {
	blocked := map[string]bool{"node_modules": true, ".git": true, "site-packages": true, "__pycache__": true}
	return repositoryClosure(root, files, blocked, func(file string, source []byte) []string {
		if !utf8.Valid(source) {
			return nil
		}
		here := filepath.Dir(file)
		var found []string
		for _, match := range rubyRequireRelative().FindAllStringSubmatch(string(source), -1) {
			target := filepath.Join(here, filepath.FromSlash(match[1]))
			if filepath.Ext(target) == "" {
				target += ".rb"
			}
			if regularFile(target) {
				found = append(found, target)
			}
		}
		return found
	})
}
