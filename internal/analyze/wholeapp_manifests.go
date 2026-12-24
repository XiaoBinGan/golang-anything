package analyze

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

// This file ports the manifest side of the upstream whole-app planner for the non-TypeScript
// languages. It is bounded to root manifests: workspace packages, setup.cfg/setup.py and lock
// files are not scanned. Runtime source imports for Python/Ruby/PHP/Java/Go are read separately
// by wholeapp_deps_imports.go. The parsers stay small and conservative; a manifest form that is
// not understood contributes no dependency.

func wholeAppReadText(path string) (string, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	return strings.TrimPrefix(string(raw), "\ufeff"), true
}

// pyprojectManifestEntries reads the three script tables upstream names. Each table is read as
// TOML key/value lines; the value is either a string or an inline table with `reference`
// (or the older Poetry spelling `callable`).
func pyprojectManifestEntries(root string) []EntryPoint {
	text, ok := wholeAppReadText(filepath.Join(root, "pyproject.toml"))
	if !ok {
		return nil
	}
	tables := readWholeAppTomlTables(text)
	var out []EntryPoint
	add := func(section, evidence string) {
		for _, pair := range tables[section] {
			out = append(out, EntryPoint{
				Kind:     WholeAppCLI,
				Path:     wholeAppScriptTarget(pair.value),
				Name:     unquoteWholeAppTomlKey(pair.key),
				Evidence: evidence,
			})
		}
	}
	add("project.scripts", "pyproject.toml scripts")
	add("tool.poetry.scripts", "pyproject.toml scripts")
	add("project.gui-scripts", "pyproject.toml gui-scripts")
	return out
}

type wholeAppTomlPair struct {
	key   string
	value string
}

// readWholeAppTomlTables is a line-oriented TOML reader for the simple tables this planner
// needs. It understands comments, quoted values, arrays spread over several lines and inline
// tables on one line. Nested tables are addressed by their full dotted heading.
func readWholeAppTomlTables(text string) map[string][]wholeAppTomlPair {
	out := map[string][]wholeAppTomlPair{}
	lines := strings.Split(text, "\n")
	section := ""
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(wholeAppTomlNoComment(lines[i]))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[[") {
			section = ""
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") && !strings.Contains(line, "=") {
			section = strings.TrimSpace(strings.Trim(line, "[]"))
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			continue
		}
		key := strings.TrimSpace(line[:eq])
		value := strings.TrimSpace(line[eq+1:])
		for !wholeAppTomlComplete(value) && i+1 < len(lines) {
			i++
			value += "\n" + strings.TrimSpace(wholeAppTomlNoComment(lines[i]))
		}
		out[section] = append(out[section], wholeAppTomlPair{key: key, value: value})
	}
	return out
}

func wholeAppTomlNoComment(line string) string {
	var quote byte
	escaped := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' && quote == '"' {
				escaped = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '#' {
			return line[:i]
		}
	}
	return line
}

// wholeAppTomlComplete reports whether a value's brackets and quotes are closed.
func wholeAppTomlComplete(value string) bool {
	var quote byte
	escaped := false
	depth := 0
	for i := 0; i < len(value); i++ {
		c := value[i]
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' && quote == '"' {
				escaped = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'':
			quote = c
		case '[', '{':
			depth++
		case ']', '}':
			depth--
		}
	}
	return quote == 0 && depth <= 0
}

func unquoteWholeAppTomlKey(key string) string {
	key = strings.TrimSpace(key)
	if len(key) >= 2 && key[0] == '"' && key[len(key)-1] == '"' {
		return key[1 : len(key)-1]
	}
	if len(key) >= 2 && key[0] == '\'' && key[len(key)-1] == '\'' {
		return key[1 : len(key)-1]
	}
	return key
}

var wholeAppTomlStringRE = regexp.MustCompile(`"(?:\\.|[^"\\])*"|'[^']*'`)

func wholeAppUnquoteString(value string) string {
	value = strings.TrimSpace(value)
	if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
		// A TOML basic string uses the same escapes as JSON for the characters that matter in a
		// script target. strconv.Unquote handles them without requiring valid JSON escapes.
		if unquoted, err := strconv.Unquote(value); err == nil {
			return unquoted
		}
		return value[1 : len(value)-1]
	}
	if len(value) >= 2 && value[0] == '\'' && value[len(value)-1] == '\'' {
		return value[1 : len(value)-1]
	}
	return value
}

