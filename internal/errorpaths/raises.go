package errorpaths

import (
	"regexp"
	"strings"
	"sync"
	"unicode"
)

// Language names one original source language for the line-based raise scanner.
type Language string

// Languages upstream error_paths::raise_lines reads. C has no way to raise, and an unknown
// language is not guessed at.
const (
	TS         Language = "ts"
	Python     Language = "python"
	Ruby       Language = "ruby"
	Go         Language = "go"
	Java       Language = "java"
	Kotlin     Language = "kotlin"
	PHP        Language = "php"
	CSharp     Language = "csharp"
	PowerShell Language = "powershell"
	Swift      Language = "swift"
	C          Language = "c"
)

// ExportSite is one original export's declaration line: File is the name SourceFile.Name uses,
// and Line is 1-based, in the original file's coordinates.
type ExportSite struct {
	Name string
	File string
	Line int
}

type raiseComments struct {
	line         []string
	lineAnywhere bool
	blockOpen    string
	blockClose   string
}

func raiseStyle(lang Language) (raiseComments, bool) {
	switch lang {
	case Python:
		return raiseComments{line: []string{"#"}, lineAnywhere: true}, true
	case Ruby:
		return raiseComments{line: []string{"#"}, blockOpen: "=begin", blockClose: "=end"}, true
	case PowerShell:
		return raiseComments{line: []string{"#"}, lineAnywhere: true, blockOpen: "<#", blockClose: "#>"}, true
	case PHP:
		return raiseComments{line: []string{"#", "//"}, lineAnywhere: true, blockOpen: "/*", blockClose: "*/"}, true
	case TS, Go, C, Java, Kotlin, CSharp, Swift:
		return raiseComments{line: []string{"//"}, lineAnywhere: true, blockOpen: "/*", blockClose: "*/"}, true
	default:
		return raiseComments{}, false
	}
}

// ReadsRaises reports whether lang has an error-raising form this scanner reads. C has none.
func ReadsRaises(lang Language) bool {
	if lang == C {
		return false
	}
	_, ok := raiseStyle(lang)
	return ok
}

type raiseScanner struct {
	style     raiseComments
	inComment bool
	inString  rune
}

func newRaiseScanner(lang Language) *raiseScanner {
	style, _ := raiseStyle(lang)
	return &raiseScanner{style: style}
}

func (s *raiseScanner) inside() bool {
	return s.inComment || s.inString != 0
}

func hasRunes(chars []rune, at int, token string) bool {
	tokenRunes := []rune(token)
	if at < 0 || at+len(tokenRunes) > len(chars) {
		return false
	}
	for i, r := range tokenRunes {
		if chars[at+i] != r {
			return false
		}
	}
	return true
}

// line is upstream's Scanner::line: block comments are removed, line comments end the line
// (except Ruby's, which is read only at the start of a line), and strings are kept or blanked.
// Backtick strings span lines; all other quoting is reset at the end of each line.
func (s *raiseScanner) line(text string, blankStrings bool) string {
	chars := []rune(text)
	start := 0
	for start < len(chars) && unicode.IsSpace(chars[start]) {
		start++
	}
	var out strings.Builder
	escaped := false
	for k := 0; k < len(chars); {
		if s.inComment {
			if s.style.blockClose != "" && hasRunes(chars, k, s.style.blockClose) {
				s.inComment = false
				k += len([]rune(s.style.blockClose))
				out.WriteRune(' ')
			} else {
				k++
			}
			continue
		}
		if s.inString == 0 {
			if s.style.blockOpen != "" && hasRunes(chars, k, s.style.blockOpen) {
				s.inComment = true
				k += len([]rune(s.style.blockOpen))
				continue
			}
			trusted := s.style.lineAnywhere || k == start
			commented := false
			if trusted {
				for _, prefix := range s.style.line {
					if hasRunes(chars, k, prefix) {
						commented = true
						break
					}
				}
			}
			if commented {
				break
			}
		}
		c := chars[k]
		k++
		wasInString := s.inString != 0
		switch {
		case s.inString != 0 && escaped:
			escaped = false
		case s.inString != 0 && c == '\\':
			escaped = true
		case s.inString != 0 && c == s.inString:
			s.inString = 0
		case s.inString != 0:
		case c == '"' || c == '\'' || c == '`':
			s.inString = c
		}
		if blankStrings && wasInString && s.inString != 0 {
			out.WriteRune(' ')
		} else {
			out.WriteRune(c)
		}
	}
	if s.inString != '`' {
		s.inString = 0
	}
	return out.String()
}

