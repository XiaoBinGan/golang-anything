package obligations

// This file ports the manifest half of upstream src/obligations/python/manifest.rs: the scripts
// and command entry points that setup.py, setup.cfg and pyproject.toml declare, and the
// extensionless files whose first line runs Python. A file the declarations name is returned to
// the Python surface reader; a declaration that cannot be read becomes an unresolved site.

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/XiaoBinGan/golang-anything/internal/cache"
)

// pythonManifestScript is a script declared by its path, relative to the manifest.
type pythonManifestScript struct {
	field string
	site  string
	path  string
}

// pythonManifestSpec is a command declared by `name = module:attribute`.
type pythonManifestSpec struct {
	field string
	site  string
	text  string
}

// pyManifestCollect holds what the manifests of one package declare.
type pyManifestCollect struct {
	root     string
	dir      string
	srcRoot  string
	scripts  []pythonManifestScript
	specs    []pythonManifestSpec
	gaps     []Site
	declared bool
}

// pythonEntryPoints is what manifest and shebang declarations add to a repository scan.
type pythonEntryPoints struct {
	// files are Python files the declarations name; they are read for their surface.
	files []string
	// gaps are the declarations that cannot be read.
	gaps []Site
	// cli says a manifest or a shebang declares at least one command.
	cli bool
	// declared says the root pyproject.toml has a [project.scripts] (or Poetry scripts)
	// table, the entry point whole_app reads and which makes the shape CLI.
	declared bool
}

// pythonSkipDirs is upstream lang::python::SKIP_DIRS, used by Python package discovery and by
// the shebang script filter.
var pythonSkipDirs = map[string]bool{
	"node_modules": true, "venv": true, ".venv": true, "env": true, "__pycache__": true,
	"build": true, "dist": true, "site-packages": true, ".tox": true, ".nox": true,
	"target": true, "fixtures": true, "examples": true, "docs": true,
}

var pythonTestDirs = map[string]bool{"tests": true, "test": true, "testing": true}

func pyManifestSite(file string, line uint32) string {
	return file + ":" + strconv.FormatUint(uint64(line), 10)
}

func (c *pyManifestCollect) path(name string) string {
	if c.dir == "" {
		return name
	}
	return c.dir + "/" + name
}

func (c *pyManifestCollect) gap(site, reason string) {
	file, line := site, uint32(1)
	if i := strings.LastIndexByte(site, ':'); i >= 0 {
		if n, err := strconv.ParseUint(site[i+1:], 10, 32); err == nil && n > 0 {
			file, line = site[:i], uint32(n)
		}
	}
	for _, family := range []Family{FamilyCommand, FamilyFlag, FamilyEnv} {
		c.gaps = append(c.gaps, Site{Family: family, File: file, Line: line, Reason: reason})
	}
}

// source reads the manifest `manifest` when it exists. A link that leaves the repository is not
// opened: what it declares stays a site.
func (c *pyManifestCollect) source(manifest string) (string, bool) {
	if !pythonStaysInside(c.root, manifest) {
		c.gap(pyManifestSite(manifest, 1), fmt.Sprintf("`%s` is a link that leaves the repository: the commands it declares are not read", manifest))
		return "", false
	}
	raw, err := os.ReadFile(filepath.Join(c.root, filepath.FromSlash(manifest)))
	if err != nil {
		return "", false
	}
	return string(raw), true
}

// pythonStaysInside mirrors upstream obligations::stays_inside: a missing file counts as inside,
// while a file whose links resolve above the repository does not.
func pythonStaysInside(root, rel string) bool {
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		abs, absErr := filepath.Abs(root)
		if absErr != nil {
			return true
		}
		real = abs
	}
	full := filepath.Join(root, filepath.FromSlash(rel))
	resolved, err := filepath.EvalSymlinks(full)
	if err != nil {
		return true
	}
	inside, err := filepath.Rel(real, resolved)
	return err == nil && inside != ".." && !strings.HasPrefix(inside, ".."+string(filepath.Separator)) && !filepath.IsAbs(inside)
}

