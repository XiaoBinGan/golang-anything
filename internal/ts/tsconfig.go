package ts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// PathAlias is one compilerOptions.paths entry.
type PathAlias struct {
	Pattern string
	Targets []string
}

// PathAliases holds compilerOptions.paths entries in config order.
type PathAliases struct{ Entries []PathAlias }

// Candidates returns root-relative base paths a specifier may point at, choosing the longest prefix.
func (p PathAliases) Candidates(specifier string) []string {
	bestWeight := -1
	var best []string
	for _, e := range p.Entries {
		weight, star := -1, ""
		if pre, suf, ok := strings.Cut(e.Pattern, "*"); ok {
			if rest, ok := strings.CutPrefix(specifier, pre); ok {
				if starVal, ok := strings.CutSuffix(rest, suf); ok {
					weight, star = len(pre), starVal
				}
			}
		} else if e.Pattern == specifier {
			weight = int(^uint(0) >> 1)
		}
		if weight > bestWeight {
			bestWeight, best = weight, nil
			for _, t := range e.Targets {
				best = append(best, strings.Replace(t, "*", star, 1))
			}
		}
	}
	return best
}

// Nearest walks up from dir looking for tsconfig.json or jsconfig.json aliases.
func (p PathAliases) Nearest(root, dir string) PathAliases {
	current := strings.TrimSuffix(strings.ReplaceAll(dir, "\\", "/"), "/")
	for {
		for _, file := range []string{"tsconfig.json", "jsconfig.json"} {
			rel := file
			if current != "" {
				rel = current + "/" + file
			}
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err == nil {
				aliases, ok := loadAliases(root, rel, 0, map[string]bool{}, map[string]bool{})
				if ok && (file == "tsconfig.json" || len(aliases.Entries) > 0) {
					return aliases
				}
			}
		}
		if current == "" {
			return PathAliases{}
		}
		if i := strings.LastIndexByte(current, '/'); i >= 0 {
			current = current[:i]
		} else {
			current = ""
		}
	}
}

type tsconfigFile struct {
	Extends         string `json:"extends"`
	CompilerOptions struct {
		BaseURL string              `json:"baseUrl"`
		Paths   map[string][]string `json:"paths"`
	} `json:"compilerOptions"`
}

type loadedConfig struct {
	baseURL  string
	paths    map[string][]string
	pathsDir string
}

func loadAliases(root, rel string, depth int, visited, active map[string]bool) (PathAliases, bool) {
	if depth > 8 || len(visited) >= 64 || active[rel] {
		return PathAliases{}, false
	}
	active[rel] = true
	defer delete(active, rel)
	if visited[rel] && depth > 0 {
		return PathAliases{}, false
	}
	visited[rel] = true
	path := filepath.Join(root, filepath.FromSlash(rel))
	raw, err := os.ReadFile(path)
	if err != nil {
		return PathAliases{}, false
	}
	var cfg tsconfigFile
	if err := json.Unmarshal([]byte(stripJSONC(string(raw))), &cfg); err != nil {
		return PathAliases{}, false
	}
	dir := filepath.ToSlash(filepath.Dir(rel))
	if dir == "." {
		dir = ""
	}
	own := loadedConfig{baseURL: "", paths: cfg.CompilerOptions.Paths, pathsDir: dir}
	if cfg.CompilerOptions.BaseURL != "" {
		if joined, ok := joinChecked(dir, cfg.CompilerOptions.BaseURL); ok {
			own.baseURL = joined
		}
	}
	var parent PathAliases
	if cfg.Extends != "" {
		target := ""
		if strings.HasPrefix(cfg.Extends, ".") {
			target, _ = joinChecked(dir, cfg.Extends)
		} else {
			target, _ = resolvePackageConfig(root, dir, cfg.Extends)
		}
		if target != "" {
			for _, cand := range []string{target, target + ".json", target + ".jsonc"} {
				if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(cand))); err == nil {
					if pa, ok := loadAliases(root, cand, depth+1, visited, active); ok {
						parent = pa
					}
					break
				}
			}
		}
	}
	entries := append([]PathAlias{}, parent.Entries...)
	if own.paths != nil {
		base := own.baseURL
		if base == "" {
			base = own.pathsDir
		}
		entries = nil
		for pattern, targets := range own.paths {
			var valid []string
			for _, t := range targets {
				if p, ok := projectTarget(root, base, t); ok {
					valid = append(valid, p)
				}
			}
			entries = append(entries, PathAlias{Pattern: pattern, Targets: valid})
		}
	}
	return PathAliases{Entries: entries}, true
}

