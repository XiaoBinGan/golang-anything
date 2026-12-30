package analyze

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

// Whole-app shapes, in the same precedence order the planner uses: a server that also has
// a main is planned as a server, and an app with neither is a library.
const (
	WholeAppServer  = "server"
	WholeAppCLI     = "cli"
	WholeAppLibrary = "library"
)

// NothingToPort is the whole-app section for a plan with no entry point, dependency or unit.
// The heading stays so the report keeps its shape without printing three empty sections.
const NothingToPort = "\n## Whole app\n\nNothing to port: the plan found no entry point, no dependency and no unit to order, so there is no whole app to plan yet.\n"

// WholeApp is the report's whole-app planning section. Its JSON shape follows rust-anything's
// analyze@1 `whole_app` object, while recommendations name this tool's Go target.
type WholeApp struct {
	Shape        string       `json:"shape"`
	EntryPoints  []EntryPoint `json:"entry_points"`
	Dependencies []Dependency `json:"dependencies"`
	Pieces       []Piece      `json:"pieces"`
	Decisions    []Decision   `json:"decisions"`
}

// NothingToReport reports whether the plan has no whole app to describe.
func (w *WholeApp) NothingToReport() bool {
	return w == nil || (len(w.EntryPoints) == 0 && len(w.Dependencies) == 0 && len(w.Pieces) == 0)
}

// EntryPoint is a CLI or server entry, or a library's public API.
type EntryPoint struct {
	Kind     string `json:"kind"`
	Path     string `json:"path"`
	Name     string `json:"name,omitempty"`
	Evidence string `json:"evidence"`
}

// Dependency is one external dependency, imported by a unit or only declared in a manifest.
// Crates and Note are the upstream Rust-target row kept for report parity; the dependency
// decisions still name this tool's Go target. Crates is empty for an unknown row.
type Dependency struct {
	Name     string   `json:"name"`
	Names    []string `json:"names"`
	Declared bool     `json:"declared"`
	UsedBy   int      `json:"used_by"`
	Crates   string   `json:"crates,omitempty"`
	Fit      string   `json:"fit"`
	Note     string   `json:"note"`
}

// Piece is one unit, or a group of units that import each other and must move together.
type Piece struct {
	Wave    int      `json:"wave"`
	Units   []string `json:"units"`
	Loc     int      `json:"loc"`
	Tangled bool     `json:"tangled"`
}

// Decision is one question for the user, with a recommended answer.
type Decision struct {
	ID             string `json:"id"`
	Topic          string `json:"topic"`
	Question       string `json:"question"`
	Recommendation string `json:"recommendation"`
}

// PlanWholeApp builds the whole-app section from an analyzed report. It is read-only: the report
// and its units are not changed. A nil report still answers a valid, empty planning object.
func PlanWholeApp(root string, report *Report) *WholeApp {
	out := &WholeApp{
		Shape:        WholeAppLibrary,
		EntryPoints:  []EntryPoint{},
		Dependencies: []Dependency{},
		Pieces:       []Piece{},
		Decisions:    []Decision{},
	}
	if report == nil {
		return out
	}
	if root == "" {
		root = report.Root
	}
	out.EntryPoints = wholeAppEntryPoints(root, report)
	out.Shape = wholeAppShape(out.EntryPoints)
	if out.Shape == WholeAppLibrary && len(report.Units) > 0 {
		out.EntryPoints = append(out.EntryPoints, wholeAppLibraryEntries(root, report)...)
	}
	out.Dependencies = wholeAppDependencies(root, report)
	out.Pieces = wholeAppPieces(report)
	out.Decisions = wholeAppDecisions(out, root, report)
	return out
}

func wholeAppShape(entries []EntryPoint) string {
	shape := WholeAppLibrary
	for _, entry := range entries {
		switch entry.Kind {
		case WholeAppServer:
			return WholeAppServer
		case WholeAppCLI:
			shape = WholeAppCLI
		}
	}
	return shape
}