// pythonManifestEntries reads every Python package manifest in the repository and returns the
// files the declarations name, the declarations that could not be read, and whether a command
// was declared.
func pythonManifestEntries(root string) pythonEntryPoints {
	var out pythonEntryPoints
	read := map[string]bool{}
	for _, dir := range pythonManifestPackageDirs(root) {
		srcRoot := dir
		if dir != "" {
			srcRoot = dir + "/src"
		}
		if dir == "" {
			srcRoot = "src"
		}
		if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(srcRoot))); err != nil || !info.IsDir() {
			srcRoot = dir
		}
		collect := &pyManifestCollect{root: root, dir: dir, srcRoot: srcRoot}
		if source, ok := collect.source(collect.path("setup.py")); ok {
			collectSetupPy(collect, collect.path("setup.py"), source)
		}
		if source, ok := collect.source(collect.path("setup.cfg")); ok {
			collect.setupCfg(collect.path("setup.cfg"), source)
		}
		if source, ok := collect.source(collect.path("pyproject.toml")); ok {
			collect.pyproject(collect.path("pyproject.toml"), source)
		}
		if len(collect.scripts) > 0 || len(collect.specs) > 0 || len(collect.gaps) > 0 {
			out.cli = true
		}
		out.declared = out.declared || collect.declared
		for _, script := range collect.resolveScripts() {
			read[script] = true
		}
		for _, file := range collect.resolveSpecs() {
			read[file] = true
		}
		out.gaps = append(out.gaps, collect.gaps...)
	}
	for _, file := range pythonShebangScripts(root) {
		out.cli = true
		read[file] = true
	}
	out.files = make([]string, 0, len(read))
	for file := range read {
		out.files = append(out.files, file)
	}
	sort.Strings(out.files)
	return out
}

// pythonManifestPackageDirs finds the folders holding a Python manifest, plus the root when no
// manifest is at the root. It follows upstream lang::python::discover's SKIP_DIRS and ignores
// manifest links, which are not regular files.
func pythonManifestPackageDirs(root string) []string {
	dirs := map[string]bool{}
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != root && pythonSkipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		switch d.Name() {
		case "pyproject.toml", "setup.py", "setup.cfg":
		default:
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || strings.HasPrefix(rel, "..") {
			return nil
		}
		dir := filepath.ToSlash(filepath.Dir(rel))
		if dir == "." {
			dir = ""
		}
		dirs[dir] = true
		return nil
	})
	if !dirs[""] {
		dirs[""] = true
	}
	out := make([]string, 0, len(dirs))
	for dir := range dirs {
		out = append(out, dir)
	}
	sort.Strings(out)
	return out
}