func wholeAppScriptTarget(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if value[0] == '"' || value[0] == '\'' {
		return wholeAppUnquoteString(value)
	}
	if strings.HasPrefix(value, "{") {
		re := regexp.MustCompile(`(?:^|[{,\s])(?:reference|callable)\s*=\s*("(?:\\.|[^"\\])*"|'[^']*')`)
		if m := re.FindStringSubmatch(value); m != nil {
			return wholeAppUnquoteString(m[1])
		}
	}
	return ""
}

var (
	wholeAppGemspecExecutablesRE = regexp.MustCompile(`(?m)^[^#\n]*executables\s*=\s*(?:\[([^\]]*)\]|%w(?:\[([^\]]*)\]|\(([^)]*)\)|\{([^}]*)\}|<([^>]*)>|\|([^|]*)\|))`)
	wholeAppGemspecBindirRE      = regexp.MustCompile(`(?m)^[^#\n]*\.bindir\s*=\s*['"]([^'"]+)['"]`)
)

// gemspecManifestEntries reads the first root gemspec, as upstream does. RubyGems looks in `bin`
// unless the gemspec sets `bindir`; `%w` forms and an array are both accepted.
func gemspecManifestEntries(root string) []EntryPoint {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var gemspecs []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".gemspec") {
			gemspecs = append(gemspecs, entry.Name())
		}
	}
	if len(gemspecs) == 0 {
		return nil
	}
	sort.Strings(gemspecs)
	gemspec, ok := wholeAppReadText(filepath.Join(root, gemspecs[0]))
	if !ok {
		return nil
	}
	bindir := "bin"
	if m := wholeAppGemspecBindirRE.FindStringSubmatch(gemspec); m != nil {
		bindir = strings.TrimRight(m[1], "/")
	}
	m := wholeAppGemspecExecutablesRE.FindStringSubmatch(gemspec)
	if m == nil {
		return nil
	}
	names, isArray := m[1], true
	if names == "" {
		isArray = false
		for _, group := range m[2:] {
			if group != "" {
				names = group
				break
			}
		}
	}
	var out []EntryPoint
	for _, name := range strings.FieldsFunc(names, func(r rune) bool {
		return unicode.IsSpace(r) || (isArray && r == ',')
	}) {
		if isArray {
			name = strings.TrimSuffix(name, ".freeze")
			name = strings.Trim(name, `"'`)
		}
		if name == "" {
			continue
		}
		out = append(out, EntryPoint{
			Kind:     WholeAppCLI,
			Path:     bindir + "/" + name,
			Name:     name,
			Evidence: "gemspec `executables`",
		})
	}
	return out
}

// wholeAppDeclaredDependencies reads the root manifest(s) for each language in the report.
// The manifest helpers below keep only runtime dependencies, as upstream's discover does.
func wholeAppDeclaredDependencies(root string, report *Report) map[ts.Lang]map[string]bool {
	out := map[ts.Lang]map[string]bool{}
	add := func(lang ts.Lang, deps map[string]bool) {
		if len(deps) == 0 {
			return
		}
		if out[lang] == nil {
			out[lang] = map[string]bool{}
		}
		for name := range deps {
			out[lang][name] = true
		}
	}
	if wholeAppHasLanguage(report, ts.TypeScript, ts.TSX, ts.JavaScript) {
		add(ts.TypeScript, wholeAppDeclaredPackages(root))
	}
	if wholeAppHasLanguage(report, ts.Python) {
		add(ts.Python, pythonDeclaredPackages(root))
	}
	if wholeAppHasLanguage(report, ts.Ruby) {
		add(ts.Ruby, rubyDeclaredPackages(root))
	}
	if wholeAppHasLanguage(report, ts.Php) {
		add(ts.Php, phpDeclaredPackages(root))
	}
	if wholeAppHasLanguage(report, ts.Java, ts.Kotlin) {
		add(ts.Java, javaDeclaredPackages(root))
	}
	if wholeAppHasLanguage(report, ts.Go) {
		add(ts.Go, goDeclaredPackages(root))
	}
	if wholeAppHasLanguage(report, ts.CSharp) {
		add(ts.CSharp, csharpDeclaredPackages(root))
	}
	return out
}

