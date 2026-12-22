package walk

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
)

// ignoreMatch is the decision of one ignore file for a path.
type ignoreMatch uint8

const (
	ignoreNoMatch ignoreMatch = iota
	ignoreExcluded
	ignoreIncluded
)

// ignoreRule is one compiled, non-empty, non-comment line of an ignore file.
type ignoreRule struct {
	pattern  *regexp.Regexp
	basename bool
	negated  bool
	dirOnly  bool
}

func (r ignoreRule) matches(rel string, isDir bool) bool {
	if r.dirOnly && !isDir {
		return false
	}
	if r.basename {
		rel = path.Base(rel)
	}
	return r.pattern.MatchString(rel)
}

type ignoreRuleSet struct {
	rules []ignoreRule
}

// match returns the last rule in the file that matches. This is git's rule
// within one .gitignore: a later negation can re-include an earlier ignore.
func (s *ignoreRuleSet) match(rel string, isDir bool) ignoreMatch {
	if s == nil {
		return ignoreNoMatch
	}
	for i := len(s.rules) - 1; i >= 0; i-- {
		rule := s.rules[i]
		if !rule.matches(rel, isDir) {
			continue
		}
		if rule.negated {
			return ignoreIncluded
		}
		return ignoreExcluded
	}
	return ignoreNoMatch
}

// loadIgnoreRules reads path if it is a regular file. A missing ignore file,
// or a directory with that name, simply contributes no rules.
func loadIgnoreRules(path string) (*ignoreRuleSet, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseIgnoreRules(string(data)), nil
}

func parseIgnoreRules(text string) *ignoreRuleSet {
	set := &ignoreRuleSet{}
	text = strings.TrimPrefix(text, "\uFEFF")
	for _, line := range strings.Split(text, "\n") {
		if rule, ok := parseIgnoreRule(line); ok {
			set.rules = append(set.rules, rule)
		}
	}
	return set
}

func parseIgnoreRule(line string) (ignoreRule, bool) {
	line = strings.TrimSuffix(line, "\r")
	line = trimIgnoreTrailingSpaces(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return ignoreRule{}, false
	}

	negated := false
	if strings.HasPrefix(line, "!") {
		negated = true
		line = line[1:]
	}
	if line == "" {
		return ignoreRule{}, false
	}

	dirOnly := false
	if endsWithUnescapedSlash(line) {
		dirOnly = true
		line = strings.TrimSuffix(line, "/")
	}
	if line == "" {
		return ignoreRule{}, false
	}

	anchored := false
	if strings.HasPrefix(line, "/") {
		anchored = true
		line = strings.TrimPrefix(line, "/")
	}
	if strings.Contains(line, "/") {
		anchored = true
	}
	if line == "" {
		return ignoreRule{}, false
	}

	expr := globToRegexp(line)
	re, err := regexp.Compile("^" + expr + "$")
	if err != nil {
		// A malformed class or range is treated as a literal name; it must
		// never abort a whole repository walk.
		re = regexp.MustCompile("^" + regexp.QuoteMeta(line) + "$")
	}
	return ignoreRule{
		pattern:  re,
		basename: !anchored,
		negated:  negated,
		dirOnly:  dirOnly,
	}, true
}

// trimIgnoreTrailingSpaces removes spaces that are not escaped with a
// backslash. An odd number of backslashes before a space escapes it.
func trimIgnoreTrailingSpaces(s string) string {
	end := len(s)
	for end > 0 && s[end-1] == ' ' {
		backslashes := 0
		for i := end - 2; i >= 0 && s[i] == '\\'; i-- {
			backslashes++
		}
		if backslashes%2 == 1 {
			break
		}
		end--
	}
	return s[:end]
}

func endsWithUnescapedSlash(s string) bool {
	if !strings.HasSuffix(s, "/") {
		return false
	}
	backslashes := 0
	for i := len(s) - 2; i >= 0 && s[i] == '\\'; i-- {
		backslashes++
	}
	return backslashes%2 == 0
}

// globToRegexp translates gitignore's wildmatch subset: *, ?, character
// classes and the special ** forms at path-segment boundaries.
func globToRegexp(pattern string) string {
	p := []rune(pattern)
	var b strings.Builder
	for i := 0; i < len(p); {
		switch p[i] {
		case '\\':
			if i+1 < len(p) {
				b.WriteString(regexp.QuoteMeta(string(p[i+1])))
				i += 2
			} else {
				b.WriteString(`\\`)
				i++
			}
		case '*':
			if i+1 < len(p) && p[i+1] == '*' && (i == 0 || p[i-1] == '/') {
				j := i + 1
				for j < len(p) && p[j] == '*' {
					j++
				}
				if j == len(p) {
					b.WriteString("(?s:.*)")
					i = j
					continue
				}
				if p[j] == '/' {
					b.WriteString("(?s:.*/)?")
					i = j + 1
					continue
				}
			}
			b.WriteString("[^/]*")
			i++
		case '?':
			b.WriteString("[^/]")
			i++
		case '[':
			end := closingClass(p, i)
			if end < 0 {
				b.WriteString(`\[`)
				i++
				continue
			}
			negated, class := classExpression(p[i+1 : end])
			if negated {
				b.WriteString("[^/")
				b.WriteString(class)
				b.WriteString("]")
			} else if class == "" {
				b.WriteString(`\[\]`)
			} else {
				b.WriteString("[")
				b.WriteString(class)
				b.WriteString("]")
			}
			i = end + 1
		default:
			b.WriteString(regexp.QuoteMeta(string(p[i])))
			i++
		}
	}
	return b.String()
}

// closingClass finds the ] ending a character class. A leading ! or ^ is
// part of the class, and a ] immediately after it (or first in the class) is
// a literal member rather than the terminator.
func closingClass(p []rune, open int) int {
	i := open + 1
	if i < len(p) && (p[i] == '!' || p[i] == '^') {
		i++
	}
	if i < len(p) && p[i] == ']' {
		i++
	}
	escaped := false
	for ; i < len(p); i++ {
		if escaped {
			escaped = false
			continue
		}
		if p[i] == '\\' {
			escaped = true
			continue
		}
		if p[i] == ']' {
			return i
		}
	}
	return -1
}

func classExpression(content []rune) (negated bool, class string) {
	if len(content) > 0 && (content[0] == '!' || content[0] == '^') {
		negated = true
		content = content[1:]
	}
	var b strings.Builder
	for i := 0; i < len(content); i++ {
		ch := content[i]
		if ch == '\\' && i+1 < len(content) {
			i++
			b.WriteString(quoteClassRune(content[i]))
			continue
		}
		switch ch {
		case '\\', ']', '^', '[':
			b.WriteString(quoteClassRune(ch))
		default:
			b.WriteRune(ch)
		}
	}
	return negated, b.String()
}

func quoteClassRune(r rune) string {
	switch r {
	case '\\', '[', ']', '-', '^':
		return `\` + string(r)
	default:
		return string(r)
	}
}