// pythonRepoFiles lists the regular files of the repository for the shebang scan. The folders
// that Python discovery skips are left out; tests and non-Python names are filtered later.
func pythonRepoFiles(root string) []string {
	var out []string
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if path != root && (name == ".git" || name == "node_modules" || pythonSkipDirs[name]) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || strings.HasPrefix(rel, "..") {
			return nil
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	sort.Strings(out)
	return out
}

// pythonShebang reports whether the first line of the file runs Python.
func pythonShebang(root, path string) bool {
	if !pythonStaysInside(root, path) {
		return false
	}
	file, err := os.Open(filepath.Join(root, filepath.FromSlash(path)))
	if err != nil {
		return false
	}
	defer file.Close()
	head, err := io.ReadAll(io.LimitReader(file, 256))
	if err != nil {
		return false
	}
	first := head
	if i := strings.IndexByte(string(head), '\n'); i >= 0 {
		first = head[:i]
	}
	line := strings.ToValidUTF8(string(first), "\uFFFD")
	if !strings.HasPrefix(line, "#!") {
		return false
	}
	for _, word := range strings.FieldsFunc(line, func(r rune) bool {
		return r == '/' || r == ' ' || r == '\t'
	}) {
		if strings.HasPrefix(strings.TrimSpace(word), "python") {
			return true
		}
	}
	return false
}

// pythonShebangScripts finds the extensionless files, outside skipped and test folders, whose
// first line runs Python.
func pythonShebangScripts(root string) []string {
	var out []string
	for _, path := range pythonRepoFiles(root) {
		parts := strings.Split(path, "/")
		name := parts[len(parts)-1]
		if strings.Contains(name, ".") {
			continue
		}
		skip := false
		for _, dir := range parts[:len(parts)-1] {
			if pythonSkipDirs[dir] || pythonTestDirs[dir] {
				skip = true
				break
			}
		}
		if skip || !pythonShebang(root, path) {
			continue
		}
		out = append(out, path)
	}
	return out
}

// pythonIniValue is a value line and its rank counted from 1 at the key line.
type pythonIniValue struct {
	text   string
	offset uint32
}

// pythonIniEntry is a key of an INI file with its value lines.
type pythonIniEntry struct {
	section string
	key     string
	line    uint32
	values  []pythonIniValue
}

// pythonIniEntries reads an INI text as configparser does: `key = value` or `key: value`, an
// indented line continues the value, and `#` or `;` at the start of a line comments. Key names
// are lowercased.
func pythonIniEntries(source string) []pythonIniEntry {
	var out []pythonIniEntry
	var section string
	open := false
	lines := strings.Split(source, "\n")
	for i, raw := range lines {
		raw = strings.TrimSuffix(raw, "\r")
		number := uint32(i + 1)
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
			continue
		}
		indented := strings.HasPrefix(raw, " ") || strings.HasPrefix(raw, "\t")
		if indented && open {
			if len(out) > 0 {
				entry := &out[len(out)-1]
				offset := number - entry.line + 1
				entry.values = append(entry.values, pythonIniValue{text: trimmed, offset: offset})
			}
			continue
		}
		if strings.HasPrefix(trimmed, "[") {
			if name, ok := strings.CutSuffix(strings.TrimPrefix(trimmed, "["), "]"); ok {
				section = strings.TrimSpace(name)
				open = false
				continue
			}
		}
		split := strings.IndexAny(trimmed, "=:")
		if split < 0 {
			open = false
			continue
		}
		key := strings.ToLower(strings.TrimSpace(trimmed[:split]))
		value := strings.TrimSpace(trimmed[split+1:])
		var values []pythonIniValue
		if value != "" {
			values = append(values, pythonIniValue{text: value, offset: 1})
		}
		out = append(out, pythonIniEntry{section: section, key: key, line: number, values: values})
		open = true
	}
	return out
}

// setupCfg reads `[options] scripts` and `[options.entry_points]` of setup.cfg.
func (c *pyManifestCollect) setupCfg(manifest, source string) {
	for _, entry := range pythonIniEntries(source) {
		site := pyManifestSite(manifest, entry.line)
		scriptList := entry.section == "options" && entry.key == "scripts"
		entryList := entry.section == "options.entry_points" &&
			(entry.key == "console_scripts" || entry.key == "gui_scripts")
		if !scriptList && !entryList {
			continue
		}
		field := "setup.cfg `[options] scripts`"
		if entryList {
			field = fmt.Sprintf("setup.cfg `[options.entry_points] %s`", entry.key)
		}
		first := ""
		if len(entry.values) > 0 {
			first = entry.values[0].text
		}
		if strings.HasPrefix(first, "file:") || strings.HasPrefix(first, "attr:") {
			c.gap(site, fmt.Sprintf("%s is read from `%s`: what it declares is not known", field, first))
			continue
		}
		for _, value := range entry.values {
			at := pyManifestSite(manifest, entry.line+value.offset-1)
			if scriptList {
				for _, path := range strings.Split(value.text, ",") {
					path = strings.TrimSpace(path)
					if path == "" {
						continue
					}
					c.scripts = append(c.scripts, pythonManifestScript{field: field, site: at, path: path})
				}
			} else {
				c.specs = append(c.specs, pythonManifestSpec{field: field, site: at, text: value.text})
			}
		}
	}
}