func raiseLinesOutsideBlockComments(lang Language, lines []string) []string {
	style, _ := raiseStyle(lang)
	if style.blockOpen == "" {
		return append([]string(nil), lines...)
	}
	scan := newRaiseScanner(lang)
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = scan.line(line, false)
	}
	return out
}

func raiseIsComment(style raiseComments, line string) bool {
	trimmed := strings.TrimLeftFunc(line, unicode.IsSpace)
	for _, prefix := range style.line {
		if strings.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	if style.blockOpen != "" && strings.HasPrefix(trimmed, style.blockOpen) {
		return true
	}
	return strings.HasPrefix(trimmed, "*")
}

func raiseOpensBlock(style raiseComments, line string) bool {
	return style.blockOpen != "" && strings.HasPrefix(strings.TrimLeftFunc(line, unicode.IsSpace), style.blockOpen)
}

func raiseIndent(line string) int {
	n := 0
	for _, r := range line {
		if !unicode.IsSpace(r) {
			break
		}
		n++
	}
	return n
}

// pythonBrackets counts the brackets a Python line opens outside strings and comments, and
// tracks the triple-quoted string the line leaves open (or closes). Single-quoted strings reset at
// the end of the line, as upstream does.
func pythonBrackets(line string, open *string) int {
	chars := []rune(line)
	depth := 0
	escaped := false
	for k := 0; k < len(chars); {
		c := chars[k]
		if *open != "" {
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if hasRunes(chars, k, *open) {
				k += len([]rune(*open))
				*open = ""
				continue
			}
			k++
			continue
		}
		if hasRunes(chars, k, `"""`) || hasRunes(chars, k, `'''`) {
			if c == '"' {
				*open = `"""`
			} else {
				*open = `'''`
			}
			k += 3
			continue
		}
		switch c {
		case '"':
			*open = `"`
		case '\'':
			*open = `'`
		case '#':
			if *open == `"` || *open == `'` {
				*open = ""
			}
			return depth
		case '(', '[', '{':
			if *open == "" {
				depth++
			}
		case ')', ']', '}':
			if *open == "" {
				depth--
			}
		}
		k++
	}
	if *open == `"` || *open == `'` {
		*open = ""
	}
	return depth
}

// raiseBody returns the half-open range of lines in the definition that starts at start. It
// follows upstream's indentation rule for Python, its matching `end` for Ruby, and braces for
// the C family and Go.
func raiseBody(lang Language, lines []string, start int) (int, int) {
	if start < 0 || start >= len(lines) {
		return start, start
	}
	style, _ := raiseStyle(lang)
	switch lang {
	case Python:
		base := raiseIndent(lines[start])
		end := start + 1
		var open string
		depth := pythonBrackets(lines[start], &open)
		for end < len(lines) && (depth > 0 || open != "") {
			depth += pythonBrackets(lines[end], &open)
			end++
		}
		for end < len(lines) && (strings.TrimSpace(lines[end]) == "" || raiseIndent(lines[end]) > base) {
			end++
		}
		return start, end
	case Ruby:
		base := raiseIndent(lines[start])
		end := len(lines)
		for i := start + 1; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == "end" && raiseIndent(lines[i]) == base {
				end = i + 1
				break
			}
		}
		return start, end
	default:
		depth := 0
		opened := false
		scan := newRaiseScanner(lang)
		for i := start; i < len(lines); i++ {
			line := lines[i]
			if !scan.inside() && raiseIsComment(style, line) && !raiseOpensBlock(style, line) {
				continue
			}
			for _, c := range scan.line(line, true) {
				if c == '{' {
					depth++
					opened = true
				} else if c == '}' {
					depth--
				}
			}
			if opened && depth <= 0 {
				return start, i + 1
			}
			if !opened && i > start+10 {
				break
			}
		}
		end := start + 1
		if end > len(lines) {
			end = len(lines)
		}
		return start, end
	}
}

var (
	raiseThrowWordOnce  sync.Once
	raiseThrowWordCache *regexp.Regexp
	raiseRaiseWordOnce  sync.Once
	raiseRaiseWordCache *regexp.Regexp
	goReturnsErrorOnce  sync.Once
	goReturnsErrorCache *regexp.Regexp
	goErrorSiteOnce     sync.Once
	goErrorSiteCache    *regexp.Regexp
)