func wholeAppNormalizePythonName(name string) string {
	parts := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return r == '-' || r == '_' || r == '.'
	})
	return strings.Join(parts, "-")
}

// wholeAppPythonRequirementName is the port of upstream's requirement_name: the package before
// any extras, version, marker or URL, with PEP 503 normalization. VCS checkouts, archives and
// local paths return "".
func wholeAppPythonRequirementName(spec string) string {
	spec = strings.TrimSpace(spec)
	var name strings.Builder
	for _, r := range spec {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' || r == '.' {
			name.WriteRune(r)
			continue
		}
		break
	}
	raw := name.String()
	if raw == "" {
		return ""
	}
	first := []rune(raw)[0]
	if !(first >= 'a' && first <= 'z' || first >= 'A' && first <= 'Z' || first >= '0' && first <= '9') {
		return ""
	}
	rest := strings.TrimLeftFunc(spec[len(raw):], unicode.IsSpace)
	carried := rest == "" || strings.ContainsAny(rest[:1], "[(=<>!~;,@#")
	if !carried {
		return ""
	}
	return wholeAppNormalizePythonName(raw)
}

func pythonDeclaredPackages(root string) map[string]bool {
	out := map[string]bool{}
	add := func(name string) {
		if name != "" {
			out[name] = true
		}
	}
	if text, ok := wholeAppReadText(filepath.Join(root, "pyproject.toml")); ok {
		tables := readWholeAppTomlTables(text)
		for _, pair := range tables["project"] {
			if pair.key != "dependencies" {
				continue
			}
			for _, quoted := range wholeAppTomlStringRE.FindAllString(pair.value, -1) {
				add(wholeAppPythonRequirementName(wholeAppUnquoteString(quoted)))
			}
		}
		for _, pair := range tables["tool.poetry.dependencies"] {
			name := unquoteWholeAppTomlKey(pair.key)
			if name == "python" {
				continue
			}
			add(wholeAppNormalizePythonName(name))
		}
	}
	seen := map[string]bool{}
	requirementsFrom(root, filepath.Join(root, "requirements.txt"), out, seen)
	return out
}

// requirementsFrom follows pip's `-r` / `--requirement` includes inside the project, reads a
// file once and stops cycles, and reads logical lines joined by a trailing backslash.
func requirementsFrom(root, file string, out map[string]bool, seen map[string]bool) {
	canonRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		canonRoot, _ = filepath.Abs(root)
	}
	canon, err := filepath.EvalSymlinks(file)
	if err != nil {
		return
	}
	rel, err := filepath.Rel(canonRoot, canon)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || seen[canon] {
		return
	}
	seen[canon] = true
	text, ok := wholeAppReadText(canon)
	if !ok {
		return
	}
	dir := filepath.Dir(canon)
	var logical strings.Builder
	lines := strings.Split(text, "\n")
	for i, physical := range lines {
		physical = strings.TrimSuffix(physical, "\r")
		if !strings.HasPrefix(strings.TrimSpace(physical), "#") && strings.HasSuffix(physical, "\\") && i+1 < len(lines) {
			logical.WriteString(strings.TrimSuffix(physical, "\\"))
			continue
		}
		logical.WriteString(strings.TrimSuffix(physical, "\\"))
		line := strings.TrimSpace(logical.String())
		logical.Reset()
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "-r") && !strings.HasPrefix(line, "--requirement") {
			continue
		}
		if strings.HasPrefix(line, "-r") || strings.HasPrefix(line, "--requirement") {
			rest := strings.TrimPrefix(line, "--requirement")
			rest = strings.TrimPrefix(rest, "-r")
			rest = strings.TrimLeft(rest, "= \t")
			if hash := strings.Index(rest, "#"); hash >= 0 && (hash == 0 || rest[hash-1] == ' ' || rest[hash-1] == '\t') {
				rest = rest[:hash]
			}
			rest = strings.TrimSpace(rest)
			rest = strings.Trim(rest, `"'`)
			if rest != "" && !filepath.IsAbs(rest) {
				requirementsFrom(root, filepath.Join(dir, filepath.FromSlash(rest)), out, seen)
			}
			continue
		}
		if strings.HasPrefix(line, "-") {
			continue
		}
		if hash := strings.Index(line, "#"); hash >= 0 && (hash == 0 || line[hash-1] == ' ' || line[hash-1] == '\t') {
			line = strings.TrimSpace(line[:hash])
		}
		lower := strings.ToLower(line)
		if !strings.ContainsAny(lower, " \t") && !strings.Contains(lower, "@") {
			local := false
			for _, ext := range []string{".zip", ".whl", ".tar.gz", ".tgz", ".tar.bz2", ".tar.xz"} {
				if strings.HasSuffix(lower, ext) {
					local = true
				}
			}
			if local {
				continue
			}
		}
		if name := wholeAppPythonRequirementName(line); name != "" {
			out[name] = true
		}
	}
}