// wholeAppLibraryEntries names each package of a library workspace, using the
// same workspace discovery upstream uses. TypeScript/JavaScript packages carry
// their package.json name and folder; other languages do not expose a workspace
// through Report yet, so they keep the repository-root entry.
func wholeAppLibraryEntries(root string, report *Report) []EntryPoint {
	if wholeAppHasLanguage(report, ts.TypeScript, ts.TSX, ts.JavaScript) {
		if ws, err := ts.Discover(root); err == nil && len(ws.Packages) > 0 {
			out := make([]EntryPoint, 0, len(ws.Packages))
			for _, pkg := range ws.Packages {
				path := pkg.Dir
				if path == "" {
					path = "."
				}
				name := pkg.Name
				out = append(out, EntryPoint{
					Kind:     WholeAppLibrary,
					Path:     path,
					Name:     name,
					Evidence: "no main and no server: the package's public API",
				})
			}
			return out
		}
	}
	name := filepath.Base(filepath.Clean(root))
	if name == "." || name == string(filepath.Separator) || name == "" {
		name = ""
	}
	return []EntryPoint{{
		Kind:     WholeAppLibrary,
		Path:     ".",
		Name:     name,
		Evidence: "no main and no server: the package's public API",
	}}
}

// wholeAppEntryPoints finds manifest-named entry points first, then code entry points. A code
// entry covered by a broader manifest entry (cmd/tool covers cmd/tool/main.go) is not repeated.
func wholeAppEntryPoints(root string, report *Report) []EntryPoint {
	entries := []EntryPoint{}
	if wholeAppHasLanguage(report, ts.Go) {
		entries = append(entries, goManifestEntries(root)...)
	}
	if wholeAppHasLanguage(report, ts.TypeScript, ts.TSX, ts.JavaScript) {
		entries = append(entries, nodeManifestEntries(root)...)
	}
	if wholeAppHasLanguage(report, ts.Php) {
		entries = append(entries, phpManifestEntries(root)...)
	}
	if wholeAppHasLanguage(report, ts.Python) {
		entries = append(entries, pyprojectManifestEntries(root)...)
	}
	if wholeAppHasLanguage(report, ts.Ruby) {
		entries = append(entries, gemspecManifestEntries(root)...)
	}
	if wholeAppHasLanguage(report, ts.CSharp) {
		entries = append(entries, csprojManifestEntries(root)...)
	}
	files := wholeAppSourceFiles(root, report)
	paths := make([]string, 0, len(files))
	for file := range files {
		paths = append(paths, file)
	}
	sort.Strings(paths)
	for _, file := range paths {
		for _, found := range wholeAppCodeEntries(root, file, files[file]) {
			if !wholeAppEntryCovered(entries, found) {
				entries = append(entries, found)
			}
		}
	}
	return entries
}

// wholeAppSourceFiles collects the files whole-app entry detection may read. Unit files are
// included even when root is unavailable; the root walk adds source files that did not become
// units (a Go main package with no exported function is the common case).
func wholeAppSourceFiles(root string, report *Report) map[string]ts.Lang {
	files := map[string]ts.Lang{}
	for _, unit := range report.Units {
		for _, file := range unit.Files {
			if lang, ok := ts.LangOf(file); ok {
				files[file] = lang
			}
		}
	}
	if root == "" {
		return files
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return files
	}
	_ = filepath.WalkDir(abs, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry == nil {
			return nil
		}
		if entry.IsDir() {
			if path == abs {
				return nil
			}
			if skipDir[entry.Name()] {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(path, "golang-anything.json")); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		lang, ok := ts.LangOf(entry.Name())
		if !ok || isTestFile(entry.Name()) {
			return nil
		}
		rel, err := filepath.Rel(abs, path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if lang == ts.Go && goPathSkipped(rel) {
			return nil
		}
		files[rel] = lang
		return nil
	})
	return files
}

func wholeAppHasLanguage(report *Report, want ...ts.Lang) bool {
	if report == nil {
		return false
	}
	seen := map[string]bool{}
	for _, part := range strings.Split(report.Language, "+") {
		seen[strings.TrimSpace(part)] = true
	}
	for _, lang := range want {
		if seen[string(lang)] {
			return true
		}
	}
	return false
}

func wholeAppEntryCovered(entries []EntryPoint, found EntryPoint) bool {
	for _, entry := range entries {
		if entry.Kind != found.Kind {
			continue
		}
		if entry.Path == found.Path || entry.Path == "." ||
			(found.Path != "" && strings.HasPrefix(found.Path, entry.Path+"/")) {
			return true
		}
	}
	return false
}

// goManifestEntries reports command folders under cmd/. The name `cmd` is Go's convention, not a
// guarantee: a folder counts only when one of its own non-test Go files says `package main`.
func goManifestEntries(root string) []EntryPoint {
	entries, err := os.ReadDir(filepath.Join(root, "cmd"))
	if err != nil {
		return nil
	}
	var out []EntryPoint
	for _, entry := range entries {
		if !entry.IsDir() || !goDirHasMain(filepath.Join(root, "cmd", entry.Name())) {
			continue
		}
		name := entry.Name()
		out = append(out, EntryPoint{
			Kind:     WholeAppCLI,
			Path:     "cmd/" + name,
			Name:     name,
			Evidence: "a `cmd/` folder",
		})
	}
	return out
}

func goDirHasMain(dir string) bool {
	files, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, file := range files {
		name := file.Name()
		if file.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, name), nil, parser.PackageClauseOnly)
		if err == nil && parsed != nil && parsed.Name != nil && parsed.Name.Name == "main" {
			return true
		}
	}
	return false
}

