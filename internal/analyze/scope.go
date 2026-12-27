package analyze

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

// NormalizeLanguage folds the language spellings upstream's clap ValueEnum accepts (and the
// aliases this Go port has always used) into the canonical language name the plan reports.
func NormalizeLanguage(name string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "ts", "typescript", "tsx":
		return string(ts.TypeScript), nil
	case "js", "javascript":
		return string(ts.JavaScript), nil
	case "py", "python":
		return string(ts.Python), nil
	case "c":
		return string(ts.C), nil
	case "cpp", "c++":
		return string(ts.Cpp), nil
	case "go", "golang":
		return string(ts.Go), nil
	case "rb", "ruby":
		return string(ts.Ruby), nil
	case "java":
		return string(ts.Java), nil
	case "kt", "kotlin":
		return string(ts.Kotlin), nil
	case "php":
		return string(ts.Php), nil
	case "cs", "c#", "csharp":
		return string(ts.CSharp), nil
	case "pwsh", "powershell", "ps1":
		return string(ts.PowerShell), nil
	case "swift":
		return string(ts.Swift), nil
	case "rs", "rust":
		return string(ts.Rust), nil
	case "lua":
		return string(ts.Lua), nil
	case "scala":
		return string(ts.Scala), nil
	case "sh", "bash":
		return string(ts.Bash), nil
	case "ex", "exs", "elixir":
		return string(ts.Elixir), nil
	default:
		return "", fmt.Errorf("unknown language %q: use ts, python, c, go, ruby, java, kotlin, php, csharp, powershell or swift", name)
	}
}

// FilterScope narrows a complete plan to the explicit scope flags `analyze` accepts. It mirrors
// the observable selection of upstream's Scope: --lang, --package, --include and --exclude.
// An empty scope leaves the report untouched; this is the compatibility path for callers that
// do not pass any scope flag.
func FilterScope(rep *Report, language string, packages, include, exclude []string) error {
	if rep == nil {
		return nil
	}
	if language != "" {
		canonical, err := NormalizeLanguage(language)
		if err != nil {
			return err
		}
		language = canonical
		rep.Language = canonical
	}
	if language == "" && len(packages) == 0 && len(include) == 0 && len(exclude) == 0 {
		return nil
	}
	var pkgDirs []string
	if len(packages) > 0 {
		pkgDirs = packageDirs(rep.Root, packages)
	}
	kept := make([]Unit, 0, len(rep.Units))
	for _, unit := range rep.Units {
		if language != "" && !unitHasLanguage(unit, language) {
			continue
		}
		if len(packages) > 0 && !unitInPackages(unit, pkgDirs) {
			continue
		}
		if len(include) > 0 && !unitMatchesAny(unit, include) {
			continue
		}
		if len(exclude) > 0 && unitMatchesAny(unit, exclude) {
			continue
		}
		kept = append(kept, unit)
	}
	rep.Units = kept
	rep.Files = 0
	rep.Lines = 0
	for _, unit := range kept {
		rep.Files += len(unit.Files)
		rep.Lines += unit.Loc
	}
	keepID := map[string]bool{}
	for _, unit := range kept {
		keepID[unit.ID] = true
	}
	start := make([]string, 0, len(rep.StartHere))
	for _, id := range rep.StartHere {
		if keepID[id] {
			start = append(start, id)
		}
	}
	rep.StartHere = start
	return nil
}

func unitHasLanguage(unit Unit, want string) bool {
	for _, rel := range unitPaths(unit) {
		lang, ok := ts.LangOf(rel)
		if !ok {
			continue
		}
		got := string(lang)
		if got == want || (want == string(ts.TypeScript) && got == string(ts.TSX)) ||
			(want == string(ts.C) && got == string(ts.Cpp)) {
			return true
		}
	}
	return false
}

func unitPaths(unit Unit) []string {
	if len(unit.Files) == 0 {
		return []string{unit.ID}
	}
	return unit.Files
}

func unitInPackages(unit Unit, dirs []string) bool {
	for _, path := range unitPaths(unit) {
		path = filepath.ToSlash(path)
		for _, dir := range dirs {
			if dir == "." || path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/") {
				return true
			}
		}
	}
	return false
}

// packageDirs resolves each --package name against package.json names and folder names. A name
// that resolves to no package keeps a synthetic folder, so the selection is empty rather than
// silently widening to the whole repository.
func packageDirs(root string, names []string) []string {
	byName := map[string][]string{}
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != root && (skipDir[d.Name()] || d.Name() == "node_modules" || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() != "package.json" {
			return nil
		}
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		var manifest struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(raw, &manifest) != nil || manifest.Name == "" {
			return nil
		}
		rel, relErr := filepath.Rel(root, filepath.Dir(path))
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		byName[manifest.Name] = append(byName[manifest.Name], rel)
		byName[filepath.Base(rel)] = append(byName[filepath.Base(rel)], rel)
		return nil
	})
	var out []string
	for _, name := range names {
		if dirs := byName[name]; len(dirs) > 0 {
			out = append(out, dirs...)
			continue
		}
		// A folder name is also accepted, even when no package.json exists (a source tree can
		// still be scoped by its folder).
		if info, err := os.Stat(filepath.Join(root, name)); err == nil && info.IsDir() {
			out = append(out, filepath.ToSlash(strings.TrimPrefix(name, "./")))
		} else {
			out = append(out, "\x00missing:"+name)
		}
	}
	return out
}

func unitMatchesAny(unit Unit, patterns []string) bool {
	for _, pattern := range patterns {
		pattern = strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(pattern)), "./")
		if pattern == "" {
			continue
		}
		for _, path := range unitPaths(unit) {
			if globMatch(pattern, filepath.ToSlash(path)) {
				return true
			}
		}
	}
	return false
}

// globMatch implements the gitignore-style subset analyze documents: ** crosses folders, *
// and ? stay within one segment, and a pattern without a slash matches at every depth.
func globMatch(pattern, name string) bool {
	if pattern == "**" {
		return true
	}
	if !strings.Contains(pattern, "/") {
		pattern = "**/" + pattern
	}
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pattern); {
		switch pattern[i] {
		case '*':
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				i += 2
				if i < len(pattern) && pattern[i] == '/' {
					i++
					b.WriteString("(?:.*/)?")
				} else {
					b.WriteString(".*")
				}
				continue
			}
			b.WriteString("[^/]*")
		case '?':
			b.WriteString("[^/]")
		case '[', ']':
			b.WriteByte(pattern[i])
		default:
			b.WriteString(regexp.QuoteMeta(string(pattern[i])))
		}
		i++
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	return err == nil && re.MatchString(name)
}
