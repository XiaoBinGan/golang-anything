package profile

import (
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// hotpathMeasure is the attribute upstream inserts in front of every measured function. It is
// placed at the start of the line so line numbers in the instrumented copy still name the lines
// of the original source.
const hotpathMeasure = "#[hotpath::measure] "

// rustLines splits source the way Rust's str::lines does: \n or \r\n ends a line and a final
// terminator does not produce another empty line.
func rustLines(source string) []string {
	if source == "" {
		return nil
	}
	lines := strings.Split(source, "\n")
	if strings.HasSuffix(source, "\n") {
		lines = lines[:len(lines)-1]
	}
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	return lines
}

func joinRustLines(lines []string, trailingNewline bool) string {
	text := strings.Join(lines, "\n")
	if trailingNewline {
		text += "\n"
	}
	return text
}

// instrumentHotpathSource is upstream's inject: it inserts #[hotpath::measure] in front of every
// function with a body in port.rs or port/, at the start of the line so line numbers stay. It
// leaves functions already measured, const fns, trait items, macro_rules! and #[cfg(test)]
// modules alone. The returned lines are 1-based, like the report's unmeasured entries.
func instrumentHotpathSource(source string) (string, []int) {
	lines := rustLines(source)
	out := make([]string, 0, len(lines))
	injected := []int{}
	skipping := false
	testAttr := false
	for i, line := range lines {
		if skipping {
			out = append(out, line)
			skipping = !strings.HasPrefix(line, "}")
			continue
		}
		if strings.HasPrefix(line, "#[cfg(test)]") {
			testAttr = true
			out = append(out, line)
			continue
		}
		if hotpathAtColumnZero(line) {
			item := hotpathWithoutVisibility(line)
			block := (testAttr && strings.HasPrefix(item, "mod ")) ||
				strings.HasPrefix(item, "trait ") ||
				strings.HasPrefix(item, "unsafe trait ") ||
				strings.HasPrefix(item, "macro_rules!")
			testAttr = false
			if block {
				trimmedRight := strings.TrimRightFunc(line, unicode.IsSpace)
				skipping = !(strings.HasSuffix(trimmedRight, "}") || strings.HasSuffix(trimmedRight, ";"))
				out = append(out, line)
				continue
			}
		}
		trimmed := strings.TrimLeftFunc(line, unicode.IsSpace)
		indent := len(line) - len(trimmed)
		if (indent == 0 || indent == 4) &&
			hotpathIsFn(trimmed) &&
			hotpathHasBody(lines[i:]) &&
			!hotpathMeasuredAlready(lines[:i]) {
			out = append(out, line[:indent]+hotpathMeasure+trimmed)
			injected = append(injected, i+1)
		} else {
			out = append(out, line)
		}
	}
	return joinRustLines(out, strings.HasSuffix(source, "\n")), injected
}

func hotpathAtColumnZero(line string) bool {
	if line == "" {
		return false
	}
	r, _ := utf8.DecodeRuneInString(line)
	if unicode.IsSpace(r) || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
		return false
	}
	return true
}

// uninstrumentHotpathSource is upstream's unmeasure: it removes the #[hotpath::measure] on a
// 1-based line and returns the function's name. Line numbers stay intact.
func uninstrumentHotpathSource(text string, line int) (string, string) {
	lines := rustLines(text)
	name := ""
	for i, l := range lines {
		if i+1 != line {
			continue
		}
		plain := strings.Replace(l, hotpathMeasure, "", 1)
		if index := strings.Index(plain, "fn "); index >= 0 {
			rest := plain[index+len("fn "):]
			for _, r := range rest {
				if !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != '_' {
					break
				}
				name += string(r)
			}
		}
		lines[i] = plain
	}
	return joinRustLines(lines, strings.HasSuffix(text, "\n")), name
}

// hotpathWithoutVisibility strips a leading pub(...) or pub visibility from a source line.
func hotpathWithoutVisibility(line string) string {
	line = strings.TrimLeftFunc(line, unicode.IsSpace)
	if rest, ok := strings.CutPrefix(line, "pub("); ok {
		if close := strings.Index(rest, ")"); close >= 0 {
			return strings.TrimLeftFunc(rest[close+1:], unicode.IsSpace)
		}
	}
	if rest, ok := strings.CutPrefix(line, "pub "); ok {
		return rest
	}
	return line
}