func nodeManifestEntries(root string) []EntryPoint {
	raw, err := os.ReadFile(filepath.Join(root, "package.json"))
	if err != nil {
		return nil
	}
	var pkg struct {
		Name string          `json:"name"`
		Bin  json.RawMessage `json:"bin"`
	}
	if json.Unmarshal(raw, &pkg) != nil || len(pkg.Bin) == 0 {
		return nil
	}
	name := pkg.Name
	if name == "" {
		name = "app"
	}
	var out []EntryPoint
	add := func(bin, path string) {
		path = trimWholeAppDotSlash(path)
		if path == "" {
			return
		}
		out = append(out, EntryPoint{
			Kind:     WholeAppCLI,
			Path:     filepath.ToSlash(path),
			Name:     bin,
			Evidence: "package.json `bin`",
		})
	}
	var single string
	if json.Unmarshal(pkg.Bin, &single) == nil {
		if slash := strings.LastIndex(name, "/"); slash >= 0 {
			name = name[slash+1:]
		}
		add(name, single)
		return out
	}
	var many map[string]any
	if json.Unmarshal(pkg.Bin, &many) == nil {
		names := make([]string, 0, len(many))
		for bin := range many {
			names = append(names, bin)
		}
		sort.Strings(names)
		for _, bin := range names {
			if path, ok := many[bin].(string); ok {
				add(bin, path)
			}
		}
	}
	return out
}

func trimWholeAppDotSlash(path string) string {
	for strings.HasPrefix(path, "./") {
		path = strings.TrimPrefix(path, "./")
	}
	return path
}

func phpManifestEntries(root string) []EntryPoint {
	var out []EntryPoint
	if raw, err := os.ReadFile(filepath.Join(root, "composer.json")); err == nil {
		var doc struct {
			Bin json.RawMessage `json:"bin"`
		}
		if json.Unmarshal(raw, &doc) == nil && len(doc.Bin) > 0 {
			var bins []string
			var one string
			if json.Unmarshal(doc.Bin, &one) == nil {
				bins = []string{one}
			} else {
				var many []any
				if json.Unmarshal(doc.Bin, &many) == nil {
					for _, value := range many {
						if bin, ok := value.(string); ok {
							bins = append(bins, bin)
						}
					}
				}
			}
			for _, bin := range bins {
				bin = trimWholeAppDotSlash(bin)
				if bin == "" {
					continue
				}
				name := bin
				if slash := strings.LastIndex(name, "/"); slash >= 0 {
					name = name[slash+1:]
				}
				out = append(out, EntryPoint{
					Kind:     WholeAppCLI,
					Path:     filepath.ToSlash(bin),
					Name:     name,
					Evidence: "composer.json `bin`",
				})
			}
		}
	}
	for _, front := range []string{"public/index.php", "web/index.php", "index.php"} {
		if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(front))); err == nil && info.Mode().IsRegular() {
			out = append(out, EntryPoint{
				Kind:     WholeAppServer,
				Path:     front,
				Evidence: fmt.Sprintf("`%s`, a front controller: serve it with `php -S`", front),
			})
			break
		}
	}
	return out
}

