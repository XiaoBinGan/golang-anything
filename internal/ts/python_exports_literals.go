package ts

import "strings"

// pythonAllLiterals reads the string literals of a Python __all__ value.
// Only plain (optionally raw or unicode-prefixed) strings and literal lists or
// tuples are accepted. An escape, a computed value or any other expression makes
// the whole value unknown, matching the upstream reader: in that case Python's
// underscore visibility rule applies instead.
func pythonAllLiterals(text string) ([]string, bool) {
	text = strings.TrimSpace(text)
	switch {
	case strings.HasPrefix(text, "[") && strings.HasSuffix(text, "]"):
		text = strings.TrimSpace(text[1 : len(text)-1])
	case strings.HasPrefix(text, "(") && strings.HasSuffix(text, ")"):
		text = strings.TrimSpace(text[1 : len(text)-1])
	}
	names := []string{}
	for at := 0; ; {
		for at < len(text) {
			if text[at] == '#' {
				if end := strings.IndexByte(text[at:], '\n'); end >= 0 {
					at += end + 1
					continue
				}
				at = len(text)
				break
			}
			if text[at] == ',' || text[at] == ' ' || text[at] == '\t' || text[at] == '\r' || text[at] == '\n' {
				at++
				continue
			}
			break
		}
		if at >= len(text) {
			return names, true
		}
		value, next, ok := pythonLiteralString(text, at)
		if !ok {
			return nil, false
		}
		names = append(names, value)
		at = next
	}
}

// pythonLiteralString reads one undecorated Python string literal at at.
// Escapes are refused rather than interpreted: __all__ is only trusted when its
// names are the literal characters the source shows.
func pythonLiteralString(text string, at int) (string, int, bool) {
	start := at
	if at < len(text) && (text[at] == 'r' || text[at] == 'R' || text[at] == 'u' || text[at] == 'U') {
		at++
	}
	if at >= len(text) || (text[at] != '\'' && text[at] != '"') {
		return "", start, false
	}
	quote := text[at]
	triple := at+2 < len(text) && text[at+1] == quote && text[at+2] == quote
	if triple {
		at += 3
	} else {
		at++
	}
	begin := at
	for at < len(text) {
		if text[at] == '\\' {
			return "", start, false
		}
		if triple {
			if at+2 < len(text) && text[at] == quote && text[at+1] == quote && text[at+2] == quote {
				return text[begin:at], at + 3, true
			}
		} else if text[at] == quote {
			return text[begin:at], at + 1, true
		} else if text[at] == '\n' {
			return "", start, false
		}
		at++
	}
	return "", start, false
}
