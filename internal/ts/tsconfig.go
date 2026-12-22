package ts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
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
	current := strings.TrimRight(dir, "/")
	for {
		for _, file := range []string{"tsconfig.json", "jsconfig.json"} {
			rel := file
			if current != "" {
				rel = current + "/" + file
			}
			info, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
			if err == nil && info.Mode().IsRegular() {
				cfg, ok := loadConfig(root, rel, 0, map[string]struct{}{}, map[string]struct{}{})
				aliases := PathAliases{}
				if ok {
					aliases = cfg.intoAliases(root)
				}
				if file == "tsconfig.json" || hasAliasTarget(aliases) {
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

func hasAliasTarget(aliases PathAliases) bool {
	for _, entry := range aliases.Entries {
		if len(entry.Targets) > 0 {
			return true
		}
	}
	return false
}

type loadedConfig struct {
	hasBaseURL bool
	baseURL    string
	paths      *tsconfigPaths
}

type tsconfigPaths struct {
	dir     string
	entries []PathAlias
}

func (c *loadedConfig) overlay(later loadedConfig) {
	if later.hasBaseURL {
		c.hasBaseURL = true
		c.baseURL = later.baseURL
	}
	if later.paths != nil {
		c.paths = later.paths
	}
}

func (c loadedConfig) intoAliases(root string) PathAliases {
	if c.paths == nil {
		return PathAliases{}
	}
	base := c.paths.dir
	if c.hasBaseURL {
		base = c.baseURL
	}
	entries := make([]PathAlias, 0, len(c.paths.entries))
	for _, entry := range c.paths.entries {
		targets := make([]string, 0, len(entry.Targets))
		for _, target := range entry.Targets {
			if path, ok := projectTarget(root, base, target); ok {
				targets = append(targets, path)
			}
		}
		entries = append(entries, PathAlias{Pattern: entry.Pattern, Targets: targets})
	}
	return PathAliases{Entries: entries}
}

func loadConfig(root, rel string, depth int, visited, active map[string]struct{}) (loadedConfig, bool) {
	if depth > 8 || len(visited) >= 64 {
		return loadedConfig{}, false
	}
	if _, ok := active[rel]; ok {
		return loadedConfig{}, false
	}
	active[rel] = struct{}{}
	visited[rel] = struct{}{}
	result, ok := loadConfigInner(root, rel, depth, visited, active)
	delete(active, rel)
	return result, ok
}

func loadConfigInner(root, rel string, depth int, visited, active map[string]struct{}) (loadedConfig, bool) {
	rootCanon, err := filepath.EvalSymlinks(root)
	if err != nil {
		return loadedConfig{}, false
	}
	candidate := filepath.Join(root, filepath.FromSlash(rel))
	candidateCanon, err := filepath.EvalSymlinks(candidate)
	if err != nil || !pathWithin(rootCanon, candidateCanon) {
		return loadedConfig{}, false
	}
	raw, err := os.ReadFile(candidateCanon)
	if err != nil {
		return loadedConfig{}, false
	}
	document, err := parseJSON5(string(raw))
	if err != nil {
		return loadedConfig{}, false
	}

	dir := ""
	if i := strings.LastIndexByte(rel, '/'); i >= 0 {
		dir = rel[:i]
	}
	var parents []string
	if extends, ok := document.member("extends"); ok {
		switch extends.kind {
		case json5String:
			parents = append(parents, extends.str)
		case json5Array:
			for _, item := range extends.arr {
				if item.kind == json5String {
					parents = append(parents, item.str)
				}
			}
		}
	}

	var config loadedConfig
	for _, parent := range parents {
		var target string
		var ok bool
		if strings.HasPrefix(parent, ".") {
			target, ok = resolveConfigFile(root, dir, parent)
		} else {
			target, ok = resolvePackageConfig(root, dir, parent)
		}
		if !ok {
			continue
		}
		if inherited, ok := loadConfig(root, target, depth+1, visited, active); ok {
			config.overlay(inherited)
		}
	}

	var own loadedConfig
	options, ok := document.member("compilerOptions")
	if ok && options.kind == json5Object {
		if baseURL, ok := options.member("baseUrl"); ok && baseURL.kind == json5String {
			if joined, ok := joinChecked(dir, baseURL.str); ok {
				own.hasBaseURL = true
				own.baseURL = joined
			}
		}
		if paths, ok := options.member("paths"); ok && paths.kind == json5Object {
			entries := make([]PathAlias, 0, len(paths.obj))
			for _, member := range paths.obj {
				var targets []string
				if member.value.kind == json5Array {
					for _, item := range member.value.arr {
						if item.kind == json5String {
							targets = append(targets, item.str)
						}
					}
				}
				entries = append(entries, PathAlias{Pattern: member.key, Targets: targets})
			}
			own.paths = &tsconfigPaths{dir: dir, entries: entries}
		}
	}
	config.overlay(own)
	return config, true
}

// resolveConfigFile resolves a relative config path, including TypeScript's
// .json/.jsonc extensions and package-directory entry points.
func resolveConfigFile(root, dir, path string) (string, bool) {
	candidate, ok := joinChecked(dir, path)
	if !ok {
		return "", false
	}
	candidates := []string{candidate}
	if !strings.HasSuffix(path, ".json") && !strings.HasSuffix(path, ".jsonc") {
		candidates = append(candidates, candidate+".json", candidate+".jsonc")
	}
	for _, candidate := range candidates {
		if isProjectFile(root, candidate) {
			return candidate, true
		}
	}
	return resolveConfigDirectory(root, candidate)
}

// resolvePackageConfig resolves a package-style extends value using
// node_modules lookup from the config's directory towards the project root.
func resolvePackageConfig(root, dir, specifier string) (string, bool) {
	if specifier == "" || strings.HasPrefix(specifier, "/") || strings.Contains(specifier, "\\") {
		return "", false
	}
	parts := strings.Split(specifier, "/")
	packageLen := 1
	if strings.HasPrefix(parts[0], "@") {
		packageLen = 2
	}
	if len(parts) < packageLen {
		return "", false
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", false
		}
	}
	pkg := strings.Join(parts[:packageLen], "/")
	subpath := strings.Join(parts[packageLen:], "/")

	searchDir := dir
	for {
		packageDir, ok := joinChecked(searchDir, "node_modules/"+pkg)
		if !ok {
			return "", false
		}
		if isProjectDirectory(root, packageDir) {
			if subpath == "" {
				if config, ok := packageTsconfig(root, packageDir); ok {
					return config, true
				}
			} else if config, ok := resolveConfigFile(root, packageDir, subpath); ok {
				return config, true
			}
		}
		if searchDir == "" {
			break
		}
		if i := strings.LastIndexByte(searchDir, '/'); i >= 0 {
			searchDir = searchDir[:i]
		} else {
			searchDir = ""
		}
	}
	return "", false
}

// packageTsconfig resolves a package directory through its package.json
// "tsconfig" field, then falls back to the conventional tsconfig.json.
func packageTsconfig(root, packageDir string) (string, bool) {
	packageJSONRel := packageDir + "/package.json"
	if isProjectFile(root, packageJSONRel) {
		if raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(packageJSONRel))); err == nil && utf8.Valid(raw) {
			var document any
			if json.Unmarshal(raw, &document) == nil {
				if object, ok := document.(map[string]any); ok {
					if config, ok := object["tsconfig"].(string); ok && config != "" {
						if path, ok := resolveConfigFile(root, packageDir, config); ok {
							return path, true
						}
					}
				}
			}
		}
	}
	return resolveConfigFile(root, packageDir, "tsconfig.json")
}

// resolveConfigDirectory resolves a config path that names a directory.
func resolveConfigDirectory(root, dir string) (string, bool) {
	if !isProjectDirectory(root, dir) {
		return "", false
	}
	return packageTsconfig(root, dir)
}

func isProjectDirectory(root, rel string) bool {
	rootCanon, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	candidate, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil || !pathWithin(rootCanon, candidate) {
		return false
	}
	info, err := os.Stat(candidate)
	return err == nil && info.IsDir()
}

func isProjectFile(root, rel string) bool {
	rootCanon, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	candidate, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil || !pathWithin(rootCanon, candidate) {
		return false
	}
	info, err := os.Stat(candidate)
	return err == nil && info.Mode().IsRegular()
}

func pathWithin(root, candidate string) bool {
	rel, err := filepath.Rel(root, candidate)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// joinChecked joins dir and rel with "." and ".." collapsed. It returns false
// when ".." would escape above the project root.
func joinChecked(dir, rel string) (string, bool) {
	var parts []string
	for _, part := range strings.FieldsFunc(dir, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part != "" {
			parts = append(parts, part)
		}
	}
	for _, part := range strings.FieldsFunc(rel, func(r rune) bool { return r == '/' || r == '\\' }) {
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

// projectTarget maps a paths target to a root-relative path. Absolute targets
// can contain wildcards, so containment is checked lexically without probing
// external files or expanding patterns.
func projectTarget(root, base, target string) (string, bool) {
	if !filepath.IsAbs(target) {
		return joinChecked(base, target)
	}
	if absoluteRoot, err := filepath.Abs(root); err == nil {
		if rest, ok := stripLexicalPathPrefix(absoluteRoot, target); ok {
			return joinChecked("", filepath.ToSlash(rest))
		}
	}
	if canonicalRoot, err := filepath.EvalSymlinks(root); err == nil {
		if rest, ok := stripLexicalPathPrefix(canonicalRoot, target); ok {
			return joinChecked("", filepath.ToSlash(rest))
		}
	}
	return "", false
}

// stripLexicalPathPrefix mimics Path::strip_prefix: repeated separators and
// "." components are ignored, but ".." is retained so joinChecked can reject it.
func stripLexicalPathPrefix(prefix, path string) (string, bool) {
	prefixParts := lexicalPathParts(prefix)
	pathParts := lexicalPathParts(path)
	if len(pathParts) < len(prefixParts) {
		return "", false
	}
	for i := range prefixParts {
		if prefixParts[i] != pathParts[i] {
			return "", false
		}
	}
	return strings.Join(pathParts[len(prefixParts):], "/"), true
}

func lexicalPathParts(path string) []string {
	path = filepath.ToSlash(path)
	var parts []string
	if strings.HasPrefix(path, "/") {
		parts = append(parts, "/")
	}
	for _, part := range strings.Split(path, "/") {
		if part == "" || part == "." {
			continue
		}
		parts = append(parts, part)
	}
	return parts
}