// hotpathIsFn reports whether a line, with visibility already allowed for, starts a function.
// Qualifiers are peeled in any order; const fn is deliberately not measured because the
// attribute cannot apply to it.
func hotpathIsFn(line string) bool {
	rest := hotpathWithoutVisibility(line)
	for {
		matched := false
		for _, qualifier := range []string{"default ", "async ", "unsafe "} {
			if after, ok := strings.CutPrefix(rest, qualifier); ok {
				rest = after
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		if after, ok := strings.CutPrefix(rest, "extern "); ok {
			rest = strings.TrimLeftFunc(after, unicode.IsSpace)
			if strings.HasPrefix(rest, `"`) {
				if close := strings.Index(rest[1:], `"`); close >= 0 {
					rest = strings.TrimLeftFunc(rest[1+close+1:], unicode.IsSpace)
				} else {
					rest = ""
				}
			}
			continue
		}
		break
	}
	after, ok := strings.CutPrefix(rest, "fn ")
	if !ok {
		return false
	}
	r, _ := utf8.DecodeRuneInString(after)
	return r != utf8.RuneError && (unicode.IsLetter(r) || r == '_')
}

// hotpathHasBody reports whether the signature starting on the first line reaches a { before a
// top-level ;. It looks at the same first 40 lines as upstream.
func hotpathHasBody(lines []string) bool {
	depth := 0
	for i, line := range lines {
		if i == 40 {
			break
		}
		for _, c := range line {
			switch c {
			case '(', '[':
				depth++
			case ')', ']':
				depth--
			case '{':
				if depth == 0 {
					return true
				}
			case ';':
				if depth == 0 {
					return false
				}
			}
		}
	}
	return false
}

// hotpathMeasuredAlready reports whether the attributes and comments directly above a function
// already contain a hotpath attribute.
func hotpathMeasuredAlready(before []string) bool {
	for i := len(before) - 1; i >= 0; i-- {
		line := strings.TrimLeftFunc(before[i], unicode.IsSpace)
		if !strings.HasPrefix(line, "#[") && !strings.HasPrefix(line, "//") {
			break
		}
		if strings.Contains(line, "hotpath::") {
			return true
		}
	}
	return false
}

// hotpathLibModules is upstream's lib_modules: the mod declarations of lib.rs with the
// attributes directly above them, leaving out modules that hold bindings (#[napi],
// #[pyfunction]...), and adding mod port; when lib.rs has none.
func hotpathLibModules(lib string, src string) []string {
	bindings := []string{
		"#[napi",
		"#[pyfunction",
		"#[pymodule",
		"#[pyclass",
		"#[pymethods",
		"no_mangle",
		"#[magnus",
	}
	lines := rustLines(lib)
	out := []string{}
	port := false
	for i, line := range lines {
		item := hotpathWithoutVisibility(line)
		after, ok := strings.CutPrefix(item, "mod ")
		if !ok {
			continue
		}
		after = strings.TrimRightFunc(after, unicode.IsSpace)
		name, ok := strings.CutSuffix(after, ";")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if startsWithWhitespace(line) {
			continue
		}
		file := ""
		for _, candidate := range []string{
			filepath.Join(src, name+".rs"),
			filepath.Join(src, name, "mod.rs"),
		} {
			if text, err := os.ReadFile(candidate); err == nil {
				file = string(text)
				break
			}
		}
		if name != "port" && containsAny(file, bindings) {
			continue
		}
		if name == "port" {
			port = true
		}
		attrs := []string{}
		for j := i - 1; j >= 0 && strings.HasPrefix(lines[j], "#["); j-- {
			attrs = append(attrs, lines[j])
		}
		var decl strings.Builder
		for j := len(attrs) - 1; j >= 0; j-- {
			decl.WriteString(attrs[j])
			decl.WriteByte('\n')
		}
		decl.WriteString("mod " + name + ";\n")
		out = append(out, decl.String())
	}
	if !port {
		out = append(out, "mod port;\n")
	}
	return out
}

func startsWithWhitespace(s string) bool {
	if s == "" {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsSpace(r)
}

func containsAny(text string, needles []string) bool {
	for _, needle := range needles {
		if strings.Contains(text, needle) {
			return true
		}
	}
	return false
}

// hotpathTopLevelUses is upstream's top_level_uses: the top-level use items of port.rs so the
// generated replay program can name its parameter types too. Relative imports (super::, self::)
// and uses inside functions are left out.
func hotpathTopLevelUses(port string) []string {
	out := []string{}
	current := ""
	active := false
	for _, line := range rustLines(port) {
		if active {
			current += line + "\n"
			if strings.HasSuffix(strings.TrimRightFunc(line, unicode.IsSpace), ";") {
				out = append(out, current)
				current = ""
				active = false
			}
			continue
		}
		item := hotpathWithoutVisibility(line)
		rest, ok := strings.CutPrefix(item, "use ")
		if !ok || startsWithWhitespace(line) {
			continue
		}
		if strings.HasPrefix(rest, "super::") || strings.HasPrefix(rest, "self::") {
			continue
		}
		text := "use " + rest + "\n"
		if strings.HasSuffix(strings.TrimRightFunc(line, unicode.IsSpace), ";") {
			out = append(out, text)
		} else {
			current = text
			active = true
		}
	}
	return out
}
