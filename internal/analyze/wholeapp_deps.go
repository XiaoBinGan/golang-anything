package analyze

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

// wholeAppDependencies ports the upstream dependency part of the whole-app planner: every
// runtime external import from a unit and every runtime dependency declared in a root manifest.
// TypeScript/JavaScript imports come from ts.Scan; Go, Python, Ruby, PHP and Java come from the
// bounded source scanners in wholeapp_deps_imports.go. Their crate tables are not ported, so
// those rows stay fit=unknown rather than guessed. The crate row is upstream's Rust-target data,
// kept so the report's shape and fit labels match; the decisions stay Go-targeted.
func wholeAppDependencies(root string, report *Report) []Dependency {
	out := []Dependency{}
	if report == nil {
		return out
	}
	declaredByLang := wholeAppDeclaredDependencies(root, report)
	type grouped struct {
		row           wholeAppTSCrate
		known         bool
		names         map[string]bool
		declared      bool
		declaredNames map[string]bool
		usedBy        int
	}
	groups := map[string]*grouped{}
	add := func(name string, lang ts.Lang, isDeclared bool) *grouped {
		row, known := wholeAppTSCrate{}, false
		key := string(lang) + ":name:" + name
		if lang == ts.TypeScript {
			row, known = wholeAppTSCrateFor(name)
			if known {
				key = "crate:" + strconv.Itoa(row.row)
			}
		}
		g, ok := groups[key]
		if !ok {
			g = &grouped{row: row, known: known, names: map[string]bool{}, declaredNames: map[string]bool{}}
			groups[key] = g
		}
		g.names[name] = true
		g.declared = g.declared || isDeclared
		if isDeclared {
			g.declaredNames[name] = true
		}
		return g
	}
	langs := make([]string, 0, len(declaredByLang))
	for lang := range declaredByLang {
		langs = append(langs, string(lang))
	}
	sort.Strings(langs)
	for _, rawLang := range langs {
		lang := ts.Lang(rawLang)
		for name := range declaredByLang[lang] {
			add(name, lang, true)
		}
	}
	importCtx := newWholeAppImportContext(root, report)
	for _, unit := range report.Units {
		seen := map[*grouped]bool{}
		use := func(lang ts.Lang, name string) {
			g := add(name, lang, declaredByLang[lang][name])
			if !seen[g] {
				g.usedBy++
				seen[g] = true
			}
		}
		for _, name := range wholeAppUnitExternalPackages(root, unit) {
			use(ts.TypeScript, name)
		}
		for _, lang := range []ts.Lang{ts.Go, ts.Python, ts.Ruby, ts.Php, ts.Java} {
			for _, name := range wholeAppUnitExternalPackagesForLang(root, unit, lang, importCtx) {
				use(lang, name)
			}
		}
	}
	for _, g := range groups {
		names := make([]string, 0, len(g.names))
		for name := range g.names {
			names = append(names, name)
		}
		sort.Strings(names)
		dep := Dependency{
			Name:     names[0],
			Names:    names,
			Declared: g.declared,
			UsedBy:   g.usedBy,
			Fit:      "unknown",
		}
		if g.known {
			dep.Fit = g.row.fit
			dep.Crates = g.row.crates
			dep.Note = g.row.note
		}
		for _, name := range names {
			if g.declaredNames[name] {
				dep.Name = name
				break
			}
		}
		out = append(out, dep)
	}
	rank := func(fit string) int {
		switch fit {
		case "none":
			return 0
		case "unknown":
			return 1
		case "partial":
			return 2
		default:
			return 3
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if rank(out[i].Fit) != rank(out[j].Fit) {
			return rank(out[i].Fit) < rank(out[j].Fit)
		}
		if out[i].UsedBy != out[j].UsedBy {
			return out[i].UsedBy > out[j].UsedBy
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// wholeAppDeclaredPackages reads the runtime dependency fields of the root package.json.
// Upstream reads every package of the workspace and drops package-to-package dependencies;
// this bounded port reads the root manifest and keeps devDependencies out, as upstream does.
func wholeAppDeclaredPackages(root string) map[string]bool {
	out := map[string]bool{}
	raw, err := os.ReadFile(filepath.Join(root, "package.json"))
	if err != nil {
		return out
	}
	var pkg struct {
		Dependencies         map[string]any `json:"dependencies"`
		PeerDependencies     map[string]any `json:"peerDependencies"`
		OptionalDependencies map[string]any `json:"optionalDependencies"`
	}
	if json.Unmarshal([]byte(strings.TrimPrefix(string(raw), "\ufeff")), &pkg) != nil {
		return out
	}
	for _, field := range []map[string]any{pkg.Dependencies, pkg.PeerDependencies, pkg.OptionalDependencies} {
		for name := range field {
			if name != "" {
				out[name] = true
			}
		}
	}
	return out
}

// wholeAppUnitExternalPackages returns the runtime package names one unit imports. Type-only
// imports, relative imports, URL imports, subpath imports and platform packages (node builtins,
// the editor API, UI frameworks) are not external dependencies. ts.Scan applies the same
// scanner the report uses, so comments and string literals cannot invent a package.
func wholeAppUnitExternalPackages(root string, unit Unit) []string {
	files := unit.Files
	if len(files) == 0 && unit.ID != "" {
		files = []string{unit.ID}
	}
	seen := map[string]bool{}
	for _, file := range files {
		lang, ok := ts.LangOf(file)
		if !ok || (lang != ts.TypeScript && lang != ts.TSX && lang != ts.JavaScript) {
			continue
		}
		path := filepath.Join(root, filepath.FromSlash(file))
		if info, err := os.Stat(path); err != nil || info.IsDir() {
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		facts := ts.Scan(file, strings.TrimPrefix(string(raw), "\ufeff"))
		for _, imp := range facts.Imports {
			if imp.TypeOnly {
				continue
			}
			spec := imp.Specifier
			if spec == "" || strings.HasPrefix(spec, ".") || strings.HasPrefix(spec, "/") ||
				strings.HasPrefix(spec, "#") || strings.Contains(spec, "://") {
				continue
			}
			if _, platform := ts.PlatformOf(spec); platform {
				continue
			}
			name := ts.PackageName(spec)
			if name != "" {
				seen[name] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// wholeAppElectronApp reports whether the TypeScript app's root package.json names Electron in
// runtime or development dependencies, matching upstream's Electron decision.
func wholeAppElectronApp(root string, report *Report) bool {
	if report == nil || !wholeAppHasLanguage(report, ts.TypeScript) {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(root, "package.json"))
	if err != nil {
		return false
	}
	var pkg struct {
		Dependencies    map[string]any `json:"dependencies"`
		DevDependencies map[string]any `json:"devDependencies"`
	}
	if json.Unmarshal([]byte(strings.TrimPrefix(string(raw), "\ufeff")), &pkg) != nil {
		return false
	}
	_, runtime := pkg.Dependencies["electron"]
	_, dev := pkg.DevDependencies["electron"]
	return runtime || dev
}
