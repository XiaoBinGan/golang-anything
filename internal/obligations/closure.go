package obligations

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

// This file ports the import closure from upstream src/obligations/closure.rs. Discovery
// deliberately skips some files (database.config.ts, testing packages, generated configs); the
// closure reads a skipped file when a file already in the inventory imports it by a literal
// specifier. Imports that could still name code of the repository but cannot be followed become
// unresolved sites rather than being treated as absent.

// Directories that reading never opens, whatever the language.
var closureNever = map[string]bool{".git": true, "node_modules": true}

// Code extensions a TS closure reads. UI files and declarations alone are not included.
var closureTSSources = map[string]bool{"ts": true, "mts": true, "cts": true, "js": true, "mjs": true, "cjs": true}

// Extensions Node loads as native code: the closure recognises that code may be there, but no
// reader opens it.
var closureNative = map[string]bool{"node": true, "wasm": true}

// Extensions discovery classifies as UI rather than source. They still hold code, so an import
// that resolves to one of them is an unread code site rather than data.
var closureUI = map[string]bool{"tsx": true, "jsx": true, "vue": true, "svelte": true, "astro": true}

var closureTSExtensions = []string{"ts", "tsx", "mts", "cts", "js", "jsx", "mjs", "cjs"}

var closureTSExtensionOnce sync.Once
var closureTSExtensionCache *regexp.Regexp

func closureTSExtension() *regexp.Regexp {
	closureTSExtensionOnce.Do(func() { closureTSExtensionCache = regexp.MustCompile(`\.([cm]?[jt]s|[jt]sx)$`) })
	return closureTSExtensionCache
}

// FollowKind says what became of an import.
type FollowKind uint8

const (
	// FollowIgnored: a built-in module, a declared package, a data file or a types-only import.
	FollowIgnored FollowKind = iota
	// FollowFile: a file of the repository to read, relative to the root.
	FollowFile
	// FollowUnfollowed: repository code may hide behind the import; Reason says why it was not read.
	FollowUnfollowed
)

// Followed is the result of following one import specifier.
type Followed struct {
	Kind   FollowKind
	File   string
	Reason string
}

// Resolver decides which files an import reaches. It follows only TypeScript/JavaScript and
// Python; other languages have no import reader in this port and every import is ignored.
type Resolver struct {
	// Root is the repository root. Paths in this resolver are slash-separated and relative to it.
	Root string
	Lang Language
	// Bases are the roots where an absolute Python import is looked up.
	Bases []string
	// Declared holds package names the repository's manifests declare or are.
	Declared map[string]bool
	// Workspace holds the names of the repository's own workspace packages.
	Workspace map[string]bool
	// HasDependencies says at least one manifest declares a dependency.
	HasDependencies bool

	// aliases caches the nearest tsconfig/jsconfig aliases by directory.
	aliases map[string]ts.PathAliases
}

// Follow follows spec, imported from from. A type-only import leaves no trace at run time: it is
// followed when it resolves, but a missing target is never an unresolved site.
func (r *Resolver) Follow(from, spec string, typeOnly bool) Followed {
	switch r.Lang {
	case LangTS:
		return r.followTS(from, spec, typeOnly)
	case LangPython:
		return r.followPython(from, spec, typeOnly)
	default:
		return Followed{Kind: FollowIgnored}
	}
}