// wholeAppCodeEntries ports the upstream code-entry check. Go uses its parser so comments and
// strings cannot look like a main function or an HTTP server; the other upstream languages use
// the same source patterns after comments and string contents are blanked.
func wholeAppCodeEntries(root, rel string, lang ts.Lang) []EntryPoint {
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return nil
	}
	text := strings.TrimPrefix(string(raw), "\ufeff")
	if lang == ts.Go {
		return goCodeEntries(text, rel)
	}
	code := blankWholeAppSource(text, lang)
	if at, matched, ok := wholeAppMatchInCode(wholeAppServerRE(), text, code); ok {
		return []EntryPoint{{
			Kind:     WholeAppServer,
			Path:     rel,
			Evidence: fmt.Sprintf("`%s` at %s:%d", strings.TrimSpace(matched), rel, lineAtOffset(text, at)),
		}}
	}
	if lang == ts.Python {
		if line, matched, ok := pythonMainGuard(text); ok {
			return []EntryPoint{{
				Kind:     WholeAppCLI,
				Path:     rel,
				Evidence: fmt.Sprintf("`%s` at %s:%d", strings.TrimSpace(matched), rel, line),
			}}
		}
		return nil
	}
	main, ok := wholeAppMainPatterns()[lang]
	if !ok {
		return nil
	}
	if at, matched, ok := wholeAppMatchInCode(main, text, code); ok {
		return []EntryPoint{{
			Kind:     WholeAppCLI,
			Path:     rel,
			Evidence: fmt.Sprintf("`%s` at %s:%d", strings.TrimSpace(matched), rel, lineAtOffset(text, at)),
		}}
	}
	return nil
}

func goCodeEntries(text, rel string) []EntryPoint {
	fset := token.NewFileSet()
	file, _ := parser.ParseFile(fset, rel, text, parser.SkipObjectResolution)
	if file == nil || file.Name == nil || file.Name.Name != "main" {
		return nil
	}
	if server := goServerCall(file); server != nil {
		return []EntryPoint{{
			Kind:     WholeAppServer,
			Path:     rel,
			Evidence: fmt.Sprintf("`%s` at %s:%d", server.Name, rel, fset.Position(server.Pos()).Line),
		}}
	}
	if main := goMainFunc(file); main != nil {
		return []EntryPoint{{
			Kind:     WholeAppCLI,
			Path:     rel,
			Evidence: fmt.Sprintf("`func main()` at %s:%d", rel, fset.Position(main.Pos()).Line),
		}}
	}
	return nil
}

func goMainFunc(file *ast.File) *ast.FuncDecl {
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Name == nil || fn.Name.Name != "main" {
			continue
		}
		if fn.Type.Params == nil || len(fn.Type.Params.List) != 0 {
			continue
		}
		if fn.Type.Results != nil && len(fn.Type.Results.List) != 0 {
			continue
		}
		return fn
	}
	return nil
}

// goServerCall finds net/http's blocking server entry. The upstream pattern names
// ListenAndServe; using the AST keeps that name from matching a comment or string.
func goServerCall(file *ast.File) *ast.Ident {
	var found *ast.Ident
	ast.Inspect(file, func(node ast.Node) bool {
		if found != nil {
			return false
		}
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if selector.Sel.Name != "ListenAndServe" && selector.Sel.Name != "ListenAndServeTLS" {
			return true
		}
		found = selector.Sel
		return false
	})
	return found
}

func lineAtOffset(text string, at int) int {
	if at < 0 {
		at = 0
	}
	if at > len(text) {
		at = len(text)
	}
	return strings.Count(text[:at], "\n") + 1
}

const wholeAppServerPattern = `WebApplication\.Create(?:Slim)?Builder|\bHttpListener\(|\.UseKestrel\(|\$_SERVER\[\s*['"]REQUEST_(?:METHOD|URI)|\$_(?:GET|POST)\[|\.listen\(|createServer\(|ListenAndServe|HTTPServer\(|HttpServer\.create|uvicorn\.run|\bapp\.run\(|SpringApplication\.run|TCPServer\.new|WEBrick::HTTPServer|Sinatra::Base|FastAPI\(|Flask\(|\bexpress\(\)|\blisten\(\s*\w+\s*,\s*\w+\s*\)|\bserve\(\s*listener`

var wholeAppServerRE = lazyRE(wholeAppServerPattern)

