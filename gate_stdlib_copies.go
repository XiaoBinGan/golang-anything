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
)

// stdlibCopyRoutine is one row of the upstream stdlib_copies ROUTINES table: a routine the
// original calls, a hand-written version in the port, and inputs where the two usually differ.
type stdlibCopyRoutine struct {
	what     string
	original *regexp.Regexp
	port     *regexp.Regexp
	edges    string
}

// stdlibCopyRoutines is the Go form of upstream's ROUTINES. The original patterns cover the
// languages a unit may come from; the port patterns match hand-written Go instead of Rust.
var stdlibCopyRoutines = []stdlibCopyRoutine{
	{
		what:     "file extension split",
		original: regexp.MustCompile(`\b(?:path\.extname|os\.path\.splitext|File\.extname|filepath\.Ext|path\.Ext|Path\.GetExtension|pathinfo)\s*\(`),
		port:     regexp.MustCompile(`strings\.(?:LastIndex(?:Byte)?|SplitN?)\(\s*[^,()]+,\s*(?:"\."|'\.')(?:\s*,\s*[^)]+)?\)`),
		edges:    `"..png", ".bashrc", "a.b/c", "file.", "archive.tar.gz"`,
	},
	{
		what:     "file basename split",
		original: regexp.MustCompile(`\bbasename\s*\(|\b(?:filepath|path)\.Base\(|\bPath\.GetFileName\(`),
		port:     regexp.MustCompile(`strings\.(?:LastIndex(?:Byte)?|SplitN?)\(\s*[^,()]+,\s*(?:"/"|'/')(?:\s*,\s*[^)]+)?\)`),
		edges:    `"dir/", "/", "", "a//b", "C:\\x"`,
	},
	{
		what:     "path join",
		original: regexp.MustCompile(`\b(?:path\.join|os\.path\.join|File\.join|filepath\.Join|path\.Join|Path\.Combine|Paths\.get)\s*\(`),
		port:     regexp.MustCompile(`fmt\.Sprintf\(\s*"[^"]*%(?:s|v|q)[^"]*/[^"]*%(?:s|v|q)|\+\s*"/"\s*\+|strings\.Join\(\s*[^,()]+,\s*"/"\s*\)`),
		edges:    `("a/", "b"), ("a", "/b"), ("", "b"), ("a", "..")`,
	},
	{
		what:     "whitespace trim",
		original: regexp.MustCompile(`\.trim\(\)|\.strip\(\)|\.strip(?:[^\w(?!]|$)|\bstrings\.TrimSpace\(|\.Trim\(\)|\btrim\(\s*\$`),
		port:     regexp.MustCompile(`strings\.Trim(?:Left|Right)?\(\s*[^,()]+,\s*"[ \t\r\n\\trnfv]+"\s*\)|strings\.TrimFunc\(\s*[^,()]+,\s*unicode\.IsSpace\s*\)`),
		edges:    `"\u{a0}x" (no-break space), "\u{feff}x" (BOM), "\u{2028}x", "\r\n\tx\u{b}"`,
	},
	{
		what:     "case-insensitive compare",
		original: regexp.MustCompile(`\bstrings\.EqualFold\(|\bcasecmp\??\s*\(|\bequalsIgnoreCase\(|\bstrn?casecmp\(|\b(?:Ordinal|InvariantCulture|CurrentCulture)IgnoreCase\b|\bignoreCase\s*=\s*true|\.casefold\(\)`),
		port:     regexp.MustCompile(`strings\.To(?:Lower|Upper)\(\s*[^()]+\)\s*==|==\s*strings\.To(?:Lower|Upper)\(\s*[^()]+\)`),
		edges:    `"ß" and "SS", "İ" and "i", "K" (Kelvin sign) and "k", "ﬀ" and "FF"`,
	},
	{
		what:     "URL encoding",
		original: regexp.MustCompile(`\b(?:encodeURIComponent|encodeURI|quote_plus|quote|urlencode|rawurlencode|CGI\.escape|URI\.encode_www_form_component|ERB::Util\.url_encode|URLEncoder\.encode|url\.QueryEscape|url\.PathEscape|Uri\.EscapeDataString|WebUtility\.UrlEncode)\s*\(`),
		port:     regexp.MustCompile(`%%%0?2[xX]`),
		edges:    `" " (%20 or +), "~", "!*'()", "é" (two UTF-8 bytes), "/"`,
	},
	{
		what:     "integer parsing with a radix",
		original: regexp.MustCompile(`\bparseInt\s*\([^,()]*,|\bint\s*\([^,()]*,\s*\w+\s*\)|\.to_i\(\s*\d+\s*\)|\bInteger\s*\([^,()]*,\s*\d+|\bstrconv\.Parse(?:Int|Uint)\(|\b(?:Integer\.parseInt|Long\.parseLong|Integer\.valueOf)\s*\([^,()]*,|\bstrtou?ll?\s*\(|\bConvert\.ToU?Int(?:16|32|64)\s*\([^,()]*,|\b(?:hexdec|bindec|octdec)\s*\(|\bintval\s*\([^,()]*,|\.to(?:Int|Long)\(\s*\d+\s*\)`),
		port:     regexp.MustCompile(`strings\.(?:IndexAny|IndexByte|IndexRune|ContainsRune|Contains)\(\s*"[0-9a-fA-F]{2,}"`),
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

// findStdlibCopies finds every hand-written copy in the port of a routine the original calls.
// An original call is looked up once per routine; missing files are skipped like upstream.
func findStdlibCopies(crateDir string) []stdlibCopyFinding {
	root, originalFiles := manifestOriginalSources(crateDir)
	if root == "" {
		return nil
	}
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
		for n, line := range strings.Split(string(raw), "\n") {
			if isStdlibCopyComment(line) {
				continue
			}
			for i, routine := range stdlibCopyRoutines {
				if calls[i] != nil {
					continue
				}
				m := routine.original.FindString(line)
				if m == "" {
					continue
				}
				call := strings.TrimRight(m, "( ")
				call = strings.TrimPrefix(call, ".")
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
				m := routine.port.FindString(line)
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