var (
	wholeAppGemRE           = regexp.MustCompile(`^\s*gem\s*\(?\s*['"]([A-Za-z0-9_.-]+)['"](.*)$`)
	wholeAppGemspecAddRE    = regexp.MustCompile(`^\s*\w+\.(add_dependency|add_runtime_dependency|add_development_dependency)\s*\(?\s*['"]([A-Za-z0-9_.-]+)['"]`)
	wholeAppGemGroupLineRE  = regexp.MustCompile(`^\s*group\s*[( ]`)
	wholeAppGemRuntimeGroup = regexp.MustCompile(`^group[\s(]+(?::(?:production|default)\b|['"](?:production|default)['"])`)
)

// gemNamesIn returns runtime gems from a Gemfile/gems.rb. `group :development, :test do` blocks
// and inline `group:` options are development-only; `group :production`/`:default` blocks stay
// runtime. `add_development_dependency` is never runtime. Nested non-group blocks are tracked so
// their `end` does not end the enclosing group.
func gemNamesIn(text string) []string {
	text = strings.TrimPrefix(text, "\ufeff")
	var deps []string
	var frames []bool // true when this block's gems are development-only
	devDepth := 0
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if wholeAppGemspecAddRE.MatchString(line) {
			m := wholeAppGemspecAddRE.FindStringSubmatch(line)
			if m != nil && m[1] != "add_development_dependency" {
				deps = append(deps, m[2])
			}
			continue
		}
		if m := wholeAppGemRE.FindStringSubmatch(raw); m != nil {
			name, rest := m[1], m[2]
			inlineGroup := strings.Contains(rest, "group:") || strings.Contains(rest, "groups:") || strings.Contains(rest, ":group =>") || strings.Contains(rest, ":groups =>")
			if !inlineGroup && devDepth == 0 {
				deps = append(deps, name)
			}
			continue
		}
		if wholeAppGemGroupLineRE.MatchString(line) {
			dev := !wholeAppGemRuntimeGroup.MatchString(line)
			frames = append(frames, dev)
			if dev {
				devDepth++
			}
		} else if regexp.MustCompile(`\bdo\s*(\|[^|]*\|)?\s*$`).MatchString(line) {
			frames = append(frames, false)
		}
		if line == "end" || strings.HasPrefix(line, "end ") || strings.HasPrefix(line, "end#") {
			if n := len(frames); n > 0 {
				if frames[n-1] {
					devDepth--
				}
				frames = frames[:n-1]
			}
		}
	}
	return deps
}

func rubyDeclaredPackages(root string) map[string]bool {
	out := map[string]bool{}
	add := func(text string) {
		for _, name := range gemNamesIn(text) {
			out[name] = true
		}
	}
	if text, ok := wholeAppReadText(filepath.Join(root, "Gemfile")); ok {
		add(text)
	}
	if text, ok := wholeAppReadText(filepath.Join(root, "gems.rb")); ok {
		add(text)
	}
	entries, _ := os.ReadDir(root)
	var gemspecs []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".gemspec") {
			gemspecs = append(gemspecs, entry.Name())
		}
	}
	sort.Strings(gemspecs)
	for _, name := range gemspecs {
		if text, ok := wholeAppReadText(filepath.Join(root, name)); ok {
			add(text)
		}
	}
	return out
}

