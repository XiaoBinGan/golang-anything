//go:build !cgo

package ts

import (
	"regexp"
	"strings"
	"sync"
)

var (
	pythonFunctionLineOnce  sync.Once
	pythonFunctionLineCache *regexp.Regexp
	pythonClassLineOnce     sync.Once
	pythonClassLineCache    *regexp.Regexp
)

func pythonFunctionLine() *regexp.Regexp {
	pythonFunctionLineOnce.Do(func() { pythonFunctionLineCache = regexp.MustCompile(`^(?:async\s+)?def\s+([A-Za-z_][A-Za-z0-9_]*)`) })
	return pythonFunctionLineCache
}

func pythonClassLine() *regexp.Regexp {
	pythonClassLineOnce.Do(func() { pythonClassLineCache = regexp.MustCompile(`^class\s+([A-Za-z_][A-Za-z0-9_]*)`) })
	return pythonClassLineCache
}

// pythonExportNamesImpl is the source-only fallback for builds without cgo. It
// reads top-level definitions and literal __all__ assignments; the cgo reader
// is the full syntax-tree version.
func pythonExportNamesImpl(_ string, source string) []string {
	lines := strings.Split(strings.ReplaceAll(source, "\r\n", "\n"), "\n")
	var functions, classes []string
	var listed []string
	scoped, invalid := false, false
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indented := len(line) > 0 && (line[0] == ' ' || line[0] == '\t')
		if indented {
			if strings.HasPrefix(trimmed, "__all__") && pythonLineWritesAll(trimmed) {
				invalid = true
			}
			continue
		}
		if match := pythonFunctionLine().FindStringSubmatch(trimmed); match != nil {
			functions = append(functions, match[1])
			continue
		}
		if match := pythonClassLine().FindStringSubmatch(trimmed); match != nil {
			classes = append(classes, match[1])
			continue
		}
		if !strings.HasPrefix(trimmed, "__all__") {
			if strings.HasPrefix(trimmed, "__all__.") || strings.HasPrefix(trimmed, "__all__[") && pythonLineWritesAll(trimmed) {
				invalid = true
			}
			continue
		}
		if strings.HasPrefix(trimmed, "__all__:") && !strings.Contains(trimmed, "=") {
			continue
		}
		if strings.HasPrefix(trimmed, "__all__.") || strings.HasPrefix(trimmed, "__all__[") {
			invalid = true
			continue
		}
		assignment := strings.Index(trimmed, "=")
		if assignment < 0 {
			invalid = true
			continue
		}
		operatorStart := assignment
		if assignment > 0 && trimmed[assignment-1] == '+' {
			operatorStart = assignment - 1
		}
		operator := trimmed[operatorStart : assignment+1]
		if operator != "=" && operator != "+=" {
			invalid = true
			continue
		}
		value := trimmed[assignment+1:]
		for !pythonLiteralComplete(value) && i+1 < len(lines) {
			i++
			value += "\n" + lines[i]
		}
		values, ok := pythonAllLiterals(value)
		if !ok || (operator == "+=" && !scoped) {
			invalid = true
			continue
		}
		if operator == "=" {
			listed = values
		} else {
			listed = append(listed, values...)
		}
		scoped = true
	}
	visible := func(name string) bool {
		if invalid || !scoped {
			return !strings.HasPrefix(name, "_")
		}
		for _, name2 := range listed {
			if name2 == name {
				return true
			}
		}
		return false
	}
	out := make([]string, 0, len(functions)+len(classes))
	for _, name := range functions {
		if visible(name) {
			out = append(out, name)
		}
	}
	for _, name := range classes {
		if visible(name) {
			out = append(out, name)
		}
	}
	return out
}

func pythonLineWritesAll(line string) bool {
	return strings.HasPrefix(line, "__all__") && (strings.Contains(line, ".") || strings.Contains(line, "[") ||
		strings.Contains(line, "="))
}

func pythonLiteralComplete(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return false
	}
	depth := 0
	var quote byte
	for at := 0; at < len(value); at++ {
		c := value[at]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
		case '#':
			if end := strings.IndexByte(value[at:], '\n'); end >= 0 {
				at += end
			} else {
				return depth == 0
			}
		case '[', '(':
			depth++
		case ']', ')':
			depth--
		}
	}
	return depth == 0 && quote == 0
}
