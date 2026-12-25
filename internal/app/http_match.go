package app

import "strings"

// httpWildcardMatch reports whether text matches a recorded response pattern.
// The wildcard shape is the one the recorder writes: "[..]" stands for any run
// of characters inside one line, and a line that is exactly "..." stands for
// any number of complete lines, including none. Everything else matches
// literally. A pattern without wildcards is an exact comparison.
func httpWildcardMatch(pattern, text string) bool {
	if pattern == text {
		return true
	}
	lines := strings.Split(pattern, "\n")
	if len(lines) == 1 && !strings.Contains(pattern, "[..]") && pattern != "..." {
		return false
	}
	actual := strings.Split(text, "\n")
	// row[j] says whether the pattern lines consumed so far can match the first
	// j text lines.
	row := make([]bool, len(actual)+1)
	row[0] = true
	for _, line := range lines {
		next := make([]bool, len(actual)+1)
		if line == "..." {
			// Zero or more whole lines: once a prefix matches, every longer
			// prefix matches too.
			any := false
			for j := 0; j <= len(actual); j++ {
				any = any || row[j]
				next[j] = any
			}
		} else {
			for j := 0; j < len(actual); j++ {
				if row[j] && httpWildcardLine(line, actual[j]) {
					next[j+1] = true
				}
			}
		}
		row = next
	}
	return row[len(actual)]
}

// httpWildcardLine matches one line where each "[..]" consumes any characters
// of that line. The scan remembers the most recent wildcard and retries it one
// byte further when the literal suffix does not line up, so the matching is
// linear in the common case and does not build a regular expression.
func httpWildcardLine(pattern, text string) bool {
	if pattern == text {
		return true
	}
	pi, ti := 0, 0
	star, resume := -1, 0
	for ti < len(text) {
		switch {
		case strings.HasPrefix(pattern[pi:], "[..]"):
			star = pi + len("[..]")
			resume = ti
			pi = star
		case pi < len(pattern) && pattern[pi] == text[ti]:
			pi++
			ti++
		case star >= 0:
			resume++
			ti = resume
			pi = star
		default:
			return false
		}
	}
	for strings.HasPrefix(pattern[pi:], "[..]") {
		pi += len("[..]")
	}
	return pi == len(pattern)
}

// httpHasWildcard reports whether text carries the recorder's wildcard shape.
func httpHasWildcard(text string) bool {
	if strings.Contains(text, "[..]") {
		return true
	}
	for _, line := range strings.Split(text, "\n") {
		if line == "..." {
			return true
		}
	}
	return false
}
