package analyze

import (
	"encoding/json"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

// This file is the bounded source-import side of non-TypeScript whole-app dependencies.
// It scans the languages whose root manifests are read in wholeapp_manifests.go plus Kotlin and
// C#, drops standard-library and workspace-local imports, and reports the names upstream's
// dependency planner would expose. The crate tables for these languages are not ported here, so
// rows stay fit=unknown; declarations are still joined by their normalized spelling.

type wholeAppImportContext struct {
	goModule      string
	pythonDirs    map[string]bool
	pythonModules map[string]bool
	rubyFiles     map[string]bool
	phpFiles      map[string]bool
	phpNamespaces []string
	javaPackages  map[string]bool
	javaClasses   map[string]map[string]bool
	csNamespaces  map[string]bool
}

func newWholeAppImportContext(root string, report *Report) *wholeAppImportContext {
	ctx := &wholeAppImportContext{
		pythonDirs:    map[string]bool{},
		pythonModules: map[string]bool{},
		rubyFiles:     map[string]bool{},
		phpFiles:      map[string]bool{},
		javaPackages:  map[string]bool{},
		javaClasses:   map[string]map[string]bool{},
		csNamespaces:  map[string]bool{},
	}
	if report == nil {
		return ctx
	}
	files := wholeAppSourceFiles(root, report)
	for _, unit := range report.Units {
		if lang, ok := ts.LangOf(unit.ID); ok && unit.ID != "" {
			files[unit.ID] = lang
		}
	}
	for file, lang := range files {
		file = filepath.ToSlash(file)
		switch lang {
		case ts.Python:
			ctx.pythonDirs[path.Dir(file)] = true
			parts := strings.Split(file, "/")
			for i := 0; i+1 < len(parts); i++ {
				if parts[i] != "" && parts[i] != "." {
					ctx.pythonDirs[parts[i]] = true
				}
			}
			base := path.Base(file)
			for _, ext := range []string{".py", ".pyi"} {
				if strings.HasSuffix(base, ext) {
					ctx.pythonModules[strings.TrimSuffix(base, ext)] = true
					break
				}
			}
		case ts.Ruby:
			ctx.rubyFiles[file] = true
		case ts.Php:
			ctx.phpFiles[file] = true
		case ts.Java, ts.Kotlin:
			raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
			if err != nil {
				continue
			}
			pkg, suffix := wholeAppJavaPackage(string(raw)), ".java"
			if lang == ts.Kotlin {
				pkg, suffix = wholeAppKotlinPackage(string(raw)), ".kt"
			}
			if pkg == "" {
				continue
			}
			ctx.javaPackages[pkg] = true
			base := path.Base(file)
			if strings.HasSuffix(base, suffix) {
				if ctx.javaClasses[pkg] == nil {
					ctx.javaClasses[pkg] = map[string]bool{}
				}
				ctx.javaClasses[pkg][strings.TrimSuffix(base, suffix)] = true
			}
		case ts.CSharp:
			raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
			if err != nil {
				continue
			}
			for _, ns := range wholeAppCSharpNamespaces(string(raw)) {
				ctx.csNamespaces[ns] = true
			}
		}
	}
	ctx.goModule = wholeAppGoModulePath(root)
	ctx.phpNamespaces = wholeAppPHPNamespaces(root)
	return ctx
}

func wholeAppGoModulePath(root string) string {
	text, ok := wholeAppReadText(filepath.Join(root, "go.mod"))
	if !ok {
		return ""
	}
	for _, line := range strings.Split(text, "\n") {
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "module" {
			continue
		}
		name := fields[1]
		if unquoted, err := strconv.Unquote(name); err == nil {
			name = unquoted
		}
		return name
	}
	return ""
}

// wholeAppPHPNamespaces reads the project-owned PSR-4 and PSR-0 prefixes. The values (source
// directories) do not matter for classifying an import as local.
func wholeAppPHPNamespaces(root string) []string {
	text, ok := wholeAppReadText(filepath.Join(root, "composer.json"))
	if !ok {
		return nil
	}
	var doc map[string]any
	if json.Unmarshal([]byte(text), &doc) != nil {
		return nil
	}
	seen := map[string]bool{}
	for _, top := range []string{"autoload", "autoload-dev"} {
		groups, _ := doc[top].(map[string]any)
		for _, standard := range []string{"psr-4", "psr-0"} {
			namespaces, _ := groups[standard].(map[string]any)
			for ns := range namespaces {
				ns = strings.Trim(ns, `\`)
				if ns != "" {
					seen[ns] = true
				}
			}
		}
	}
	out := make([]string, 0, len(seen))
	for ns := range seen {
		out = append(out, ns)
	}
	sort.Strings(out)
	return out
}

// wholeAppUnitExternalPackagesForLang returns the runtime packages one unit imports from lang.
// TypeScript stays in wholeAppUnitExternalPackages; this helper covers the non-TypeScript
// languages and keeps the old helper's unit-level de-duplication.
func wholeAppUnitExternalPackagesForLang(root string, unit Unit, lang ts.Lang, ctx *wholeAppImportContext) []string {
	if ctx == nil {
		ctx = newWholeAppImportContext(root, &Report{
			Root: root, Language: string(lang), Units: []Unit{unit},
		})
	}
	files := unit.Files
	if len(files) == 0 && unit.ID != "" {
		files = []string{unit.ID}
	}
	seen := map[string]bool{}
	for _, file := range files {
		actual, ok := ts.LangOf(file)
		if !ok || actual != lang {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
		if err != nil {
			continue
		}
		source := strings.TrimPrefix(string(raw), "\ufeff")
		var specs []string
		switch lang {
		case ts.Go:
			specs = wholeAppGoImportSpecs(file, []byte(source))
		case ts.Python:
			specs = wholeAppPythonImportSpecs(source)
		case ts.Ruby:
			specs = wholeAppRubyImportSpecs(source)
		case ts.Php:
			specs = wholeAppPHPImportSpecs(source)
		case ts.Java:
			specs = wholeAppJavaImportSpecs(source)
		case ts.Kotlin:
			specs = wholeAppKotlinImportSpecs(source)
		case ts.CSharp:
			specs = wholeAppCSharpUsingSpecs(source)
		}
		for _, spec := range specs {
			if name := ctx.externalPackage(lang, file, spec); name != "" {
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

func (ctx *wholeAppImportContext) externalPackage(lang ts.Lang, from, spec string) string {
	switch lang {
	case ts.Go:
		spec = strings.TrimSpace(spec)
		if spec == "" || spec == "C" {
			return ""
		}
		first := strings.SplitN(spec, "/", 2)[0]
		if !strings.Contains(first, ".") {
			return ""
		}
		if ctx.goModule != "" && (spec == ctx.goModule || strings.HasPrefix(spec, ctx.goModule+"/")) {
			return ""
		}
		return spec
	case ts.Python:
		if spec == "" || strings.HasPrefix(spec, ".") {
			return ""
		}
		top := strings.SplitN(spec, ".", 2)[0]
		if top == "" || wholeAppPythonStdlib[top] || ctx.pythonDirs[top] || ctx.pythonModules[top] {
			return ""
		}
		return strings.ToLower(strings.ReplaceAll(top, "_", "-"))
	case ts.Ruby:
		if spec == "" || strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../") {
			return ""
		}
		if ctx.rubyLocal(from, spec) {
			return ""
		}
		top := strings.SplitN(spec, "/", 2)[0]
		if wholeAppRubyStdlib[spec] || wholeAppRubyStdlib[top] {
			return ""
		}
		return top
	case ts.Php:
		spec = strings.TrimPrefix(spec, `\`)
		if spec == "" {
			return ""
		}
		for _, ns := range ctx.phpNamespaces {
			if spec == ns || strings.HasPrefix(spec, ns+`\`) {
				return ""
			}
		}
		if ctx.phpLocal(spec) || !strings.Contains(spec, `\`) {
			return ""
		}
		return wholeAppPHPPackageOf(spec)
	case ts.Java, ts.Kotlin:
		spec = wholeAppCompactJavaSpec(spec)
		if spec == "" {
			return ""
		}
		first := strings.SplitN(spec, ".", 2)[0]
		if first == "java" || first == "javax" || first == "jdk" || first == "sun" ||
			strings.HasPrefix(spec, "com.sun.") ||
			(lang == ts.Kotlin && first == "kotlin") {
			return ""
		}
		if ctx.javaLocal(spec) {
			return ""
		}
		parts := strings.Split(spec, ".")
		if len(parts) < 2 {
			return ""
		}
		return strings.Join(parts[:2], ".")
	case ts.CSharp:
		spec = strings.TrimSpace(strings.TrimPrefix(spec, "global::"))
		if spec == "" {
			return ""
		}
		first := strings.SplitN(spec, ".", 2)[0]
		// The BCL and the SDK namespaces that are not NuGet packages are platform, matching
		// upstream's C# resolver. Microsoft.Extensions/AspNetCore/EntityFrameworkCore are NuGet.
		if first == "System" || (first == "Microsoft" &&
			!strings.HasPrefix(spec, "Microsoft.Extensions") &&
			!strings.HasPrefix(spec, "Microsoft.AspNetCore") &&
			!strings.HasPrefix(spec, "Microsoft.EntityFrameworkCore")) {
			return ""
		}
		if ctx.csharpLocal(spec) {
			return ""
		}
		parts := strings.Split(spec, ".")
		if len(parts) < 2 {
			return ""
		}
		return strings.Join(parts[:2], ".")
	}
	return ""
}

// phpLocal mirrors upstream's fallback when a project has no PSR-4/PSR-0 declaration: an
// imported tail that names an existing file under a source root is the project's own class.
func (ctx *wholeAppImportContext) phpLocal(spec string) bool {
	parts := strings.Split(spec, `\`)
	for skip := 0; skip < len(parts); skip++ {
		tail := strings.Join(parts[skip:], "/") + ".php"
		for file := range ctx.phpFiles {
			for _, prefix := range []string{"", "src/", "lib/", "app/"} {
				candidate := prefix + tail
				if file == candidate || strings.HasSuffix(file, "/"+candidate) {
					return true
				}
			}
		}
	}
	return false
}

func (ctx *wholeAppImportContext) rubyLocal(from, spec string) bool {
	spec = strings.TrimPrefix(spec, "./")
	if spec == "" || strings.HasPrefix(spec, "../") || strings.HasPrefix(spec, "/") {
		return true
	}
	if !strings.HasSuffix(spec, ".rb") {
		spec += ".rb"
	}
	spec = path.Clean(spec)
	candidates := []string{spec, "lib/" + spec, "src/" + spec}
	if dir := path.Dir(from); dir != "." && dir != "/" {
		candidates = append(candidates, dir+"/"+spec)
	}
	for _, candidate := range candidates {
		if ctx.rubyFiles[candidate] {
			return true
		}
	}
	return false
}

func (ctx *wholeAppImportContext) javaLocal(spec string) bool {
	if strings.HasSuffix(spec, ".*") {
		prefix := strings.TrimSuffix(spec, ".*")
		for pkg := range ctx.javaPackages {
			if pkg == prefix || strings.HasPrefix(pkg, prefix+".") {
				return true
			}
		}
		return false
	}
	parts := strings.Split(spec, ".")
	for k := len(parts) - 1; k >= 1; k-- {
		if ctx.javaClasses[strings.Join(parts[:k], ".")][parts[k]] {
			return true
		}
	}
	// Kotlin top-level functions and classes need not share a file name, so an import whose
	// package prefix names a project package is project code too.
	for k := len(parts) - 1; k >= 2; k-- {
		if ctx.javaPackages[strings.Join(parts[:k], ".")] {
			return true
		}
	}
	return false
}

func wholeAppGoImportSpecs(file string, source []byte) []string {
	parsed, _ := parser.ParseFile(token.NewFileSet(), file, source, parser.ImportsOnly)
	if parsed == nil {
		return nil
	}
	var out []string
	for _, imp := range parsed.Imports {
		spec, err := strconv.Unquote(imp.Path.Value)
		if err == nil && spec != "" {
			out = append(out, spec)
		}
	}
	return out
}

type wholeAppSourceToken struct {
	kind         byte // i identifier, s string, p punctuation, n newline
	text         string
	interpolated bool
}

func wholeAppPythonImportSpecs(source string) []string {
	tokens := wholeAppPythonTokens(source)
	var out []string
	for i := 0; i < len(tokens); i++ {
		if tokens[i].kind != 'i' || !wholeAppPythonStatementStart(tokens, i) {
			continue
		}
		switch tokens[i].text {
		case "import":
			j := i + 1
			for j < len(tokens) {
				spec, next, ok := wholeAppPythonDotted(tokens, j)
				if !ok {
					break
				}
				out = append(out, spec)
				j = next
				if j < len(tokens) && tokens[j].kind == 'i' && tokens[j].text == "as" {
					j += 2
				}
				if j < len(tokens) && tokens[j].kind == 'p' && tokens[j].text == "," {
					j++
					continue
				}
				break
			}
		case "from":
			j := i + 1
			relative := false
			for j < len(tokens) && tokens[j].kind == 'p' && tokens[j].text == "." {
				relative = true
				j++
			}
			spec, next, ok := wholeAppPythonDotted(tokens, j)
			if !ok || relative {
				continue
			}
			if next < len(tokens) && tokens[next].kind == 'i' && tokens[next].text == "import" {
				out = append(out, spec)
			}
		}
	}
	return out
}

func wholeAppPythonStatementStart(tokens []wholeAppSourceToken, i int) bool {
	if i == 0 {
		return true
	}
	prev := tokens[i-1]
	return prev.kind == 'n' || prev.kind == 'p' && (prev.text == ";" || prev.text == ":")
}

func wholeAppPythonDotted(tokens []wholeAppSourceToken, start int) (string, int, bool) {
	if start >= len(tokens) || tokens[start].kind != 'i' {
		return "", start, false
	}
	var b strings.Builder
	b.WriteString(tokens[start].text)
	j := start + 1
	for j+1 < len(tokens) && tokens[j].kind == 'p' && tokens[j].text == "." &&
		tokens[j+1].kind == 'i' {
		b.WriteByte('.')
		b.WriteString(tokens[j+1].text)
		j += 2
	}
	return b.String(), j, true
}

func wholeAppPythonTokens(source string) []wholeAppSourceToken {
	var out []wholeAppSourceToken
	for i := 0; i < len(source); {
		c := source[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\f':
			i++
		case c == '\n':
			out = append(out, wholeAppSourceToken{kind: 'n', text: "\n"})
			i++
		case c == '\\' && i+1 < len(source) && (source[i+1] == '\n' || source[i+1] == '\r'):
			i += 2
			if i < len(source) && source[i] == '\n' && source[i-1] == '\r' {
				i++
			}
		case c == '#':
			for i < len(source) && source[i] != '\n' {
				i++
			}
		case c == '\'' || c == '"':
			i = wholeAppSkipPythonString(source, i)
		case c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c >= 0x80:
			if quote, ok := wholeAppPythonStringPrefix(source, i); ok {
				i = wholeAppSkipPythonString(source, quote)
				continue
			}
			j := i + 1
			for j < len(source) && (wholeAppIdentByte(source[j])) {
				j++
			}
			out = append(out, wholeAppSourceToken{kind: 'i', text: source[i:j]})
			i = j
		case c >= '0' && c <= '9':
			j := i + 1
			for j < len(source) && (wholeAppIdentByte(source[j]) || source[j] == '.') {
				j++
			}
			i = j
		default:
			out = append(out, wholeAppSourceToken{kind: 'p', text: string(c)})
			i++
		}
	}
	return out
}

func wholeAppPythonStringPrefix(source string, i int) (int, bool) {
	for n := 1; n <= 2 && i+n < len(source); n++ {
		if source[i+n] != '\'' && source[i+n] != '"' {
			continue
		}
		ok := true
		for k := 0; k < n; k++ {
			if !strings.ContainsRune("rRbBuUfF", rune(source[i+k])) {
				ok = false
				break
			}
		}
		if ok {
			return i + n, true
		}
	}
	return 0, false
}

func wholeAppSkipPythonString(source string, quote int) int {
	q := source[quote]
	triple := quote+2 < len(source) && source[quote+1] == q && source[quote+2] == q
	i := quote + 1
	if triple {
		i = quote + 3
	}
	for i < len(source) {
		if source[i] == '\\' {
			i += 2
			continue
		}
		if triple {
			if i+2 < len(source) && source[i] == q && source[i+1] == q && source[i+2] == q {
				return i + 3
			}
			i++
			continue
		}
		if source[i] == q {
			return i + 1
		}
		if source[i] == '\n' {
			return i
		}
		i++
	}
	return len(source)
}

func wholeAppIdentByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
		c == '_' || c >= 0x80
}

func wholeAppRubyImportSpecs(source string) []string {
	tokens := wholeAppRubyTokens(source)
	var out []string
	for i, tok := range tokens {
		if tok.kind != 'i' ||
			(tok.text != "require" && tok.text != "require_relative" && tok.text != "load") {
			continue
		}
		if i > 0 && tokens[i-1].kind == 'p' &&
			(tokens[i-1].text == "." || tokens[i-1].text == "::" || tokens[i-1].text == ":") {
			continue
		}
		j := i + 1
		if j < len(tokens) && tokens[j].kind == 'p' && tokens[j].text == "(" {
			j++
		}
		if j >= len(tokens) || tokens[j].kind != 's' || tokens[j].interpolated {
			continue
		}
		spec := tokens[j].text
		if tok.text == "require_relative" {
			spec = "./" + spec
		}
		out = append(out, spec)
	}
	return out
}

func wholeAppRubyTokens(source string) []wholeAppSourceToken {
	var out []wholeAppSourceToken
	lineStart := true
	for i := 0; i < len(source); {
		c := source[i]
		if lineStart && i+6 <= len(source) && source[i:i+6] == "=begin" &&
			(i+6 == len(source) || source[i+6] == ' ' || source[i+6] == '\t' || source[i+6] == '\r' || source[i+6] == '\n') {
			i += 6
			for i < len(source) {
				j := i
				for j < len(source) && source[j] != '\n' {
					j++
				}
				line := strings.TrimSpace(source[i:j])
				if strings.HasPrefix(line, "=end") &&
					(len(line) == 4 || line[4] == ' ' || line[4] == '\t') {
					i = j
					if i < len(source) {
						i++
					}
					break
				}
				i = j
				if i < len(source) {
					i++
				}
			}
			lineStart = true
			continue
		}
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\f':
			i++
			lineStart = false
		case c == '\n' || c == ';':
			out = append(out, wholeAppSourceToken{kind: 'n', text: "\n"})
			i++
			lineStart = true
		case c == '#':
			for i < len(source) && source[i] != '\n' {
				i++
			}
		case c == '\'' || c == '"' || c == '`':
			start := i
			i, _ = wholeAppRubyString(source, i)
			if i == start {
				i++
				break
			}
			raw := source[start:i]
			value := raw[1 : len(raw)-1]
			out = append(out, wholeAppSourceToken{
				kind: 's', text: value, interpolated: strings.Contains(value, "#{"),
			})
			lineStart = false
		case c == '%':
			if end, ok := wholeAppSkipRubyPercent(source, i); ok {
				i = end
				lineStart = false
				break
			}
			out = append(out, wholeAppSourceToken{kind: 'p', text: "%"})
			i++
			lineStart = false
		case c == '/' && (i+1 >= len(source) || source[i+1] != '=') &&
			wholeAppRubyRegexStart(out):
			if end, ok := wholeAppSkipRubyRegex(source, i); ok {
				i = end
				lineStart = false
				break
			}
			out = append(out, wholeAppSourceToken{kind: 'p', text: "/"})
			i++
			lineStart = false
		case c == '@' || c == '$':
			j := i + 1
			for j < len(source) && (wholeAppIdentByte(source[j]) || source[j] == '@') {
				j++
			}
			if j == i+1 {
				out = append(out, wholeAppSourceToken{kind: 'p', text: string(c)})
			} else {
				out = append(out, wholeAppSourceToken{kind: 'i', text: source[i:j]})
			}
			i = j
			lineStart = false
		case c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c >= 0x80:
			j := i + 1
			for j < len(source) && (wholeAppIdentByte(source[j]) || source[j] == '?' || source[j] == '!') {
				j++
			}
			out = append(out, wholeAppSourceToken{kind: 'i', text: source[i:j]})
			i = j
			lineStart = false
		case c >= '0' && c <= '9':
			j := i + 1
			for j < len(source) && (wholeAppIdentByte(source[j]) || source[j] == '.') {
				j++
			}
			i = j
			lineStart = false
		default:
			out = append(out, wholeAppSourceToken{kind: 'p', text: string(c)})
			i++
			lineStart = false
		}
	}
	return out
}

func wholeAppRubyString(source string, i int) (int, bool) {
	q := source[i]
	i++
	for i < len(source) {
		if source[i] == '\\' && i+1 < len(source) {
			i += 2
			continue
		}
		if source[i] == q {
			return i + 1, true
		}
		i++
	}
	return len(source), false
}

func wholeAppRubyRegexStart(tokens []wholeAppSourceToken) bool {
	if len(tokens) == 0 {
		return true
	}
	prev := tokens[len(tokens)-1]
	if prev.kind == 'n' {
		return true
	}
	if prev.kind == 'p' {
		switch prev.text {
		case "(", "[", "{", ",", "=", ":", "!", "&", "|", "?", "+", "-", "*", "~":
			return true
		}
	}
	if prev.kind == 'i' {
		switch prev.text {
		case "return", "if", "unless", "while", "until", "when", "and", "or", "not",
			"then", "do", "else", "elsif", "case", "in", "yield", "raise":
			return true
		}
	}
	return false
}

func wholeAppSkipRubyRegex(source string, i int) (int, bool) {
	j := i + 1
	inClass := false
	for j < len(source) {
		switch source[j] {
		case '\\':
			j += 2
			continue
		case '[':
			inClass = true
		case ']':
			inClass = false
		case '\n':
			return i, false
		case '/':
			if !inClass {
				j++
				for j < len(source) && (source[j] >= 'a' && source[j] <= 'z' ||
					source[j] >= 'A' && source[j] <= 'Z') {
					j++
				}
				return j, true
			}
		}
		j++
	}
	return i, false
}

func wholeAppSkipRubyPercent(source string, i int) (int, bool) {
	j := i + 1
	if j < len(source) && strings.ContainsRune("qQwWiIrsx", rune(source[j])) {
		j++
	}
	if j >= len(source) {
		return i, false
	}
	open := source[j]
	close := open
	switch open {
	case '(':
		close = ')'
	case '[':
		close = ']'
	case '{':
		close = '}'
	case '<':
		close = '>'
	}
	if open == '=' || open == ' ' || open == '\t' || open == '\n' || open == '\r' ||
		open >= '0' && open <= '9' || open >= 'a' && open <= 'z' || open >= 'A' && open <= 'Z' {
		return i, false
	}
	depth := 1
	j++
	for j < len(source) {
		if source[j] == '\\' && j+1 < len(source) {
			j += 2
			continue
		}
		if open != close && source[j] == open {
			depth++
		} else if source[j] == close {
			depth--
			if depth == 0 {
				return j + 1, true
			}
		}
		j++
	}
	return len(source), true
}

func wholeAppPHPImportSpecs(source string) []string {
	tokens := wholeAppPHPTokens(source)
	var out []string
	var stack []string
	var statement []wholeAppSourceToken
	for i := 0; i < len(tokens); {
		tok := tokens[i]
		if tok.kind == 'i' && strings.EqualFold(tok.text, "use") &&
			(len(stack) == 0 || stack[len(stack)-1] == "namespace") {
			if i+1 < len(tokens) && tokens[i+1].kind == 'p' && tokens[i+1].text == "(" {
				i++
				continue
			}
			specs, next := wholeAppPHPUseClause(tokens, i)
			out = append(out, specs...)
			i = next
			statement = nil
			continue
		}
		if tok.kind == 'p' {
			switch tok.text {
			case "{":
				stack = append(stack, wholeAppPHPBlockKind(statement))
				statement = nil
			case "}":
				if len(stack) > 0 {
					stack = stack[:len(stack)-1]
				}
				statement = nil
			case ";":
				statement = nil
			default:
				statement = append(statement, tok)
			}
		} else {
			statement = append(statement, tok)
		}
		i++
	}
	return out
}

func wholeAppPHPBlockKind(statement []wholeAppSourceToken) string {
	kind := "other"
	for _, tok := range statement {
		if tok.kind != 'i' {
			continue
		}
		switch strings.ToLower(tok.text) {
		case "namespace":
			kind = "namespace"
		case "class", "interface", "trait", "enum":
			if kind != "namespace" {
				kind = "class"
			}
		case "function", "fn":
			if kind == "other" {
				kind = "function"
			}
		}
	}
	return kind
}

func wholeAppPHPUseClause(tokens []wholeAppSourceToken, start int) ([]string, int) {
	var out []string
	j := wholeAppPHPSkipUseKind(tokens, start+1)
	for j < len(tokens) {
		name, next, ok := wholeAppPHPQualifiedName(tokens, j)
		if !ok {
			break
		}
		j = next
		if j < len(tokens) && tokens[j].kind == 'p' && tokens[j].text == "{" {
			prefix := strings.TrimSuffix(name, `\`)
			j++
			for j < len(tokens) {
				j = wholeAppPHPSkipUseKind(tokens, j)
				if j < len(tokens) && tokens[j].kind == 'p' && tokens[j].text == "}" {
					j++
					break
				}
				entry, next, ok := wholeAppPHPQualifiedName(tokens, j)
				if !ok {
					j++
					continue
				}
				out = append(out, prefix+`\`+entry)
				j = next
				if j < len(tokens) && tokens[j].kind == 'i' && strings.EqualFold(tokens[j].text, "as") {
					j += 2
				}
				for j < len(tokens) && !(tokens[j].kind == 'p' &&
					(tokens[j].text == "," || tokens[j].text == "}")) {
					j++
				}
				if j < len(tokens) && tokens[j].text == "," {
					j++
					continue
				}
				if j < len(tokens) && tokens[j].text == "}" {
					j++
					break
				}
			}
		} else {
			out = append(out, name)
			if j < len(tokens) && tokens[j].kind == 'i' && strings.EqualFold(tokens[j].text, "as") {
				j += 2
			}
		}
		if j < len(tokens) && tokens[j].kind == 'p' && tokens[j].text == "," {
			j = wholeAppPHPSkipUseKind(tokens, j+1)
			continue
		}
		break
	}
	for j < len(tokens) && !(tokens[j].kind == 'p' && tokens[j].text == ";") {
		j++
	}
	if j < len(tokens) {
		j++
	}
	return out, j
}

func wholeAppPHPSkipUseKind(tokens []wholeAppSourceToken, i int) int {
	for i < len(tokens) && tokens[i].kind == 'i' &&
		(strings.EqualFold(tokens[i].text, "function") || strings.EqualFold(tokens[i].text, "const")) {
		i++
	}
	return i
}

func wholeAppPHPQualifiedName(tokens []wholeAppSourceToken, start int) (string, int, bool) {
	j := start
	if j < len(tokens) && tokens[j].kind == 'p' && tokens[j].text == `\` {
		j++
	}
	if j >= len(tokens) || tokens[j].kind != 'i' {
		return "", start, false
	}
	var b strings.Builder
	b.WriteString(tokens[j].text)
	j++
	for j+1 < len(tokens) && tokens[j].kind == 'p' && tokens[j].text == `\` {
		if tokens[j+1].kind == 'i' {
			b.WriteByte('\\')
			b.WriteString(tokens[j+1].text)
			j += 2
			continue
		}
		if tokens[j+1].kind == 'p' && tokens[j+1].text == "{" {
			b.WriteByte('\\')
			j++
		}
		break
	}
	return b.String(), j, true
}

func wholeAppPHPTokens(source string) []wholeAppSourceToken {
	var out []wholeAppSourceToken
	inPHP := false
	for i := 0; i < len(source); {
		if !inPHP {
			if i+1 < len(source) && source[i] == '<' && source[i+1] == '?' {
				if i+5 <= len(source) && strings.EqualFold(source[i:i+5], "<?php") {
					i += 5
				} else if i+2 < len(source) && source[i+2] == '=' {
					i += 3
				} else {
					i += 2
				}
				inPHP = true
				continue
			}
			i++
			continue
		}
		if i+1 < len(source) && source[i] == '?' && source[i+1] == '>' {
			inPHP = false
			i += 2
			continue
		}
		c := source[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f':
			i++
		case c == '/' && i+1 < len(source) && source[i+1] == '/':
			i += 2
			for i < len(source) && source[i] != '\n' {
				i++
			}
		case c == '#' && !(i+1 < len(source) && source[i+1] == '['):
			for i < len(source) && source[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(source) && source[i+1] == '*':
			i += 2
			for i+1 < len(source) && !(source[i] == '*' && source[i+1] == '/') {
				i++
			}
			if i+1 < len(source) {
				i += 2
			} else {
				i = len(source)
			}
		case c == '\'' || c == '"' || c == '`':
			i = wholeAppSkipQuoted(source, i, c)
		case c == '<' && i+2 < len(source) && source[i+1] == '<' && source[i+2] == '<':
			if next, ok := wholeAppSkipPHPHeredoc(source, i); ok {
				i = next
			} else {
				i++
			}
		case c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c >= 0x80:
			j := i + 1
			for j < len(source) && wholeAppIdentByte(source[j]) {
				j++
			}
			out = append(out, wholeAppSourceToken{kind: 'i', text: source[i:j]})
			i = j
		default:
			out = append(out, wholeAppSourceToken{kind: 'p', text: string(c)})
			i++
		}
	}
	return out
}

func wholeAppSkipQuoted(source string, i int, quote byte) int {
	i++
	for i < len(source) {
		if source[i] == '\\' && i+1 < len(source) {
			i += 2
			continue
		}
		if source[i] == quote {
			return i + 1
		}
		i++
	}
	return len(source)
}

func wholeAppSkipPHPHeredoc(source string, i int) (int, bool) {
	j := i + 3
	for j < len(source) && (source[j] == ' ' || source[j] == '\t') {
		j++
	}
	quote := byte(0)
	if j < len(source) && (source[j] == '\'' || source[j] == '"') {
		quote = source[j]
		j++
	}
	start := j
	for j < len(source) && wholeAppIdentByte(source[j]) {
		j++
	}
	label := source[start:j]
	if label == "" {
		return i, false
	}
	if quote != 0 {
		if j >= len(source) || source[j] != quote {
			return i, false
		}
		j++
	}
	for j < len(source) && source[j] != '\n' {
		j++
	}
	if j < len(source) {
		j++
	}
	for j < len(source) {
		lineStart := j
		for j < len(source) && source[j] != '\n' {
			j++
		}
		line := strings.TrimSpace(source[lineStart:j])
		line = strings.TrimSuffix(line, ";")
		if line == label {
			if j < len(source) {
				j++
			}
			return j, true
		}
		if j < len(source) {
			j++
		}
	}
	return len(source), true
}

var (
	wholeAppJavaPackageRE = regexp.MustCompile(`(?m)\bpackage[ \t]+([A-Za-z_$][A-Za-z0-9_$]*(?:[ \t]*\.[ \t]*[A-Za-z_$][A-Za-z0-9_$]*)*)[ \t]*;`)
	wholeAppJavaImportRE  = regexp.MustCompile(`(?m)\bimport[ \t\r\n]+(?:static[ \t\r\n]+)?([A-Za-z_$][A-Za-z0-9_$]*(?:[ \t\r\n]*\.[ \t\r\n]*(?:[A-Za-z_$][A-Za-z0-9_$]*|\*))+)[ \t\r\n]*;`)
)

func wholeAppJavaPackage(source string) string {
	match := wholeAppJavaPackageRE.FindStringSubmatch(wholeAppJavaCode(source))
	if len(match) < 2 {
		return ""
	}
	return wholeAppCompactJavaSpec(match[1])
}

func wholeAppJavaImportSpecs(source string) []string {
	code := wholeAppJavaCode(source)
	matches := wholeAppJavaImportRE.FindAllStringSubmatch(code, -1)
	out := make([]string, 0, len(matches))
	for _, match := range matches {
		if len(match) >= 2 {
			out = append(out, wholeAppCompactJavaSpec(match[1]))
		}
	}
	return out
}

func wholeAppCompactJavaSpec(spec string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\n', '\r', '\f':
			return -1
		}
		return r
	}, spec)
}

// wholeAppJavaCode blanks comments and string/char literals, preserving line breaks so package
// and import declarations are still recognized as declarations, not decoys in text.
func wholeAppJavaCode(source string) string {
	b := []byte(source)
	blank := func(from, to int) {
		if to > len(b) {
			to = len(b)
		}
		for k := from; k < to; k++ {
			if b[k] != '\n' && b[k] != '\r' {
				b[k] = ' '
			}
		}
	}
	for i := 0; i < len(b); {
		switch {
		case i+1 < len(b) && b[i] == '/' && b[i+1] == '/':
			start := i
			i += 2
			for i < len(b) && b[i] != '\n' {
				i++
			}
			blank(start, i)
		case i+1 < len(b) && b[i] == '/' && b[i+1] == '*':
			start := i
			i += 2
			for i+1 < len(b) && !(b[i] == '*' && b[i+1] == '/') {
				i++
			}
			if i+1 < len(b) {
				i += 2
			} else {
				i = len(b)
			}
			blank(start, i)
		case i+2 < len(b) && b[i] == '"' && b[i+1] == '"' && b[i+2] == '"':
			start := i
			i += 3
			for i+2 < len(b) && !(b[i] == '"' && b[i+1] == '"' && b[i+2] == '"') {
				if b[i] == '\\' {
					i += 2
					continue
				}
				i++
			}
			if i+2 < len(b) {
				i += 3
			} else {
				i = len(b)
			}
			blank(start, i)
		case b[i] == '"' || b[i] == '\'':
			quote := b[i]
			start := i
			i++
			for i < len(b) {
				if b[i] == '\\' {
					i += 2
					continue
				}
				if b[i] == quote {
					i++
					break
				}
				if b[i] == '\n' {
					break
				}
				i++
			}
			if i > len(b) {
				i = len(b)
			}
			blank(start, i)
		default:
			i++
		}
	}
	return string(b)
}

// wholeAppKotlinPackage reads a Kotlin file's package declaration, using the same comment and
// string blanker as Java so a decoy in text can not name a package.
func wholeAppKotlinPackage(source string) string {
	match := wholeAppKotlinPackageRE.FindStringSubmatch(wholeAppJavaCode(source))
	if len(match) < 2 {
		return ""
	}
	return wholeAppCompactJavaSpec(match[1])
}

var wholeAppKotlinPackageRE = regexp.MustCompile(`(?m)^[ \t]*package[ \t]+([A-Za-z_][A-Za-z0-9_]*(?:[ \t]*\.[ \t]*[A-Za-z_][A-Za-z0-9_]*)*)`)

// wholeAppKotlinImportSpecs reads `import a.b.C` and `import a.b.*` lines. An alias keeps the
// dotted path, as upstream's Kotlin import fact does.
func wholeAppKotlinImportSpecs(source string) []string {
	var out []string
	for _, line := range strings.Split(wholeAppJavaCode(source), "\n") {
		text := strings.TrimSpace(line)
		if !strings.HasPrefix(text, "import ") {
			continue
		}
		spec := strings.TrimSpace(strings.TrimPrefix(text, "import "))
		if at := strings.IndexByte(spec, ';'); at >= 0 {
			spec = spec[:at]
		}
		if at := strings.Index(spec, " as "); at >= 0 {
			spec = spec[:at]
		}
		spec = strings.TrimSpace(spec)
		if spec == "" || strings.ContainsAny(spec, " \t") {
			continue
		}
		out = append(out, spec)
	}
	return out
}

// wholeAppCSharpNamespaces reads the namespaces a project declares. An import equal to, below
// or above one of them names project code, not a NuGet package.
func wholeAppCSharpNamespaces(source string) []string {
	matches := wholeAppCSharpNamespaceRE.FindAllStringSubmatch(wholeAppJavaCode(source), -1)
	out := make([]string, 0, len(matches))
	for _, match := range matches {
		if len(match) >= 2 {
			out = append(out, wholeAppCompactJavaSpec(match[1]))
		}
	}
	return out
}

var wholeAppCSharpNamespaceRE = regexp.MustCompile(`(?m)^[ \t]*namespace[ \t]+([A-Za-z_][A-Za-z0-9_]*(?:[ \t]*\.[ \t]*[A-Za-z_][A-Za-z0-9_]*)*)`)

// wholeAppCSharpUsingSpecs reads `using`, `global using`, `using static` and alias directives.
// `using (...)` statements and local `using var` declarations are not imports; a string or
// comment blanked by wholeAppJavaCode cannot invent one.
func wholeAppCSharpUsingSpecs(source string) []string {
	var out []string
	for _, line := range strings.Split(wholeAppJavaCode(source), "\n") {
		text := strings.TrimSpace(line)
		if strings.HasPrefix(text, "global ") {
			text = strings.TrimSpace(strings.TrimPrefix(text, "global "))
		}
		if !strings.HasPrefix(text, "using ") {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(text, "using "))
		if rest == "" || strings.HasPrefix(rest, "(") || strings.HasPrefix(rest, "var ") {
			continue
		}
		if at := strings.IndexByte(rest, ';'); at >= 0 {
			rest = rest[:at]
		}
		rest = strings.TrimSpace(rest)
		rest = strings.TrimPrefix(rest, "static ")
		rest = strings.TrimSpace(rest)
		if at := strings.IndexByte(rest, '='); at >= 0 {
			alias := strings.TrimSpace(rest[:at])
			if alias == "" || strings.ContainsAny(alias, " \t") {
				continue
			}
			rest = strings.TrimSpace(rest[at+1:])
		}
		rest = strings.TrimSpace(rest)
		if rest == "" || strings.ContainsAny(rest, " \t") {
			continue
		}
		out = append(out, rest)
	}
	return out
}

// csharpLocal reports whether an import names namespace code declared in the project.
func (ctx *wholeAppImportContext) csharpLocal(spec string) bool {
	for ns := range ctx.csNamespaces {
		if spec == ns || strings.HasPrefix(spec, ns+".") || strings.HasPrefix(ns, spec+".") {
			return true
		}
	}
	return false
}

func wholeAppPHPPackageOf(spec string) string {
	if rest, ok := strings.CutPrefix(spec, `Symfony\Component\`); ok {
		component := strings.SplitN(rest, `\`, 2)[0]
		var kebab strings.Builder
		for i, r := range component {
			if r >= 'A' && r <= 'Z' && i > 0 {
				kebab.WriteByte('-')
			}
			kebab.WriteRune([]rune(strings.ToLower(string(r)))[0])
		}
		return "symfony/" + kebab.String()
	}
	for _, row := range wholeAppPHPNamespacePackages {
		if spec == row.namespace || strings.HasPrefix(spec, row.namespace+`\`) {
			return row.packageName
		}
	}
	return strings.SplitN(spec, `\`, 2)[0]
}

var wholeAppPHPNamespacePackages = []struct {
	namespace   string
	packageName string
}{
	{"GuzzleHttp", "guzzlehttp/guzzle"},
	{"Monolog", "monolog/monolog"},
	{"Carbon", "nesbot/carbon"},
	{`Ramsey\Uuid`, "ramsey/uuid"},
	{"Illuminate", "laravel/framework"},
	{`Doctrine\ORM`, "doctrine/orm"},
	{`Doctrine\DBAL`, "doctrine/dbal"},
	{"Twig", "twig/twig"},
	{`League\CommonMark`, "league/commonmark"},
	{`League\Csv`, "league/csv"},
	{`League\Flysystem`, "league/flysystem"},
	{"Dotenv", "vlucas/phpdotenv"},
	{`Firebase\JWT`, "firebase/php-jwt"},
	{"Predis", "predis/predis"},
	{"Slim", "slim/slim"},
	{"PHPUnit", "phpunit/phpunit"},
	{`Psr\Log`, "psr/log"},
	{`Psr\Http\Message`, "psr/http-message"},
	{`Respect\Validation`, "respect/validation"},
	{`Brick\Math`, "brick/math"},
}

var wholeAppRubyStdlib = func() map[string]bool {
	out := map[string]bool{}
	for _, name := range []string{
		"json", "set", "time", "date", "securerandom", "digest", "base64", "erb",
		"fileutils", "pathname", "tempfile", "stringio", "strscan", "uri", "net/http",
		"open3", "optparse", "logger", "yaml", "psych", "csv", "bigdecimal", "forwardable",
		"singleton", "observer", "English", "shellwords", "zlib", "socket", "timeout",
		"benchmark", "pp", "prettyprint", "ostruct", "open-uri", "tmpdir", "etc",
		"io/console", "monitor", "weakref", "objspace", "ripper", "coverage", "digest/sha2",
		"digest/md5", "openssl", "cgi", "rbconfig",
	} {
		out[name] = true
	}
	return out
}()

var wholeAppPythonStdlib = func() map[string]bool {
	out := map[string]bool{}
	for _, name := range strings.Fields(wholeAppPythonStdlibNames) {
		out[name] = true
	}
	return out
}()

// wholeAppPythonStdlibNames is the version-agnostic CPython standard-library name list from
// upstream's Python scanner. Names removed across 3.8-3.13 remain here because old projects
// still import them (and their backports are standard modules).
const wholeAppPythonStdlibNames = `__future__ __main__ _abc _aix_support _ast _asyncio _bisect _blake2 _bz2 _codecs _codecs_cn _codecs_hk _codecs_iso2022 _codecs_jp _codecs_kr _codecs_tw _collections _collections_abc _compat_pickle _compression _contextvars _crypt _csv _ctypes _curses _curses_panel _datetime _dbm _decimal _dummy_thread _elementtree _frozen_importlib _frozen_importlib_external _functools _gdbm _hashlib _heapq _imp _io _json _locale _lsprof _lzma _markupbase _md5 _msi _multibytecodec _multiprocessing _opcode _operator _osx_support _overlapped _pickle _posixshmem _posixsubprocess _py_abc _pydatetime _pydecimal _pyio _pylong _queue _random _scproxy _sha1 _sha2 _sha3 _signal _sitebuiltins _socket _sqlite3 _sre _ssl _stat _statistics _string _strptime _struct _symtable _thread _threading_local _tkinter _tokenize _tracemalloc _typing _uuid _warnings _weakref _weakrefset _winapi _wmi _zoneinfo abc aifc antigravity argparse array ast asynchat asyncio asyncore atexit audioop base64 bdb binascii binhex bisect builtins bz2 calendar cgi cgitb chunk cmath cmd code codecs codeop collections colorsys compileall concurrent configparser contextlib contextvars copy copyreg cProfile crypt csv ctypes curses dataclasses datetime dbm decimal difflib dis distutils doctest dummy_threading email encodings ensurepip enum errno faulthandler fcntl filecmp fileinput fnmatch formatter fractions ftplib functools gc genericpath getopt getpass gettext glob graphlib grp gzip hashlib heapq hmac html http idlelib imaplib imghdr imp importlib inspect io ipaddress itertools json keyword lib2to3 linecache locale logging lzma macpath mailbox mailcap marshal math mimetypes mmap modulefinder msilib msvcrt multiprocessing netrc nis nntplib nt ntpath nturl2path numbers opcode operator optparse os ossaudiodev parser pathlib pdb pickle pickletools pipes pkgutil platform plistlib poplib posix posixpath pprint profile pstats pty pwd py_compile pyclbr pydoc pydoc_data pyexpat queue quopri random re readline reprlib resource rlcompleter runpy sched secrets select selectors shelve shlex shutil signal site smtpd smtplib sndhdr socket socketserver spwd sqlite3 sre_compile sre_constants sre_parse ssl stat statistics string stringprep struct subprocess sunau symbol symtable sys sysconfig syslog tabnanny tarfile telnetlib tempfile termios test textwrap this threading time timeit tkinter token tokenize tomllib trace traceback tracemalloc tty turtle turtledemo types typing typing_extensions unicodedata unittest urllib uu uuid venv warnings wave weakref webbrowser winreg winsound wsgiref xdrlib xml xmlrpc zipapp zipfile zipimport zlib zoneinfo`