func phpDeclaredPackages(root string) map[string]bool {
	out := map[string]bool{}
	text, ok := wholeAppReadText(filepath.Join(root, "composer.json"))
	if !ok {
		return out
	}
	var doc struct {
		Require map[string]any `json:"require"`
	}
	if json.Unmarshal([]byte(text), &doc) != nil {
		return out
	}
	for name := range doc.Require {
		if name == "php" || strings.HasPrefix(name, "ext-") || strings.HasPrefix(name, "lib-") || !strings.Contains(name, "/") {
			continue
		}
		out[name] = true
	}
	return out
}

func javaDeclaredPackages(root string) map[string]bool {
	out := map[string]bool{}
	if text, ok := wholeAppReadText(filepath.Join(root, "pom.xml")); ok {
		for _, name := range parsePomRuntimeDeps(text) {
			out[name] = true
		}
	}
	for _, name := range []string{"build.gradle", "build.gradle.kts"} {
		if text, ok := wholeAppReadText(filepath.Join(root, name)); ok {
			for _, dep := range gradleRuntimeDeps(text) {
				out[dep] = true
			}
		}
	}
	return out
}

var (
	wholeAppPomCommentRE = regexp.MustCompile(`(?s)<!--.*?-->`)
)

// parsePomRuntimeDeps ports upstream's parse_pom stack: only `<dependency>` blocks whose
// ancestors are exactly project/dependencies or a bare dependencies section count, and a
// dependency with `<scope>test</scope>` is development-only. Comments, CDATA and the
// dependencyManagement/plugin sections are therefore ignored.
func parsePomRuntimeDeps(text string) []string {
	pom := wholeAppPomCommentRE.ReplaceAllString(strings.TrimPrefix(text, "\ufeff"), "")
	var out []string
	var stack []string
	group, artifact, scope := "", "", ""
	pos := 0
	localName := func(tag string) string {
		name := strings.TrimSpace(tag)
		if name == "" {
			return ""
		}
		name = strings.Fields(name)[0]
		if colon := strings.LastIndex(name, ":"); colon >= 0 {
			name = name[colon+1:]
		}
		return name
	}
	isProjectDep := func(stack []string) bool {
		if len(stack) == 3 && stack[0] == "project" && stack[1] == "dependencies" && stack[2] == "dependency" {
			return true
		}
		return len(stack) == 2 && stack[0] == "dependencies" && stack[1] == "dependency"
	}
	for pos < len(pom) {
		rel := strings.IndexByte(pom[pos:], '<')
		if rel < 0 {
			break
		}
		lt := pos + rel
		if body := strings.TrimSpace(pom[pos:lt]); body != "" && len(stack) >= 2 && isProjectDep(stack[:len(stack)-1]) {
			switch stack[len(stack)-1] {
			case "groupId":
				group = body
			case "artifactId":
				artifact = body
			case "scope":
				scope = body
			}
		}
		if strings.HasPrefix(pom[lt:], "<![CDATA[") {
			end := strings.Index(pom[lt+9:], "]]>")
			if end < 0 {
				break
			}
			pos = lt + 9 + end + 3
			continue
		}
		relGT := strings.IndexByte(pom[lt+1:], '>')
		if relGT < 0 {
			break
		}
		pos = lt + 1 + relGT + 1
		tag := strings.TrimSpace(pom[lt+1 : lt+1+relGT])
		if strings.HasPrefix(tag, "?") || strings.HasPrefix(tag, "!") {
			continue
		}
		if strings.HasPrefix(tag, "/") {
			name := localName(strings.TrimPrefix(tag, "/"))
			if name == "dependency" && isProjectDep(stack) {
				if group != "" && artifact != "" && scope != "test" {
					out = append(out, group+":"+artifact)
				}
				group, artifact, scope = "", "", ""
			}
			for i := len(stack) - 1; i >= 0; i-- {
				if stack[i] == name {
					stack = stack[:i]
					break
				}
			}
		} else if !strings.HasSuffix(tag, "/") {
			name := localName(tag)
			if name != "" {
				stack = append(stack, name)
				if isProjectDep(stack) {
					group, artifact, scope = "", "", ""
				}
			}
		}
	}
	return out
}

var wholeAppGradleDepRE = regexp.MustCompile(`\b(implementation|api|compile|compileOnly|compileOnlyApi|runtimeOnly|testImplementation|testCompile|testCompileOnly|testRuntimeOnly|androidTestImplementation)\s*(?:\(?\s*['"]([^:'"\s]+:[^:'"\s]+)|\(([^()]*)\))`)