func resolvePackageConfig(root, dir, spec string) (string, bool) {
	if spec == "" || strings.HasPrefix(spec, "/") || strings.Contains(spec, "\\") {
		return "", false
	}
	parts := strings.Split(spec, "/")
	pkgLen := 1
	if strings.HasPrefix(parts[0], "@") {
		pkgLen = 2
	}
	if len(parts) < pkgLen {
		return "", false
	}
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return "", false
		}
	}
	pkg, sub := strings.Join(parts[:pkgLen], "/"), strings.Join(parts[pkgLen:], "/")
	cur := dir
	for {
		base := "node_modules/" + pkg
		if cur != "" {
			base = cur + "/" + base
		}
		if sub != "" {
			for _, ext := range []string{"", ".json", ".jsonc"} {
				cand := base + "/" + sub + ext
				if fileExists(filepath.Join(root, filepath.FromSlash(cand))) {
					return cand, true
				}
			}
		} else {
			raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(base), "package.json"))
			if err == nil {
				var p struct {
					Tsconfig string `json:"tsconfig"`
				}
				if json.Unmarshal([]byte(stripBOM(string(raw))), &p) == nil && p.Tsconfig != "" {
					if cand, ok := joinChecked(base, p.Tsconfig); ok && fileExists(filepath.Join(root, filepath.FromSlash(cand))) {
						return cand, true
					}
				}
			}
			if fileExists(filepath.Join(root, filepath.FromSlash(base), "tsconfig.json")) {
				return base + "/tsconfig.json", true
			}
		}
		if cur == "" {
			break
		}
		if i := strings.LastIndexByte(cur, '/'); i >= 0 {
			cur = cur[:i]
		} else {
			cur = ""
		}
	}
	return "", false
}

var trailingCommaRE = regexp.MustCompile(`,\s*([}\]])`)

func stripJSONC(s string) string {
	var b strings.Builder
	inStr := false
	esc := false
	for i := 0; i < len(s); {
		c := s[i]
		if inStr {
			b.WriteByte(c)
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			i++
			continue
		}
		if c == '"' {
			inStr = true
			b.WriteByte(c)
			i++
			continue
		}
		if c == '/' && i+1 < len(s) && s[i+1] == '/' {
			i += 2
			for i < len(s) && s[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < len(s) && s[i+1] == '*' {
			i += 2
			for i+1 < len(s) && !(s[i] == '*' && s[i+1] == '/') {
				i++
			}
			if i+1 < len(s) {
				i += 2
			}
			continue
		}
		b.WriteByte(c)
		i++
	}
	return trailingCommaRE.ReplaceAllString(b.String(), "$1")
}

func joinChecked(dir, rel string) (string, bool) {
	parts := []string{}
	for _, p := range strings.FieldsFunc(dir, func(r rune) bool { return r == '/' || r == '\\' }) {
		if p != "" {
			parts = append(parts, p)
		}
	}
	for _, p := range strings.FieldsFunc(rel, func(r rune) bool { return r == '/' || r == '\\' }) {
		switch p {
		case "", ".":
		case "..":
			if len(parts) == 0 {
				return "", false
			}
			parts = parts[:len(parts)-1]
		default:
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, "/"), true
}

func projectTarget(root, base, target string) (string, bool) {
	if !filepath.IsAbs(target) {
		return joinChecked(base, target)
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(absRoot, target)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", false
	}
	return joinChecked("", filepath.ToSlash(rel))
}