// wholeAppMainPatterns is upstream's per-language main detector. Python's guard is read by
// pythonMainGuard instead, so parenthesized, multiline and conjoint guards follow upstream.
var wholeAppMainPatterns = sync.OnceValue(func() map[ts.Lang]*regexp.Regexp {
	return map[ts.Lang]*regexp.Regexp{
		ts.TypeScript: regexp.MustCompile(`(?m)^#!.*\bnode\b`),
		ts.TSX:        regexp.MustCompile(`(?m)^#!.*\bnode\b`),
		ts.JavaScript: regexp.MustCompile(`(?m)^#!.*\bnode\b`),
		ts.Ruby:       regexp.MustCompile(`(?m)^#!.*\bruby\b|\bARGV\b|__FILE__\s*==\s*\$(?:0|PROGRAM_NAME)\b|\$(?:0|PROGRAM_NAME)\s*==\s*__FILE__\b`),
		ts.Java:       regexp.MustCompile(`\b(?:public\s+(?:(?:final|synchronized|strictfp)\s+)*static|static\s+(?:(?:final|synchronized|strictfp)\s+)*public)\s+(?:(?:final|synchronized|strictfp)\s+)*void\s+main\s*\(`),
		ts.Kotlin:     regexp.MustCompile(`\bfun\s+main\s*\(`),
		ts.C:          regexp.MustCompile(`\bint\s+main\s*\(`),
		ts.Cpp:        regexp.MustCompile(`\bint\s+main\s*\(`),
		ts.Php:        regexp.MustCompile(`(?m)^#!.*\bphp\b|\$argv\b|PHP_SAPI\s*===?\s*['"]cli['"]`),
		ts.CSharp:     regexp.MustCompile(`\bstatic\s+(?:async\s+)?(?:void|int|Task(?:<int>)?)\s+Main\s*\(`),
		ts.PowerShell: regexp.MustCompile(`(?im)^#!.*\bpwsh\b|\$args\b|^\s*param\s*\(`),
		ts.Swift:      regexp.MustCompile(`(?m)^\s*@main\b|\bCommandLine\.arguments\b`),
	}
})

// wholeAppMatchInCode finds the first match whose real token starts in code. Matching still uses
// the raw text, so patterns that name a string literal (Python's main guard) keep their meaning.
func wholeAppMatchInCode(re *regexp.Regexp, text, code string) (int, string, bool) {
	for _, loc := range re.FindAllStringIndex(text, -1) {
		if loc[0] < 0 || loc[1] > len(text) || loc[0] >= len(code) {
			continue
		}
		matched := text[loc[0]:loc[1]]
		at := loc[0] + len(matched) - len(strings.TrimLeft(matched, " \t\r\n"))
		if at >= len(code) || at >= len(text) {
			continue
		}
		if code[at] == text[at] || (at == 0 && strings.HasPrefix(text, "#!")) {
			return at, matched, true
		}
	}
	return 0, "", false
}

// blankWholeAppSource replaces comments and string contents with spaces while keeping every
// newline and byte offset. It is deliberately a small conservative scanner, not a full grammar
// for each language: false positives on unusual literal syntax stay possible and are documented
// as a gap of the bounded port.
func blankWholeAppSource(text string, lang ts.Lang) string {
	out := []byte(text)
	blank := func(from, to int) {
		if from < 0 {
			from = 0
		}
		if to > len(out) {
			to = len(out)
		}
		for i := from; i < to; i++ {
			if out[i] != '\n' && out[i] != '\r' {
				out[i] = ' '
			}
		}
	}
	var lineComments []string
	var blockOpen, blockClose string
	var quotes string
	switch lang {
	case ts.TypeScript, ts.TSX, ts.JavaScript:
		lineComments, blockOpen, blockClose, quotes = []string{"//"}, "/*", "*/", `'"`+"`"
	case ts.Python:
		lineComments, quotes = []string{"#"}, `'"`
	case ts.Ruby:
		lineComments, quotes = []string{"#"}, `'"`+"`"
	case ts.Java, ts.Kotlin, ts.CSharp, ts.Swift, ts.Rust, ts.Scala:
		lineComments, blockOpen, blockClose, quotes = []string{"//"}, "/*", "*/", `'"`
	case ts.C, ts.Cpp, ts.Go:
		lineComments, blockOpen, blockClose, quotes = []string{"//"}, "/*", "*/", `'"`+"`"
	case ts.Php:
		lineComments, blockOpen, blockClose, quotes = []string{"//", "#"}, "/*", "*/", `'"`+"`"
	case ts.PowerShell:
		lineComments, blockOpen, blockClose, quotes = []string{"#"}, "<#", "#>", `'"`
	case ts.Bash, ts.Elixir:
		lineComments, quotes = []string{"#"}, `'"`
	case ts.Lua:
		lineComments, quotes = []string{"--"}, `'"`
	}
	i := 0
	if strings.HasPrefix(text, "#!") {
		if nl := strings.IndexByte(text, '\n'); nl >= 0 {
			i = nl
		} else {
			i = len(text)
		}
	}
	for i < len(text) {
		matchedLine := false
		for _, marker := range lineComments {
			if strings.HasPrefix(text[i:], marker) {
				end := len(text)
				if nl := strings.IndexByte(text[i:], '\n'); nl >= 0 {
					end = i + nl
				}
				blank(i, end)
				i = end
				matchedLine = true
				break
			}
		}
		if matchedLine {
			continue
		}
		if blockOpen != "" && strings.HasPrefix(text[i:], blockOpen) {
			end := strings.Index(text[i+len(blockOpen):], blockClose)
			if end < 0 {
				blank(i, len(text))
				break
			}
			end += i + len(blockOpen) + len(blockClose)
			blank(i, end)
			i = end
			continue
		}
		if strings.IndexByte(quotes, text[i]) >= 0 {
			delim := 1
			if lang == ts.Python && i+2 < len(text) && text[i] == text[i+1] && text[i] == text[i+2] &&
				(text[i] == '"' || text[i] == '\'') {
				delim = 3
			}
			quote := text[i]
			j := i + delim
			for j < len(text) {
				if text[j] == '\\' && quote != '`' {
					j += 2
					continue
				}
				if text[j] == quote && (delim == 1 || (j+2 < len(text) && text[j+1] == quote && text[j+2] == quote)) {
					j += delim
					break
				}
				j++
			}
			blank(i, j)
			i = j
			continue
		}
		i++
	}
	return string(out)
}

