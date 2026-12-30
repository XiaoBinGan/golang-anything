package main

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/XiaoBinGan/golang-anything/internal/langblank"
	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

// stdlibCopyRoutine is one row of the upstream stdlib_copies ROUTINES table: a routine the
// original calls, a hand-written version in the port, and inputs where the two usually differ.
type stdlibCopyRoutine struct {
	what     string
	original lazyPattern
	port     lazyPattern
	edges    string
}

// lazyPattern compiles a regular expression on first use. The stdlib-copy table is only
// read by gate, so analyze should not compile its twenty patterns at startup.
type lazyPattern struct {
	compile func() *regexp.Regexp
}

func lazyPatternOf(expr string) lazyPattern {
	return lazyPattern{compile: sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(expr) })}
}

func (p lazyPattern) re() *regexp.Regexp { return p.compile() }

// stdlibCopyRoutines is the Go form of upstream's ROUTINES. The original patterns cover the
// languages a unit may come from; the port patterns match hand-written Go instead of Rust.
var stdlibCopyRoutines = []stdlibCopyRoutine{
	{
		what:     "file extension split",
		original: lazyPatternOf(`\b(?:path\.extname|os\.path\.splitext|File\.extname|filepath\.Ext|path\.Ext|Path\.GetExtension|pathinfo)\s*\(`),
		port:     lazyPatternOf(`strings\.(?:LastIndex(?:Byte)?|SplitN?)\(\s*[^,()]+,\s*(?:"\."|'\.')(?:\s*,\s*[^)]+)?\)`),
		edges:    `"..png", ".bashrc", "a.b/c", "file.", "archive.tar.gz"`,
	},
	{
		what:     "file basename split",
		original: lazyPatternOf(`\bbasename\s*\(|\b(?:filepath|path)\.Base\(|\bPath\.GetFileName\(`),
		port:     lazyPatternOf(`strings\.(?:LastIndex(?:Byte)?|SplitN?)\(\s*[^,()]+,\s*(?:"/"|'/')(?:\s*,\s*[^)]+)?\)`),
		edges:    `"dir/", "/", "", "a//b", "C:\\x"`,
	},
	{
		what:     "path join",
		original: lazyPatternOf(`\b(?:path\.join|os\.path\.join|File\.join|filepath\.Join|path\.Join|Path\.Combine|Paths\.get)\s*\(`),
		port:     lazyPatternOf(`fmt\.Sprintf\(\s*"[^"]*%(?:s|v|q)[^"]*/[^"]*%(?:s|v|q)|\+\s*"/"\s*\+|strings\.Join\(\s*[^,()]+,\s*"/"\s*\)`),
		edges:    `("a/", "b"), ("a", "/b"), ("", "b"), ("a", "..")`,
	},
	{
		what:     "whitespace trim",
		original: lazyPatternOf(`\.trim\(\)|\.strip\(\)|\.strip(?:[^\w(?!]|$)|\bstrings\.TrimSpace\(|\.Trim\(\)|\btrim\(\s*\$`),
		port:     lazyPatternOf(`strings\.Trim(?:Left|Right)?\(\s*[^,()]+,\s*"[ \t\r\n\\trnfv]+"\s*\)|strings\.TrimFunc\(\s*[^,()]+,\s*unicode\.IsSpace\s*\)`),
		edges:    `"\u{a0}x" (no-break space), "\u{feff}x" (BOM), "\u{2028}x", "\r\n\tx\u{b}"`,
	},
	{
		what:     "case-insensitive compare",
		original: lazyPatternOf(`\bstrings\.EqualFold\(|\bcasecmp\??\s*\(|\bequalsIgnoreCase\(|\bstrn?casecmp\(|\b(?:Ordinal|InvariantCulture|CurrentCulture)IgnoreCase\b|\bignoreCase\s*=\s*true|\.casefold\(\)`),
		port:     lazyPatternOf(`strings\.To(?:Lower|Upper)\(\s*[^()]+\)\s*==|==\s*strings\.To(?:Lower|Upper)\(\s*[^()]+\)`),
		edges:    `"ß" and "SS", "İ" and "i", "K" (Kelvin sign) and "k", "ﬀ" and "FF"`,
	},
	{
		what:     "URL encoding",
		original: lazyPatternOf(`\b(?:encodeURIComponent|encodeURI|quote_plus|quote|urlencode|rawurlencode|CGI\.escape|URI\.encode_www_form_component|ERB::Util\.url_encode|URLEncoder\.encode|url\.QueryEscape|url\.PathEscape|Uri\.EscapeDataString|WebUtility\.UrlEncode)\s*\(`),
		port:     lazyPatternOf(`%%%0?2[xX]`),
		edges:    `" " (%20 or +), "~", "!*'()", "é" (two UTF-8 bytes), "/"`,
	},
	{
		what:     "integer parsing with a radix",
		original: lazyPatternOf(`\bparseInt\s*\([^,()]*,|\bint\s*\([^,()]*,\s*\w+\s*\)|\.to_i\(\s*\d+\s*\)|\bInteger\s*\([^,()]*,\s*\d+|\bstrconv\.Parse(?:Int|Uint)\(|\b(?:Integer\.parseInt|Long\.parseLong|Integer\.valueOf)\s*\([^,()]*,|\bstrtou?ll?\s*\(|\bConvert\.ToU?Int(?:16|32|64)\s*\([^,()]*,|\b(?:hexdec|bindec|octdec)\s*\(|\bintval\s*\([^,()]*,|\.to(?:Int|Long)\(\s*\d+\s*\)`),
		port:     lazyPatternOf(`strings\.(?:IndexAny|IndexByte|IndexRune|ContainsRune|Contains)\(\s*"[0-9a-fA-F]{2,}"`),
		edges:    `" 12", "12px", "0x1f" (radix 16), "+5", "-0", "", "1_000"`,
	},
}