// gradleRuntimeDeps keeps the non-test Gradle configurations upstream names and ignores
// declarations inside comments or `constraints {}` blocks. Both string coordinates and the
// `group: ..., name: ...` named form are supported.
func gradleRuntimeDeps(text string) []string {
	text = strings.TrimPrefix(text, "\ufeff")
	clean := regexp.MustCompile(`(?m)//.*$`).ReplaceAllString(text, "")
	clean = regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(clean, "")
	code := blankWholeAppSource(clean, ts.Java)
	// Locate constraints blocks in the blanked text (strings and comments are spaces there).
	var excluded [][2]int
	for _, loc := range regexp.MustCompile(`\bconstraints\s*\{`).FindAllStringIndex(code, -1) {
		depth, end := 1, len(code)
		for i := loc[1]; i < len(code); i++ {
			switch code[i] {
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					end = i + 1
				}
			}
			if depth == 0 {
				break
			}
		}
		excluded = append(excluded, [2]int{loc[0], end})
	}
	var out []string
	for _, loc := range wholeAppGradleDepRE.FindAllStringSubmatchIndex(clean, -1) {
		if code[loc[0]] == ' ' {
			continue
		}
		skip := false
		for _, span := range excluded {
			if loc[0] >= span[0] && loc[0] < span[1] {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		kind := clean[loc[2]:loc[3]]
		if strings.HasPrefix(kind, "test") || strings.HasPrefix(kind, "androidTest") {
			continue
		}
		if loc[4] >= 0 {
			out = append(out, clean[loc[4]:loc[5]])
			continue
		}
		if loc[6] >= 0 {
			argRE := regexp.MustCompile(`^\s*(group|name)\s*[:=]\s*(?:"([^"$\s]+)"|'([^'$\s]+)')\s*$`)
			group, name := "", ""
			for _, part := range strings.Split(clean[loc[6]:loc[7]], ",") {
				m := argRE.FindStringSubmatch(part)
				if m == nil {
					continue
				}
				value := m[2]
				if value == "" {
					value = m[3]
				}
				if m[1] == "group" {
					group = value
				} else {
					name = value
				}
			}
			if group != "" && name != "" {
				out = append(out, group+":"+name)
			}
		}
	}
	return out
}

// goDeclaredPackages ports upstream's requirements(go.mod): direct requirements only, including
// `require (...)` blocks, compact single-line forms and quoted module paths. A trailing
// `// indirect` marker excludes a dependency; other comments do not.
func goDeclaredPackages(root string) map[string]bool {
	out := map[string]bool{}
	text, ok := wholeAppReadText(filepath.Join(root, "go.mod"))
	if !ok {
		return out
	}
	inBlock := false
	for _, raw := range strings.Split(text, "\n") {
		code, comment, hasComment := raw, "", false
		if i := strings.Index(raw, "//"); i >= 0 {
			code, comment, hasComment = raw[:i], raw[i+2:], true
		}
		line := strings.TrimSpace(code)
		if line == "" {
			continue
		}
		var spec string
		if !inBlock && strings.HasPrefix(line, "require") {
			after := strings.TrimSpace(strings.TrimPrefix(line, "require"))
			if strings.HasPrefix(after, "(") {
				rest := strings.TrimPrefix(after, "(")
				if close := strings.Index(rest, ")"); close >= 0 {
					if inside := strings.TrimSpace(rest[:close]); inside != "" {
						spec = inside
					}
				} else {
					inBlock = true
					spec = strings.TrimSpace(rest)
				}
			} else if after != "" {
				spec = after
			}
		} else if inBlock && line == ")" {
			inBlock = false
			continue
		} else if inBlock {
			spec = line
		}
		if spec == "" {
			continue
		}
		indirect := false
		if hasComment {
			fields := strings.Fields(comment)
			indirect = len(fields) == 1 && fields[0] == "indirect" ||
				len(fields) >= 2 && fields[0] == "indirect;"
		}
		if indirect {
			continue
		}
		name := strings.Fields(spec)[0]
		if strings.HasPrefix(name, `"`) {
			if unquoted, err := strconv.Unquote(name); err == nil {
				name = unquoted
			} else {
				continue
			}
		}
		if name != "" {
			out[name] = true
		}
	}
	return out
}