// Owns reports whether packageName, imported from from by the given specifiers (the bare package
// name when specs is empty), names code of the repository: a workspace package, a tsconfig alias
// leading to a readable file, or a Python module or namespace package present under the search
// roots.
func (r *Resolver) Owns(from, packageName string, specs []string) bool {
	tried := specs
	if len(tried) == 0 {
		tried = []string{packageName}
	}
	switch r.Lang {
	case LangTS:
		if r.Workspace[packageName] {
			return true
		}
		for _, spec := range tried {
			if r.Follow(from, spec, false).Kind == FollowFile {
				return true
			}
		}
		return false
	case LangPython:
		for _, spec := range tried {
			if r.Follow(from, spec, false).Kind == FollowFile || r.namespacePackage(from, spec) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// ClosureImport is one literal import read from a source file, as the closure queue sees it.
// TypeOnly imports are followed when they resolve but never become unresolved sites.
type ClosureImport struct {
	Specifier string
	TypeOnly  bool
	Line      uint32
}

// ClosureReader extracts the literal imports of one already-read source file. The path is
// root-relative with slash separators; source is the file's text.
type ClosureReader func(path, source string) []ClosureImport

// ClosureResult is the files read by the closure queue, in read order (the starting inventory
// first, then newly reached files in breadth-first order), and the sites an import could not be
// followed from. Each unresolved site is listed under every family, as in upstream's
// Depth::Whole: an unread file may hold exports as well as commands, flags, routes, environment
// reads and error paths.
type ClosureResult struct {
	Files []string
	Sites []Site
}

// Closure reads starts and every repository file their literal imports reach, including files
// discovery skipped. A file is queued and read once; a cycle therefore terminates and the first
// occurrence in the queue wins. A file that cannot be read is an error, not an empty result.
//
// This is the queue half of upstream's obligations build loop; the registry stays responsible
// for turning files into inventory drafts. TSClosure supplies the scanner for TS/JS sources.
func (r *Resolver) Closure(starts []string, read ClosureReader) (ClosureResult, error) {
	if read == nil {
		return ClosureResult{}, fmt.Errorf("closure: nil import reader")
	}
	result := ClosureResult{}
	scheduled := map[string]bool{}
	queue := make([]string, 0, len(starts))
	for _, start := range starts {
		path, ok := normalizePath(start)
		if !ok {
			return result, fmt.Errorf("closure: start path %q leaves the repository", start)
		}
		if !scheduled[path] {
			scheduled[path] = true
			queue = append(queue, path)
		}
	}
	for len(queue) > 0 {
		path := queue[0]
		queue = queue[1:]
		raw, err := os.ReadFile(filepath.Join(r.Root, filepath.FromSlash(path)))
		if err != nil {
			return result, fmt.Errorf("closure: read %s: %w", path, err)
		}
		result.Files = append(result.Files, path)
		for _, imp := range read(path, string(raw)) {
			switch followed := r.Follow(path, imp.Specifier, imp.TypeOnly); followed.Kind {
			case FollowFile:
				if !scheduled[followed.File] {
					scheduled[followed.File] = true
					queue = append(queue, followed.File)
				}
			case FollowUnfollowed:
				line := imp.Line
				if line == 0 {
					line = 1
				}
				for _, family := range AllFamilies {
					result.Sites = append(result.Sites, Site{
						Family: family,
						File:   path,
						Line:   line,
						Reason: followed.Reason,
					})
				}
			}
		}
	}
	return result, nil
}

// TSClosure runs Closure over TS/JS sources with this repository's ts.Scanner. It is available
// only for Resolver.Lang == LangTS; other languages need a ClosureReader for their imports.
func (r *Resolver) TSClosure(starts []string) (ClosureResult, error) {
	if r.Lang != LangTS {
		return ClosureResult{}, fmt.Errorf("closure: TSClosure needs language %s, got %q", LangTS, r.Lang)
	}
	return r.Closure(starts, func(path, source string) []ClosureImport {
		facts := ts.Scan(path, source)
		out := make([]ClosureImport, 0, len(facts.Imports))
		for _, imp := range facts.Imports {
			line := imp.Line
			if line < 0 {
				line = 0
			}
			out = append(out, ClosureImport{
				Specifier: imp.Specifier,
				TypeOnly:  imp.TypeOnly,
				Line:      uint32(line),
			})
		}
		return out
	})
}

// namespacePackage reports whether a folder of the repository without __init__.py holds the
// top-level module of spec: a namespace package (PEP 420).
func (r *Resolver) namespacePackage(from, spec string) bool {
	top := strings.SplitN(spec, ".", 2)[0]
	if top == "" {
		return false
	}
	beside := ""
	if i := strings.LastIndexByte(from, '/'); i >= 0 {
		beside = from[:i]
	}
	bases := append(append([]string(nil), r.Bases...), beside)
	for _, base := range bases {
		dir := top
		if base != "" {
			dir = base + "/" + top
		}
		if !closureSkipped(r.Root, r.Lang, dir+"/x") && isDir(r.Root, dir) {
			return true
		}
	}
	return false
}

func (r *Resolver) followPython(from, spec string, typeOnly bool) Followed {
	candidates := pythonModules(from, spec, r.Bases)
	if file := r.firstReadable(candidates); file != "" {
		return Followed{Kind: FollowFile, File: file}
	}
	if typeOnly {
		return Followed{Kind: FollowIgnored}
	}
	if hidden := r.unreadCode(candidates); hidden != "" {
		return closureNotRead(spec, hidden)
	}
	// An absolute import with no file under the search roots is an installed package; the surface
	// detector classifies it. A relative import names the repository.
	if !strings.HasPrefix(spec, ".") {
		return Followed{Kind: FollowIgnored}
	}
	// A relative import with no .py file may name the folder of a namespace package (its modules
	// are inventoried or the folder is skipped), or nothing readable: a compiled module, one
	// generated at build time, or a broken import. Nothing then proves no surface is behind it.
	folder, foundFolder := "", false
	for _, c := range candidates {
		if d, ok := strings.CutSuffix(c, "__init__.py"); ok {
			d = strings.TrimRight(d, "/")
			if isDir(r.Root, d) {
				folder, foundFolder = d, true
				break
			}
		}
	}
	if foundFolder {
		if closureSkipped(r.Root, r.Lang, folder+"/x") {
			return closureNotRead(spec, folder)
		}
		return Followed{Kind: FollowIgnored}
	}
	return Followed{Kind: FollowUnfollowed, Reason: "import \"" + spec + "\" is not followed: no file of the repository backs it (a compiled or generated module?)"}
}

func (r *Resolver) followTS(from, spec string, typeOnly bool) Followed {
	if strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../") {
		candidates := tsCandidates(from, spec)
		if file := r.firstReadable(candidates); file != "" {
			return Followed{Kind: FollowFile, File: file}
		}
		if typeOnly {
			return Followed{Kind: FollowIgnored}
		}
		if hidden := r.unreadCode(candidates); hidden != "" {
			return closureNotRead(spec, hidden)
		}
		// A file that is present and is not code (JSON, CSS, text) is data: the code that reads it
		// is read. A declarations file alone (x.d.ts) holds only types, which compilation erases
		// along with the import.
		for _, c := range candidates {
			if isFile(r.Root, c) || hasDeclarations(r.Root, c) {
				return Followed{Kind: FollowIgnored}
			}
		}
		// No file: a module generated at build time, or a broken import. It cannot be proved that
		// nothing is behind it.
		return Followed{Kind: FollowUnfollowed, Reason: "import \"" + spec + "\" is not followed: no file of the repository backs it (a generated file?)"}
	}
	if _, ok := ts.PlatformOf(spec); ok {
		return Followed{Kind: FollowIgnored}
	}
	if isAlias, file := r.alias(from, spec); isAlias {
		if file != "" {
			return Followed{Kind: FollowFile, File: file}
		}
		// A wildcard path such as `"*": ["src/*"]` matches package names too. When its target
		// does not exist, TypeScript falls back to the package, so a declared dependency is not
		// hidden behind the alias.
		if typeOnly || r.Declared[ts.PackageName(spec)] {
			return Followed{Kind: FollowIgnored}
		}
		return closureUnfollowed(spec)
	}
	if typeOnly || r.Declared[ts.PackageName(spec)] {
		return Followed{Kind: FollowIgnored}
	}
	// A bundler alias is written like a package; only those written in a way that no package has
	// (#x, ~/x, @/x) are recognised without the manifest. A repository where no manifest declares
	// a dependency says nothing about packages: a bare name is ignored there rather than making a
	// site of every import.
	aliasShaped := strings.HasPrefix(spec, "#") || strings.HasPrefix(spec, "~") || strings.HasPrefix(spec, "@/")
	if aliasShaped || r.HasDependencies {
		return closureUnfollowed(spec)
	}
	return Followed{Kind: FollowIgnored}
}

// alias reports whether spec matches an alias of the nearest tsconfig/jsconfig. found is true for
// a matching alias even when no readable file is behind it; file is empty in that case.
func (r *Resolver) alias(from, spec string) (found bool, file string) {
	dir := ""
	if i := strings.LastIndexByte(from, '/'); i >= 0 {
		dir = from[:i]
	}
	if r.aliases == nil {
		r.aliases = map[string]ts.PathAliases{}
	}
	aliases, ok := r.aliases[dir]
	if !ok {
		aliases = (ts.PathAliases{}).Nearest(r.Root, dir)
		r.aliases[dir] = aliases
	}
	bases := aliases.Candidates(spec)
	if len(bases) == 0 {
		return false, ""
	}
	for _, base := range bases {
		normalized, ok := normalizePath(base)
		if !ok {
			continue
		}
		if file := r.firstReadable(tsExpand(normalized)); file != "" {
			return true, file
		}
	}
	return true, ""
}

func (r *Resolver) firstReadable(candidates []string) string {
	for _, c := range candidates {
		if closureReadable(r.Root, r.Lang, c) {
			return c
		}
	}
	return ""
}

// unreadCode returns the first candidate that is present and is code but that the closure cannot
// read: kept in a folder no read opens, or of a form it does not read (.tsx, .jsx, .node, .wasm).
func (r *Resolver) unreadCode(candidates []string) string {
	for _, c := range candidates {
		name := c
		if i := strings.LastIndexByte(name, '/'); i >= 0 {
			name = name[i+1:]
		}
		ext := ""
		if i := strings.LastIndexByte(name, '.'); i >= 0 {
			ext = name[i+1:]
		}
		code := false
		switch r.Lang {
		case LangTS:
			code = (closureTSSources[ext] || closureUI[ext] || closureNative[ext]) && !strings.Contains(name, ".d.")
		case LangPython:
			code = ext == "py"
		}
		if code && !closureReadable(r.Root, r.Lang, c) && isFile(r.Root, c) {
			return c
		}
	}
	return ""
}

func closureNotRead(spec, file string) Followed {
	return Followed{Kind: FollowUnfollowed, Reason: "import \"" + spec + "\" is not followed: it loads " + file + ", which the scan does not read"}
}

func closureUnfollowed(spec string) Followed {
	return Followed{Kind: FollowUnfollowed, Reason: "import \"" + spec + "\" is not followed: it is neither a relative path, a resolved alias nor a declared package"}
}

// pythonModules returns the files a Python import may name, from most to least likely. A relative
// import (.x, ..a.b) starts from the file's folder; an absolute import is looked up under each
// root of bases and beside the file.
func pythonModules(from, module string, bases []string) []string {
	dots := 0
	for dots < len(module) && module[dots] == '.' {
		dots++
	}
	rest := strings.ReplaceAll(module[dots:], ".", "/")
	dir := strings.Split(from, "/")
	if len(dir) > 0 {
		dir = dir[:len(dir)-1]
	}
	join := func(base, tail string) string {
		switch {
		case tail == "":
			return base
		case base == "":
			return tail
		default:
			return base + "/" + tail
		}
	}
	var targets []string
	if dots > 0 {
		for i := 1; i < dots; i++ {
			if len(dir) == 0 {
				return nil
			}
			dir = dir[:len(dir)-1]
		}
		targets = []string{join(strings.Join(dir, "/"), rest)}
	} else if rest == "" {
		return nil
	} else {
		beside := strings.Join(dir, "/")
		seen := map[string]bool{}
		for _, base := range bases {
			if !seen[base] {
				seen[base] = true
				targets = append(targets, join(base, rest))
			}
		}
		if !seen[beside] {
			targets = append(targets, join(beside, rest))
		}
	}
	var out []string
	for _, target := range targets {
		init := "__init__.py"
		if target != "" {
			init = target + "/__init__.py"
		}
		// `from . import x` (nothing after the dots) names the package, not a module of the same
		// name.
		if rest != "" {
			out = append(out, target+".py")
		}
		out = append(out, init)
	}
	seen := map[string]bool{}
	kept := out[:0]
	for _, c := range out {
		if !seen[c] {
			seen[c] = true
			kept = append(kept, c)
		}
	}
	return kept
}

// packageRoots returns the folders in which an absolute Python import names a package of the
// repository: the parent of each top-level package (a folder with __init__.py whose parent has
// none). The result is sorted and deduplicated.
func packageRoots(root string, lang Language, files []string) []string {
	withInit := map[string]bool{}
	for _, f := range files {
		if dir, ok := strings.CutSuffix(f, "/__init__.py"); ok {
			withInit[dir] = true
		}
	}
	roots := map[string]bool{}
	for dir := range withInit {
		if closureSkipped(root, lang, dir+"/__init__.py") {
			continue
		}
		parent := ""
		if i := strings.LastIndexByte(dir, '/'); i >= 0 {
			parent = dir[:i]
		}
		if !withInit[parent] {
			roots[parent] = true
		}
	}
	out := make([]string, 0, len(roots))
	for dir := range roots {
		out = append(out, dir)
	}
	sort.Strings(out)
	return out
}

// closureSkipped reports whether path goes through a folder that reading does not open: one
// nothing reads, or one discovery skips for lang. path is slash-separated and root-relative.
func closureSkipped(root string, lang Language, path string) bool {
	parts := strings.Split(path, "/")
	dirs := len(parts) - 1
	for n := 1; n <= dirs; n++ {
		name := parts[n-1]
		if closureNever[name] || closureSkipsDir(root, lang, strings.Join(parts[:n], "/")) {
			return true
		}
	}
	return false
}

var closurePythonSkip = map[string]bool{
	"node_modules": true, "venv": true, ".venv": true, "env": true, "__pycache__": true,
	"build": true, "dist": true, "site-packages": true, ".tox": true, ".nox": true,
	"target": true, "fixtures": true, "examples": true, "docs": true,
}

func closureSkipsDir(root string, lang Language, dir string) bool {
	parent, name := "", dir
	if i := strings.LastIndexByte(dir, '/'); i >= 0 {
		parent, name = dir[:i], dir[i+1:]
	}
	switch lang {
	case LangTS:
		top, err := filepath.Abs(root)
		if err != nil {
			top = filepath.Clean(root)
		}
		parentAbs := top
		if parent != "" {
			parentAbs = filepath.Join(top, filepath.FromSlash(parent))
		}
		return ts.Skips(top, parentAbs, name)
	case LangPython:
		return closurePythonSkip[name]
	default:
		return false
	}
}

// closureReadable reports whether path is a real file of the right language outside skipped
// folders.
func closureReadable(root string, lang Language, path string) bool {
	if closureSkipped(root, lang, path) {
		return false
	}
	name := path
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	ext := ""
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		ext = name[i+1:]
	}
	rightKind := false
	switch lang {
	case LangTS:
		rightKind = closureTSSources[ext] && !strings.Contains(name, ".d.")
	case LangPython:
		rightKind = ext == "py"
	}
	return rightKind && isFile(root, path)
}

// tsCandidates returns the paths specifier, written in file, can stand for: as is, with an
// extension added or rewritten, or as a folder holding index. It is empty when the path would
// leave the root.
func tsCandidates(file, specifier string) []string {
	dir := ""
	if i := strings.LastIndexByte(file, '/'); i >= 0 {
		dir = file[:i]
	}
	base, ok := normalizePath(dir + "/" + specifier)
	if !ok {
		return nil
	}
	return tsExpand(base)
}

// tsExpand returns the paths an extensionless root-relative path can stand for.
func tsExpand(base string) []string {
	bare := closureTSExtension().ReplaceAllString(base, "")
	out := []string{base}
	for _, stem := range []string{base, bare} {
		for _, ext := range closureTSExtensions {
			out = append(out, stem+"."+ext, stem+"/index."+ext)
		}
	}
	return out
}

func hasDeclarations(root, candidate string) bool {
	stem, ok := strings.CutSuffix(candidate, ".ts")
	if !ok || strings.HasSuffix(stem, ".d") {
		return false
	}
	return isFile(root, stem+".d.ts")
}

// normalizePath removes . and resolves .. in a slash-separated path. It reports false when the
// path would leave the root.
func normalizePath(path string) (string, bool) {
	var parts []string
	for _, part := range strings.Split(path, "/") {
		switch part {
		case "", ".":
		case "..":
			if len(parts) == 0 {
				return "", false
			}
			parts = parts[:len(parts)-1]
		default:
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, "/"), true
}

func isFile(root, rel string) bool {
	info, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
	return err == nil && info.Mode().IsRegular()
}

func isDir(root, rel string) bool {
	info, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
	return err == nil && info.IsDir()
}