// stdlibCopyFinding is one hand-written copy found in the port. PortAt and OriginalAt are
// file:line paths suitable for a gate note, relative to the crate and the original's root.
type stdlibCopyFinding struct {
	What         string
	PortAt       string
	PortCode     string
	OriginalAt   string
	OriginalCall string
	Edges        string
}

// line is the note upstream prints for a finding and also the failure detail when blocked.
func (f stdlibCopyFinding) line() string {
	return f.PortAt + ": hand-written " + f.What + " (`" + f.PortCode + "`) where the original calls `" +
		f.OriginalCall + "` (" + f.OriginalAt + "); the routine's edge cases decide what the port must return, " +
		"so record cases such as " + f.Edges + " or follow its rules exactly"
}

// stdlibCopyReview is what gate does with the findings: notes unless the crate's
// gate-settings.json sets block_stdlib_copies, in which case Blocked is true and the gate fails.
type stdlibCopyReview struct {
	Findings []stdlibCopyFinding
	Blocked  bool
	Detail   string
	Fix      string
}

func (r *stdlibCopyReview) failureLine() string {
	if r == nil {
		return ""
	}
	line := r.Detail
	if r.Fix != "" {
		line += "; " + r.Fix
	}
	return strings.TrimSpace(line)
}

// isStdlibCopyComment mirrors upstream is_comment: a line whose first non-space text is a
// comment marker is not a call or a hand-written copy.
func isStdlibCopyComment(line string) bool {
	t := strings.TrimLeft(line, " \t\r\n")
	return strings.HasPrefix(t, "//") || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "*") || strings.HasPrefix(t, "/*")
}

// safeSourcePath accepts a manifest-relative path without letting it escape the root.
func safeSourcePath(p string) (string, bool) {
	if p == "" || filepath.IsAbs(p) || filepath.VolumeName(p) != "" || strings.ContainsRune(p, 0) {
		return "", false
	}
	clean := filepath.Clean(filepath.FromSlash(p))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", false
	}
	return clean, true
}

