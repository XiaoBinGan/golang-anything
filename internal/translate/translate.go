// Package translate turns a pure function into Go source, from the function's own source text.
//
// What it is for: `synth` has two ways to write `port.go`. A decision table answers exactly the calls that were
// recorded and refuses the rest; this package goes one step further and reads the function's source, so the Go it
// writes answers inputs nobody recorded too. The decision table stays as the fallback, because a translator that
// only knows a subset must not block the crates the table can already finish.
//
// The subset is deliberately small and loud: every construct it does not know is an error with a reason, and the
// export is left to the decision table or to a person. Nothing is guessed.
package translate

import (
	"os"
	"path/filepath"
	"strings"
)

// Param is one parameter, in the original's name and the Go type the translator chose.
type Param struct {
	Name string // the original's name
	Type string // Go type: string, bool, int, int64, float64, rune, or a func type
}

// Func is one translated function.
type Func struct {
	Name    string
	Params  []Param
	Returns string // Go type; "" for a function with no answer
	Body    string // Go statements, indented with one tab per level
	Imports []string
	Public  bool   // an export: it gets a registry wrapper
	Dialect string // "rust" or "python": a wrong-typed argument raises what the original raised
}

// Unit is what a file yielded.
type Unit struct {
	Funcs   map[string]Func
	Skipped map[string]string // export name → why it was not translated
	Consts  []string          // package-level constants the translated functions use, as Go declarations
}

// Translate reads a unit and returns the functions it could translate from source.
func Translate(path string) (Unit, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return Unit{Funcs: map[string]Func{}, Skipped: map[string]string{}}, err
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".rs":
		return translateRust(src), nil
	case ".py", ".pyi":
		return translatePython(src), nil
	}
	return Unit{Funcs: map[string]Func{}, Skipped: map[string]string{}}, nil
}

// GoName turns an identifier from the original into a Go identifier, renaming the keywords Go reserves.
func GoName(name string) string {
	if goKeywords[name] {
		return name + "_"
	}
	return name
}

var goKeywords = map[string]bool{
	"break": true, "case": true, "chan": true, "const": true, "continue": true, "default": true, "defer": true,
	"else": true, "fallthrough": true, "for": true, "func": true, "go": true, "goto": true, "if": true,
	"import": true, "interface": true, "map": true, "package": true, "range": true, "return": true,
	"select": true, "struct": true, "switch": true, "type": true, "var": true,
}

// GoStringLiteral writes a Go double-quoted string literal for a decoded value.
func GoStringLiteral(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				b.WriteString(`\x`)
				b.WriteByte(hexDigit(byte(r) >> 4))
				b.WriteByte(hexDigit(byte(r) & 0xf))
				continue
			}
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func hexDigit(n byte) byte {
	if n < 10 {
		return '0' + n
	}
	return 'a' + n - 10
}

// GoRuneLiteral writes a Go rune literal for one character.
func GoRuneLiteral(r rune) string {
	switch r {
	case '\'':
		return `'\''`
	case '\\':
		return `'\\'`
	case '\n':
		return `'\n'`
	case '\r':
		return `'\r'`
	case '\t':
		return `'\t'`
	}
	return "'" + string(r) + "'"
}

// splitTopLevel splits s on sep, ignoring separators inside brackets and string literals.
func splitTopLevel(s string, sep byte) []string {
	var out []string
	depth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
		case '"':
			i = skipDoubleQuoted(s, i)
		case '\'':
			i = skipCharLiteral(s, i)
		case 'r':
			if j, ok := skipRawString(s, i); ok {
				i = j
			}
		}
		if c == sep && depth == 0 {
			// A separator inside a string literal was consumed by the skips above; this one is at top level.
			out = append(out, strings.TrimSpace(s[start:i]))
			start = i + 1
		}
	}
	if rest := strings.TrimSpace(s[start:]); rest != "" {
		out = append(out, rest)
	}
	return out
}

// skipDoubleQuoted returns the index of the closing quote after the opening one at i.
func skipDoubleQuoted(s string, i int) int {
	for j := i + 1; j < len(s); j++ {
		if s[j] == '\\' {
			j++
			continue
		}
		if s[j] == '"' {
			return j
		}
	}
	return len(s) - 1
}

// skipCharLiteral returns the index of the closing quote of a character literal starting at i.
func skipCharLiteral(s string, i int) int {
	// A lifetime (`'a`) has no closing quote: only treat it as a char literal when it closes within 4 bytes.
	for j := i + 1; j < len(s) && j <= i+3; j++ {
		if s[j] == '\\' {
			j++
			continue
		}
		if s[j] == '\'' {
			return j
		}
	}
	return i
}

// skipRawString handles r"..." and r#"..."# (and the byte/b forms), returning the closing index.
func skipRawString(s string, i int) (int, bool) {
	j := i
	if j < len(s) && (s[j] == 'b' || s[j] == 'c') {
		j++
	}
	if j >= len(s) || s[j] != 'r' {
		return i, false
	}
	j++
	hashes := 0
	for j < len(s) && s[j] == '#' {
		hashes++
		j++
	}
	if j >= len(s) || s[j] != '"' {
		return i, false
	}
	j++
	for j < len(s) {
		if s[j] == '"' {
			k := j + 1
			n := 0
			for k < len(s) && s[k] == '#' && n < hashes {
				n++
				k++
			}
			if n == hashes {
				return j + n, true
			}
		}
		j++
	}
	return len(s) - 1, true
}