func raiseThrowWord() *regexp.Regexp {
	raiseThrowWordOnce.Do(func() { raiseThrowWordCache = regexp.MustCompile(`\bthrow\b`) })
	return raiseThrowWordCache
}

func raiseRaiseWord() *regexp.Regexp {
	raiseRaiseWordOnce.Do(func() { raiseRaiseWordCache = regexp.MustCompile(`\braise\b`) })
	return raiseRaiseWordCache
}

func goReturnsError() *regexp.Regexp {
	goReturnsErrorOnce.Do(func() { goReturnsErrorCache = regexp.MustCompile(`\)\s*(?:\([^)]*\berror\s*\)|error)\s*$`) })
	return goReturnsErrorCache
}

func goErrorSite() *regexp.Regexp {
	goErrorSiteOnce.Do(func() { goErrorSiteCache = regexp.MustCompile(`errors\.New|fmt\.Errorf|return [^\n]*\berr\b`) })
	return goErrorSiteCache
}

// raiseLines finds the 0-based lines inside [start,end) where the function fails on purpose.
// code is the file with its block comments removed.
func raiseLines(lang Language, code []string, start, end int) []int {
	if start < 0 || start >= end || start >= len(code) {
		return nil
	}
	if end > len(code) {
		end = len(code)
	}
	style, ok := raiseStyle(lang)
	if !ok || lang == C {
		return nil
	}
	findAll := func(re *regexp.Regexp) []int {
		var out []int
		for i := start; i < end; i++ {
			if !raiseIsComment(style, code[i]) && re.MatchString(code[i]) {
				out = append(out, i)
			}
		}
		return out
	}
	switch lang {
	case TS, Java, Kotlin, PHP, CSharp, PowerShell, Swift:
		return findAll(raiseThrowWord())
	case Python, Ruby:
		return findAll(raiseRaiseWord())
	case Go:
		open := start
		found := false
		for i := start; i < end; i++ {
			if strings.Contains(code[i], "{") {
				open = i
				found = true
				break
			}
		}
		if !found {
			open = start
		}
		signature := strings.Join(code[start:open+1], " ")
		head := signature
		if at := strings.IndexByte(head, '{'); at >= 0 {
			head = head[:at]
		}
		if !goReturnsError().MatchString(strings.TrimRightFunc(head, unicode.IsSpace)) {
			return nil
		}
		if sites := findAll(goErrorSite()); len(sites) > 0 {
			return sites
		}
		return []int{start}
	default:
		return nil
	}
}

func splitSourceLines(src string) []string {
	if src == "" {
		return nil
	}
	src = strings.ReplaceAll(src, "\r\n", "\n")
	lines := strings.Split(src, "\n")
	if strings.HasSuffix(src, "\n") {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// Raises is a bounded port of upstream error_paths::raise_sites: for each export, it lists every
// line in the export's original body that throws or raises on purpose (or, for Go, returns an
// error). The exports come from the manifest and keep their order; files are supplied in memory,
// so no filesystem, `enable`-block line shift or export-AST resolution is done here. An export
// whose file is missing or whose line is outside that file is skipped. Use FirstSites to keep
// upstream `raises`'s one-site-per-export result, then Unreached or Verdict on it.
func Raises(lang Language, files []SourceFile, exports []ExportSite) []RaiseSite {
	if !ReadsRaises(lang) {
		return nil
	}
	type scannedFile struct {
		lines []string
		code  []string
	}
	byName := map[string]*scannedFile{}
	for _, f := range files {
		if _, seen := byName[f.Name]; seen {
			continue
		}
		lines := splitSourceLines(string(f.Src))
		byName[f.Name] = &scannedFile{lines: lines, code: raiseLinesOutsideBlockComments(lang, lines)}
	}
	var out []RaiseSite
	for _, export := range exports {
		file := byName[export.File]
		if file == nil {
			continue
		}
		start := export.Line - 1
		if start < 0 || start >= len(file.lines) {
			continue
		}
		from, to := raiseBody(lang, file.lines, start)
		for _, at := range raiseLines(lang, file.code, from, to) {
			out = append(out, RaiseSite{
				Export: export.Name,
				File:   export.File,
				Line:   at + 1,
				Text:   strings.TrimSpace(file.lines[at]),
			})
		}
	}
	return out
}