// originalSourceRoot walks up from the crate like the recording freshness checks, finding the
// repository folder the manifest's original source paths are relative to.
func originalSourceRoot(crateDir string, files []string) (string, []string) {
	rel := make([]string, 0, len(files))
	for _, f := range files {
		if clean, ok := safeSourcePath(f); ok {
			rel = append(rel, clean)
		}
	}
	if len(rel) == 0 {
		return "", nil
	}
	dir := crateDir
	for i := 0; i < 10; i++ {
		if st, err := os.Stat(filepath.Join(dir, rel[0])); err == nil && !st.IsDir() {
			return dir, rel
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", nil
}

// manifestOriginalSources reads golang-anything.json's files list, falling back to its unit.
// A missing or malformed manifest yields no sources; the other gate checks diagnose that.
func manifestOriginalSources(crateDir string) (string, []string) {
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return "", nil
	}
	var m struct {
		Unit  string   `json:"unit"`
		Files []string `json:"files"`
	}
	if json.Unmarshal(raw, &m) != nil {
		return "", nil
	}
	files := m.Files
	if len(files) == 0 && m.Unit != "" {
		files = []string{m.Unit}
	}
	return originalSourceRoot(crateDir, files)
}

// stdlibCopyPortFiles lists hand-written Go source files: tests, generated bridge/driver
// files and the same work/vendor/testdata folders portVersion ignores are left out.
func stdlibCopyPortFiles(crateDir string) []string {
	generatedAtRoot := map[string]bool{"answer.go": true, "wire.go": true, "wasm_support.go": true}
	generatedCmd := map[string]bool{
		"cmd/godriver": true, "cmd/gobench": true, "cmd/portlib": true,
		"cmd/portctl": true, "cmd/portwasm": true,
	}
	var files []string
	_ = filepath.WalkDir(crateDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		rel, err := filepath.Rel(crateDir, path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if entry.IsDir() {
			if rel == "." {
				return nil
			}
			name := entry.Name()
			if strings.HasPrefix(name, ".") || name == "work" || name == "vendor" || name == "testdata" ||
				generatedCmd[rel] {
				return fs.SkipDir
			}
			return nil
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		if !strings.Contains(rel, "/") && generatedAtRoot[rel] {
			return nil
		}
		files = append(files, path)
		return nil
	})
	sort.Strings(files)
	return files
}

// manifestOriginalLanguage reads the manifest's language or infers it from the unit's file
// extensions. Upstream serializes Lang in lowercase ("ts", "python", ...); older manifests have no
// field at all, so the extension is the fallback.
func manifestOriginalLanguage(crateDir string, files []string) langblank.Lang {
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err == nil {
		var m struct {
			Language string `json:"language"`
			Unit     string `json:"unit"`
		}
		if json.Unmarshal(raw, &m) == nil {
			if lang, ok := langblank.FromName(m.Language); ok {
				return lang
			}
			if m.Unit != "" {
				if lang, ok := langblank.FromPath(m.Unit); ok {
					return lang
				}
			}
		}
	}
	for _, f := range files {
		if lang, ok := langblank.FromPath(f); ok {
			return lang
		}
	}
	return langblank.TS
}

// splitInclusiveLines is Rust's str::split_inclusive('\n'): termination keeps the newline and a
// trailing newline does not add an empty last line.
func splitInclusiveLines(s string) []string {
	var out []string
	for len(s) > 0 {
		if nl := strings.IndexByte(s, '\n'); nl >= 0 {
			out = append(out, s[:nl+1])
			s = s[nl+1:]
			continue
		}
		out = append(out, s)
		break
	}
	return out
}

// componentCode mirrors upstream's stdlib_copies::component_code: an Astro frontmatter block and
// the script blocks of a Vue, Svelte or Astro file are code; the template text is not. Line
// numbers stay those of the file.
func componentCode(path, text string) string {
	if strings.HasSuffix(path, ".astro") {
		lines := splitInclusiveLines(text)
		if len(lines) > 0 && strings.TrimSpace(lines[0]) == "---" {
			start := len(lines[0])
			end := start
			for _, line := range lines[1:] {
				if strings.TrimSpace(line) == "---" {
					return "\n" + text[start:end] + ts.ScriptOf(path, text[end:])
				}
				end += len(line)
			}
		}
	}
	return ts.ScriptOf(path, text)
}

// importedStdlibNames finds local aliases for standard-library functions the original imports:
// `import { extname as ext } from "path"` and `from os.path import splitext as sx`. A bare call is
// only accepted when its name came from such an import.
func importedStdlibNames(source string) map[string]string {
	kept := make([]string, 0)
	for _, line := range strings.Split(source, "\n") {
		if !isStdlibCopyComment(line) {
			kept = append(kept, line)
		}
	}
	source = strings.Join(kept, "\n")
	names := map[string]string{}
	tsImport := regexp.MustCompile(`(?s)\bimport\s*\{([^}]*)\}\s*from\s*['"](?:node:)?path['"]`)
	pythonImport := regexp.MustCompile(`(?m)^\s*from\s+(os\.path|urllib\.parse)\s+import\s+(\([^)]*\)|[^\n]+)`)
	for _, match := range tsImport.FindAllStringSubmatch(source, -1) {
		for _, item := range strings.Split(match[1], ",") {
			if original, local, ok := importName(item); ok {
				names["path:"+local] = original
			}
		}
	}
	for _, match := range pythonImport.FindAllStringSubmatch(source, -1) {
		var lines []string
		for _, line := range strings.Split(match[2], "\n") {
			if hash := strings.IndexByte(line, '#'); hash >= 0 {
				line = line[:hash]
			}
			lines = append(lines, line)
		}
		imports := strings.TrimSpace(strings.Join(lines, "\n"))
		imports = strings.TrimPrefix(strings.TrimSuffix(imports, ")"), "(")
		for _, item := range strings.Split(imports, ",") {
			if original, local, ok := importName(item); ok {
				names[match[1]+":"+local] = original
			}
		}
	}
	return names
}

// importName parses `name`, `name as local` or one invalid item the way upstream does.
func importName(item string) (original, local string, ok bool) {
	parts := strings.Fields(item)
	if len(parts) == 0 {
		return "", "", false
	}
	original = parts[0]
	switch {
	case len(parts) == 1:
		local = original
	case len(parts) == 3 && parts[1] == "as":
		local = parts[2]
	default:
		return "", "", false
	}
	return original, local, original != "" && local != ""
}

// importedOriginalCall accepts a bare call only for the function names whose owning module the
// original imports. The line is the blanked code, so a name inside a string is not a call.
func importedOriginalCall(index int, names map[string]string, line string) (string, bool) {
	allowed := []struct {
		module    string
		functions []string
	}{}
	switch index {
	case 0:
		allowed = []struct {
			module    string
			functions []string
		}{{"path", []string{"extname"}}, {"os.path", []string{"splitext"}}}
	case 1:
		allowed = []struct {
			module    string
			functions []string
		}{{"path", []string{"basename"}}, {"os.path", []string{"basename"}}}
	case 2:
		allowed = []struct {
			module    string
			functions []string
		}{{"path", []string{"join"}}, {"os.path", []string{"join"}}}
	case 5:
		allowed = []struct {
			module    string
			functions []string
		}{{"urllib.parse", []string{"quote", "quote_plus"}}}
	}
	keys := make([]string, 0, len(names))
	for key := range names {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		original := names[key]
		module, local, hasModule := strings.Cut(key, ":")
		if !hasModule {
			continue
		}
		permitted := false
		for _, row := range allowed {
			if row.module != module {
				continue
			}
			for _, fn := range row.functions {
				if fn == original {
					permitted = true
				}
			}
		}
		if !permitted {
			continue
		}
		for start := strings.Index(line, local); start >= 0; {
			end := start + len(local)
			before := byte(0)
			if start > 0 {
				before = line[start-1]
			}
			boundary := before == 0 || !(isWordByte(before) || before == '.')
			if boundary && strings.HasPrefix(strings.TrimLeft(line[end:], " \t\r\n"), "(") {
				return original, true
			}
			next := strings.Index(line[start+1:], local)
			if next < 0 {
				break
			}
			start += 1 + next
		}
	}
	return "", false
}

// isWordByte matches the identifier bytes upstream treats as part of a name in the alias check.
func isWordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '$'
}

// findStdlibCopies finds every hand-written copy in the port of a routine the original calls.
// An original call comes from executable code, not from a comment or a string; the reported
// spelling is sliced from the raw line, so a literal argument stays in the message.
func findStdlibCopies(crateDir string) []stdlibCopyFinding {
	root, originalFiles := manifestOriginalSources(crateDir)
	if root == "" {
		return nil
	}
	lang := manifestOriginalLanguage(crateDir, originalFiles)
	type originalCall struct {
		at   string
		call string
	}
	calls := make([]*originalCall, len(stdlibCopyRoutines))
	for _, rel := range originalFiles {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			continue
		}
		text := string(raw)
		code := text
		if lang == langblank.TS {
			code = componentCode(filepath.ToSlash(rel), text)
		}
		imported := importedStdlibNames(code)
		blanked := langblank.Blank(lang, code)
		rawLines := strings.Split(code, "\n")
		codeLines := strings.Split(blanked, "\n")
		originalLines := strings.Split(text, "\n")
		for n := 0; n < len(rawLines) && n < len(codeLines); n++ {
			originalLine := rawLines[n]
			if n < len(originalLines) {
				originalLine = originalLines[n]
			}
			if isStdlibCopyComment(originalLine) {
				continue
			}
			rawLine := rawLines[n]
			blankLine := codeLines[n]
			for i, routine := range stdlibCopyRoutines {
				if calls[i] != nil {
					continue
				}
				loc := routine.original.re().FindStringIndex(blankLine)
				var call string
				if loc != nil {
					start, end := loc[0], loc[1]
					for start < end && rawLine[start] == '.' {
						start++
					}
					for end > start && (rawLine[end-1] == '(' || rawLine[end-1] == ' ') {
						end--
					}
					call = rawLine[start:end]
				} else if bare, ok := importedOriginalCall(i, imported, blankLine); ok {
					call = bare
				} else {
					continue
				}
				calls[i] = &originalCall{at: filepath.ToSlash(rel) + ":" + strconv.Itoa(n+1), call: call}
			}
		}
	}
	found := false
	for _, call := range calls {
		if call != nil {
			found = true
			break
		}
	}
	if !found {
		return nil
	}
	var findings []stdlibCopyFinding
	for _, path := range stdlibCopyPortFiles(crateDir) {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(crateDir, path)
		if err != nil {
			continue
		}
		rel = filepath.ToSlash(rel)
		for n, line := range strings.Split(string(raw), "\n") {
			if isStdlibCopyComment(line) {
				continue
			}
			for i, routine := range stdlibCopyRoutines {
				if calls[i] == nil {
					continue
				}
				m := routine.port.re().FindString(line)
				if m == "" {
					continue
				}
				code := strings.TrimSpace(m)
				code = strings.TrimPrefix(code, ".")
				findings = append(findings, stdlibCopyFinding{
					What:         routine.what,
					PortAt:       rel + ":" + strconv.Itoa(n+1),
					PortCode:     code,
					OriginalAt:   calls[i].at,
					OriginalCall: calls[i].call,
					Edges:        routine.edges,
				})
			}
		}
	}
	return findings
}

// checkStdlibCopies is the Go form of upstream stdlib_copies::check. Without
// gate-settings.json or with block_stdlib_copies false, findings are reported as notes and no
// check fails. With it true, the "stdlib copies" check fails gate.
func checkStdlibCopies(crateDir string) *stdlibCopyReview {
	findings := findStdlibCopies(crateDir)
	if len(findings) == 0 {
		return nil
	}
	settings, err := loadGateSettings(crateDir)
	blocked := err == nil && settings != nil && settings.BlockStdlibCopies
	review := &stdlibCopyReview{Findings: findings, Blocked: blocked}
	if !blocked {
		return review
	}
	lines := make([]string, len(findings))
	for i, finding := range findings {
		lines[i] = finding.line()
	}
	review.Detail = strings.Join(lines, "\n")
	review.Fix = "make each copy follow the routine's rules and record cases for its edge inputs; " +
		"`block_stdlib_copies: false` in " + gateSettingsFile + " lists them as notes instead"
	return review
}