// pyproject reads `[tool.setuptools] script-files`, `[project.entry-points.*]`,
// `[project.gui-scripts]`, and the root `[project.scripts]` / `[tool.poetry.scripts]` tables.
func (c *pyManifestCollect) pyproject(manifest, source string) {
	doc, err := cache.ParseTOMLDocument([]byte(source))
	if err != nil {
		return
	}
	root := doc.Values
	at := func(key string) string {
		return pyManifestSite(manifest, pythonKeyLine(source, key))
	}
	if tool, ok := root["tool"].(map[string]any); ok {
		if setuptools, ok := tool["setuptools"].(map[string]any); ok {
			if files, exists := setuptools["script-files"]; exists {
				field := "`[tool.setuptools] script-files`"
				if list, ok := files.([]any); ok {
					for _, item := range list {
						path, ok := item.(string)
						if !ok {
							c.gap(at("script-files"), fmt.Sprintf("%s holds a value that is not a string: the scripts it installs are not known", field))
							continue
						}
						c.scripts = append(c.scripts, pythonManifestScript{field: field, site: at("script-files"), path: path})
					}
				} else {
					c.gap(at("script-files"), fmt.Sprintf("%s is not a list of strings: the scripts it installs are not known", field))
				}
			}
		}
	}
	if project, ok := root["project"].(map[string]any); ok {
		groups := []struct {
			field string
			value any
			ok    bool
		}{}
		if eps, ok := project["entry-points"].(map[string]any); ok {
			v, exists := eps["console_scripts"]
			groups = append(groups, struct {
				field string
				value any
				ok    bool
			}{"`[project.entry-points.console_scripts]`", v, exists})
			v, exists = eps["gui_scripts"]
			groups = append(groups, struct {
				field string
				value any
				ok    bool
			}{"`[project.entry-points.gui_scripts]`", v, exists})
		}
		if v, exists := project["gui-scripts"]; exists {
			groups = append(groups, struct {
				field string
				value any
				ok    bool
			}{"`[project.gui-scripts]`", v, true})
		}
		for _, group := range groups {
			if !group.ok {
				continue
			}
			table, ok := group.value.(map[string]any)
			if !ok {
				c.gap(at(strings.Trim(group.field, "`[]")), fmt.Sprintf("%s is not a table: the commands it declares are not known", group.field))
				continue
			}
			names := make([]string, 0, len(table))
			for name := range table {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				target, ok := table[name].(string)
				if !ok {
					c.gap(at(name), fmt.Sprintf("%s entry `%s` is not a string: its target is not known", group.field, name))
					continue
				}
				c.specs = append(c.specs, pythonManifestSpec{
					field: group.field, site: at(name), text: fmt.Sprintf("%s = %s", name, target),
				})
			}
		}
	}
	if c.dir == "" {
		tables := []map[string]any{}
		if project, ok := root["project"].(map[string]any); ok {
			if scripts, ok := project["scripts"].(map[string]any); ok {
				tables = append(tables, scripts)
			}
		}
		if tool, ok := root["tool"].(map[string]any); ok {
			if poetry, ok := tool["poetry"].(map[string]any); ok {
				if scripts, ok := poetry["scripts"].(map[string]any); ok {
					tables = append(tables, scripts)
				}
			}
		}
		for _, table := range tables {
			if len(table) > 0 {
				c.declared = true
			}
			names := make([]string, 0, len(table))
			for name := range table {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				target, ok := table[name].(string)
				if !ok {
					c.gap(at(name), fmt.Sprintf("`[project.scripts]` entry `%s` is not a string: its target is not known", name))
					continue
				}
				c.specs = append(c.specs, pythonManifestSpec{
					field: "`[project.scripts]`", site: at(name), text: fmt.Sprintf("%s = %s", name, target),
				})
			}
		}
	}
}

// pythonKeyLine is the line of source that assigns key, else the first that contains it, 1 by
// default.
func pythonKeyLine(source, key string) uint32 {
	assigns := func(line string) bool {
		line = strings.TrimLeftFunc(line, unicode.IsSpace)
		line = strings.TrimLeft(line, "\"'")
		rest, ok := strings.CutPrefix(line, key)
		if !ok {
			return false
		}
		rest = strings.TrimLeft(rest, "\"'")
		rest = strings.TrimLeftFunc(rest, unicode.IsSpace)
		return strings.HasPrefix(rest, "=")
	}
	lines := strings.Split(source, "\n")
	for i, line := range lines {
		if assigns(line) {
			return uint32(i + 1)
		}
	}
	for i, line := range lines {
		if strings.Contains(line, key) {
			return uint32(i + 1)
		}
	}
	return 1
}