// wholeAppPieces keeps non-keep units, condenses cycles with the same Tarjan pass the runtime
// planner uses, and orders the resulting pieces by runtime wave then unit ids.
func wholeAppPieces(report *Report) []Piece {
	out := []Piece{}
	if report == nil || len(report.Units) == 0 {
		return out
	}
	plans := Plans(report)
	movable := make([]Unit, 0, len(report.Units))
	waves := make([]int, 0, len(report.Units))
	for i, unit := range report.Units {
		if unit.Status == "keep" {
			continue
		}
		movable = append(movable, unit)
		wave := unit.Wave
		if i < len(plans) {
			wave = plans[i].RuntimeWave
		}
		waves = append(waves, wave)
	}
	components := orderComponents(orderDependencies(movable))
	for _, component := range components {
		units := make([]string, 0, len(component))
		loc := 0
		wave := 0
		for n, index := range component {
			units = append(units, movable[index].ID)
			loc += movable[index].Loc
			if n == 0 || waves[index] > wave {
				wave = waves[index]
			}
		}
		sort.Strings(units)
		out = append(out, Piece{
			Wave:    wave,
			Units:   units,
			Loc:     loc,
			Tangled: len(units) > 1,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Wave != out[j].Wave {
			return out[i].Wave < out[j].Wave
		}
		return compareStringSlices(out[i].Units, out[j].Units) < 0
	})
	return out
}

func compareStringSlices(a, b []string) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] < b[i] {
			return -1
		}
		if a[i] > b[i] {
			return 1
		}
	}
	switch {
	case len(a) < len(b):
		return -1
	case len(a) > len(b):
		return 1
	}
	return 0
}