// pythonRepoPath brings a script path written in a manifest back to the repository root, or
// refuses an absolute path or one that climbs above it.
func pythonRepoPath(dir, written string) (string, bool) {
	parts := make([]string, 0, 4)
	for _, part := range strings.Split(dir, "/") {
		if part != "" {
			parts = append(parts, part)
		}
	}
	if strings.HasPrefix(written, "/") {
		return "", false
	}
	for _, part := range strings.Split(written, "/") {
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

// resolveScripts returns the Python files the script declarations name and records a site for
// each declaration that is outside the repository, missing, or not Python.
func (c *pyManifestCollect) resolveScripts() []string {
	var read []string
	for _, script := range c.scripts {
		written := script.path
		path, inside := pythonRepoPath(c.dir, written)
		if inside {
			inside = pythonStaysInside(c.root, path)
		}
		if !inside {
			c.gap(script.site, fmt.Sprintf("%s lists `%s`, which is outside the repository: it is not read", script.field, written))
			continue
		}
		info, err := os.Stat(filepath.Join(c.root, filepath.FromSlash(path)))
		if err != nil || !info.Mode().IsRegular() {
			c.gap(script.site, fmt.Sprintf("%s lists `%s`, which is not in the repository: the command it installs is not read", script.field, path))
			continue
		}
		if strings.HasSuffix(path, ".py") || strings.HasSuffix(path, ".pyw") || pythonShebang(c.root, path) {
			read = append(read, path)
		} else {
			c.gap(script.site, fmt.Sprintf("%s lists `%s`, which is not Python: the commands, flags and environment variables it reads are not read", script.field, path))
		}
	}
	return read
}

// resolveSpecs returns the modules the command declarations name and records a site for each
// declaration that is malformed or whose module is not in the repository.
func (c *pyManifestCollect) resolveSpecs() []string {
	var read []string
	for _, spec := range c.specs {
		text := spec.text
		name, target, found := strings.Cut(text, "=")
		if !found {
			c.gap(spec.site, fmt.Sprintf("%s entry `%s` is not `name = module:attribute`: its target is not known", spec.field, text))
			continue
		}
		name = strings.TrimSpace(name)
		target = strings.TrimSpace(target)
		module := target
		if i := strings.IndexAny(module, "[ \t"); i >= 0 {
			module = module[:i]
		}
		if i := strings.IndexByte(module, ':'); i >= 0 {
			module = module[:i]
		}
		valid := module != ""
		for _, part := range strings.Split(module, ".") {
			runes := []rune(part)
			if len(runes) == 0 || !(unicode.IsLetter(runes[0]) || runes[0] == '_') {
				valid = false
				break
			}
			for _, r := range runes {
				if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
					valid = false
					break
				}
			}
			if !valid {
				break
			}
		}
		if !valid {
			c.gap(spec.site, fmt.Sprintf("%s entry `%s` points at `%s`, which is not a module path: its target is not known", spec.field, name, target))
			continue
		}
		if file, ok := c.moduleFile(module); ok {
			read = append(read, file)
		} else {
			c.gap(spec.site, fmt.Sprintf("%s entry `%s` points at `%s`, whose module `%s` is not in the repository", spec.field, name, target, module))
		}
	}
	return read
}

// moduleFile finds the file of module under the package source root or its folder.
func (c *pyManifestCollect) moduleFile(module string) (string, bool) {
	relative := strings.ReplaceAll(module, ".", "/")
	bases := []string{c.srcRoot, c.dir}
	sort.Strings(bases)
	var unique []string
	for _, base := range bases {
		if len(unique) == 0 || unique[len(unique)-1] != base {
			unique = append(unique, base)
		}
	}
	for _, base := range unique {
		name := relative
		if base != "" {
			name = base + "/" + relative
		}
		for _, candidate := range []string{name + ".py", name + "/__init__.py"} {
			info, err := os.Stat(filepath.Join(c.root, filepath.FromSlash(candidate)))
			if err == nil && info.Mode().IsRegular() && pythonStaysInside(c.root, candidate) {
				return candidate, true
			}
		}
	}
	return "", false
}