func wholeAppDecisions(plan *WholeApp, root string, report *Report) []Decision {
	out := []Decision{}
	ask := func(topic, question, recommendation string) {
		out = append(out, Decision{
			ID:             fmt.Sprintf("D%d", len(out)+1),
			Topic:          topic,
			Question:       question,
			Recommendation: recommendation,
		})
	}
	entries := make([]string, 0, len(plan.EntryPoints))
	for _, entry := range plan.EntryPoints {
		if entry.Name != "" {
			entries = append(entries, fmt.Sprintf("%s (%s)", entry.Name, entry.Path))
		} else {
			entries = append(entries, entry.Path)
		}
	}
	entryText := strings.Join(entries, ", ")
	if entryText == "" {
		entryText = "no detected entry point"
	}
	recommendation := "Yes: the Go package's public API becomes the library's front door"
	switch plan.Shape {
	case WholeAppServer:
		recommendation = "Yes: a Go HTTP front door (`app front-door`) takes the server over first"
	case WholeAppCLI:
		recommendation = "Yes: a Go CLI front door (`app front-door`) takes every command over first"
	}
	ask("shape",
		fmt.Sprintf("The app is a %s, entered through %s. Port every entry point, in that shape?", plan.Shape, entryText),
		recommendation)
	errorText := ""
	errorFlag := ""
	switch plan.Shape {
	case WholeAppServer:
		errorText, errorFlag = "error bodies", "--error-bodies status-only"
	case WholeAppCLI:
		errorText, errorFlag = "standard error", "--stderr status-only"
	}
	if errorText != "" {
		ask("error text",
			fmt.Sprintf("`app replay` compares the original's error messages (%s) byte for byte. Is their exact wording part of the contract (scripts or users match on it)?", errorText),
			fmt.Sprintf("Keep it exact (the default) when anything reads the messages; otherwise record with `%s`, so a case that fails with the original's exit code or status passes on other wording", errorFlag))
	}
	if report == nil {
		return out
	}
	if wholeAppElectronApp(root, report) {
		ask("desktop shell",
			"This is an Electron app. Its main process is Node code that can move to Go; its windows are web pages. Port the main-process logic and keep the web UI?",
			"Yes: port the main process piece by piece and keep the renderer as it is. Whether the UI later moves to Wails (the same web UI on a Go backend) is a separate choice, made once the logic is Go")
	}
	for _, unit := range report.Units {
		if unit.Status != "keep" {
			continue
		}
		note := "no Go equivalent"
		if len(unit.Notes) > 0 {
			note = strings.TrimSuffix(unit.Notes[0], ".")
		}
		ask(fmt.Sprintf("keep %s", unit.ID),
			fmt.Sprintf("%s stays in the source language (%s). What replaces it in the Go app, or does it stay outside?", unit.ID, note),
			"Keep it outside the Go app, behind the front door, and decide its replacement once the rest is Go")
	}
	for _, unit := range report.Units {
		if unit.Status != "blocked" {
			continue
		}
		note := "see its risks"
		if len(unit.Notes) > 0 {
			note = strings.TrimSuffix(unit.Notes[0], ".")
		}
		ask(fmt.Sprintf("blocked %s", unit.ID),
			fmt.Sprintf("%s is blocked: %s. Rework that part in Go, or keep the unit outside?", unit.ID, note),
			"Research the blocker first; then port it with the piece that uses it")
	}
	usersText := func(n int) string {
		switch n {
		case 0:
			return "declared, no unit imports it"
		case 1:
			return "used by 1 unit"
		default:
			return fmt.Sprintf("used by %d units", n)
		}
	}
	noteText := func(dep Dependency) string {
		note := strings.TrimSuffix(dep.Note, ".")
		if note == "" {
			return ""
		}
		return "; upstream: " + note
	}
	for _, dep := range plan.Dependencies {
		users := usersText(dep.UsedBy)
		note := noteText(dep)
		switch dep.Fit {
		case "none":
			ask(fmt.Sprintf("dependency %s", dep.Name),
				fmt.Sprintf("No port-ready package does what %s does (%s%s). Reimplement what the app uses, or drop the feature?", dep.Name, users, note),
				"Reimplement only the part the app uses, proved by its recorded cases")
		case "unknown":
			ask(fmt.Sprintf("dependency %s", dep.Name),
				fmt.Sprintf("Which Go package replaces %s (%s)?", dep.Name, users),
				fmt.Sprintf("Research it against primary sources into go/research/%s.md before porting what uses it",
					strings.NewReplacer("/", "-", ":", "-").Replace(dep.Name)))
		case "partial":
			ask(fmt.Sprintf("dependency %s", dep.Name),
				fmt.Sprintf("%s has only partial upstream coverage (%s; %s%s). Which Go package will you use?", dep.Name, dep.Crates, users, note),
				fmt.Sprintf("Use the closest Go package (the upstream row names %s), and record cases for the behavior it does not cover", dep.Crates))
		}
	}
	for _, piece := range plan.Pieces {
		if !piece.Tangled {
			continue
		}
		ask("tangled units",
			fmt.Sprintf("%s import each other (%d lines). Port them as one piece?", strings.Join(piece.Units, ", "), piece.Loc),
			fmt.Sprintf("Yes: one piece in wave %d, no glue between its parts", piece.Wave))
	}
	return out
}
