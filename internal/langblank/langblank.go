// Package langblank ports the language blanker from rust-anything's src/lang/effects.rs.
//
// Blank replaces comments and the literal text of strings with spaces while keeping every byte
// offset and line break, so a regular expression can search executable code and still slice the
// original line for the matched spelling. The same blanker keeps the language checks in gate from
// treating a routine named in a comment or a string as a real call.
package langblank

import (
	"bytes"
	"strings"
)

// Lang is one source language the recorder and gate understand.
type Lang int

const (
	TS Lang = iota
	Python
	C
	Go
	Ruby
	Java
	Kotlin
	Php
	Csharp
	Powershell
	Swift
)

// FromName reads the lowercase names upstream writes into a manifest and the names the CLI uses.
func FromName(name string) (Lang, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "ts", "typescript", "javascript", "js", "tsx", "jsx", "mjs", "cjs":
		return TS, true
	case "python", "py":
		return Python, true
	case "c", "cpp", "c++", "cxx", "cc":
		return C, true
	case "go":
		return Go, true
	case "ruby", "rb":
		return Ruby, true
	case "java":
		return Java, true
	case "kotlin", "kt", "kts":
		return Kotlin, true
	case "php":
		return Php, true
	case "csharp", "c#", "cs":
		return Csharp, true
	case "powershell", "pwsh", "ps1":
		return Powershell, true
	case "swift":
		return Swift, true
	}
	return TS, false
}

// FromPath infers the language from a source file's extension.
func FromPath(path string) (Lang, bool) {
	lower := strings.ToLower(path)
	for _, ext := range []struct {
		suffix string
		lang   Lang
	}{
		{".ts", TS}, {".tsx", TS}, {".js", TS}, {".jsx", TS}, {".mjs", TS}, {".cjs", TS},
		{".vue", TS}, {".svelte", TS}, {".astro", TS},
		{".py", Python},
		{".c", C}, {".h", C}, {".cc", C}, {".cpp", C}, {".cxx", C}, {".hpp", C}, {".hh", C}, {".hxx", C},
		{".go", Go},
		{".rb", Ruby},
		{".java", Java},
		{".kt", Kotlin}, {".kts", Kotlin},
		{".php", Php},
		{".cs", Csharp},
		{".ps1", Powershell}, {".psm1", Powershell}, {".psd1", Powershell},
		{".swift", Swift},
	} {
		if strings.HasSuffix(lower, ext.suffix) {
			return ext.lang, true
		}
	}
	return TS, false
}

// Blank returns code with comments and string contents replaced by spaces. Length and line breaks
// are preserved; a byte outside ASCII becomes '?' so the result stays the same size.
func Blank(lang Lang, code string) string {
	b := []byte(code)
	out := append([]byte(nil), b...)
	hash := lang == Python || lang == Ruby || lang == Php || lang == Powershell
	slash := !(lang == Python || lang == Ruby || lang == Powershell)
	blankRange := func(from, to int) {
		if from < 0 {
			from = 0
		}
		if to > len(out) {
			to = len(out)
		}
		for k := from; k < to; k++ {
			if out[k] == '\n' {
				continue
			}
			if out[k] < 0x80 {
				out[k] = ' '
			} else {
				out[k] = '?'
			}
		}
	}
	lineEnd := func(from int) int {
		if nl := bytes.IndexByte(b[from:], '\n'); nl >= 0 {
			return from + nl
		}
		return len(b)
	}
	for i := 0; i < len(b); {
		c := b[i]
		rest := b[i:]
		switch {
		case slash && bytes.HasPrefix(rest, []byte("//")):
			end := lineEnd(i)
			blankRange(i, end)
			i = end
		case slash && bytes.HasPrefix(rest, []byte("/*")):
			nests := lang == Kotlin || lang == Swift
			end := blockCommentEnd(nests, b, i)
			if end < 0 {
				end = len(b)
			}
			blankRange(i, end)
			i = end
		case lang == TS && c == '/' && regexCanStart(out[:i]):
			if end, ok := regexEnd(b, i); ok {
				blankRange(i+1, end-1)
				i = end
			} else {
				i++
			}
		case lang == Powershell && bytes.HasPrefix(rest, []byte("<#")):
			end := len(b)
			if close := bytes.Index(b[i+2:], []byte("#>")); close >= 0 {
				end = i + 2 + close + 2
			}
			blankRange(i, end)
			i = end
		case lang == Ruby && (i == 0 || b[i-1] == '\n') && rubyBlockMarker(string(b[i:]), "=begin"):
			end := i
			for _, line := range linesInclusive(string(b[i:])) {
				pastOpen := end > i
				end += len(line)
				if pastOpen && rubyBlockMarker(line, "=end") {
					break
				}
			}
			blankRange(i, end)
			i = end
		case lang == Ruby && c == '%' && (i == 0 || !isWordByte(b[i-1])):
			from, to, end, interpolates, ok := rubyPercentLiteral(b, i)
			if !ok {
				i++
				continue
			}
			if interpolates {
				position := from
				for k := from; k < to; k++ {
					if close := interpolationEnd(Ruby, '"', b, i, k); close > 0 && close <= to {
						blankRange(position, k)
						position = close
						k = close - 1
					}
				}
				blankRange(position, to)
			} else {
				blankRange(from, to)
			}
			i = end
		case lang == Ruby && c == '/' && regexCanStart(out[:i]):
			if end, ok := regexEnd(b, i); ok {
				blankRange(i+1, end-1)
				i = end
			} else {
				i++
			}
		case hash && c == '#' && !(lang == Php && bytes.HasPrefix(rest, []byte("#["))):
			end := lineEnd(i)
			blankRange(i, end)
			i = end
		case lang == Powershell && c == '`':
			i = min(i+2, len(b))
		case c == '"' || c == '\'' || c == '`' ||
			(lang == Powershell && c == '@' && len(rest) > 2 && (rest[1] == '"' || rest[1] == '\'') &&
				firstNonBlank(rest[2:]) == '\n') ||
			swiftRawHashes(lang, rest) > 0:
			powershellHere := c == '@'
			hashes := swiftRawHashes(lang, rest)
			open := i + boolInt(powershellHere) + hashes
			quote := b[open]
			csharpVerbatim := lang == Csharp && quote == '"' &&
				(open >= 1 && b[open-1] == '@' || open >= 2 && b[open-2] == '@' && b[open-1] == '$')
			goRaw := lang == Go && quote == '`'
			triple := []byte{quote, quote, quote}
			long := bytes.HasPrefix(b[open:], triple) && quote != '`' && !csharpVerbatim
			quoteLen := 1
			if long {
				quoteLen = 3
			}
			j := open + quoteLen
			type span struct{ from, to int }
			var kept []span
			for j < len(b) {
				if powershellHere && j > 0 && b[j-1] == '\n' && bytes.HasPrefix(b[j:], []byte{quote, '@'}) {
					break
				}
				if lang == Powershell && quote == '"' && b[j] == '`' {
					j += 2
					continue
				}
				if end := interpolationEnd(lang, quote, b, open, j); end > 0 {
					kept = append(kept, span{j, end})
					j = end
					continue
				}
				if powershellHere {
					j++
					continue
				}
				if csharpVerbatim && b[j] == '"' && j+1 < len(b) && b[j+1] == '"' {
					j += 2
					continue
				}
				if long {
					if bytes.HasPrefix(b[j:], triple) && hashesAt(b, j+3, hashes) {
						break
					}
				} else if (b[j] == '\n' || b[j] == '\r' && lang == Java) && quote != '`' && !csharpVerbatim {
					break
				} else if b[j] == quote && hashesAt(b, j+1, hashes) {
					break
				}
				if b[j] == '\\' && lang != Powershell && !goRaw && !csharpVerbatim && hashesAt(b, j+1, hashes) {
					j += 1 + hashes
				}
				j++
			}
			end := min(j, len(b))
			from := open + quoteLen
			for _, keep := range kept {
				blankRange(from, keep.from)
				from = keep.to
			}
			blankRange(from, end)
			closeLen := quoteLen + hashes
			if powershellHere {
				closeLen = 2 + hashes
			}
			i = min(end+closeLen, len(b))
		default:
			i++
		}
	}
	return string(out)
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func hashesAt(b []byte, at, hashes int) bool {
	if at+hashes > len(b) {
		return false
	}
	for _, h := range b[at : at+hashes] {
		if h != '#' {
			return false
		}
	}
	return true
}

func firstNonBlank(b []byte) byte {
	for _, c := range b {
		if c != ' ' && c != '\t' && c != '\r' {
			return c
		}
	}
	return 0
}

func swiftRawHashes(lang Lang, rest []byte) int {
	if lang != Swift {
		return 0
	}
	h := 0
	for h < len(rest) && rest[h] == '#' {
		h++
	}
	if h < len(rest) && rest[h] == '"' {
		return h
	}
	return 0
}

func rubyBlockMarker(raw, marker string) bool {
	if !strings.HasPrefix(raw, marker) {
		return false
	}
	rest := raw[len(marker):]
	if rest == "" {
		return true
	}
	r := []rune(rest)[0]
	return strings.TrimSpace(string(r)) == "" || r == '\n' || r == '\r' || r == '\t'
}

func linesInclusive(s string) []string {
	var out []string
	for len(s) > 0 {
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			out = append(out, s[:i+1])
			s = s[i+1:]
			continue
		}
		out = append(out, s)
		break
	}
	return out
}

func blockCommentEnd(nests bool, b []byte, from int) int {
	level := 1
	k := from + 2
	for level > 0 {
		if k+2 > len(b) {
			return -1
		}
		if b[k] == '*' && b[k+1] == '/' {
			level--
			k += 2
		} else if nests && b[k] == '/' && b[k+1] == '*' {
			level++
			k += 2
		} else {
			k++
		}
	}
	return k
}

// regexCanStart reports whether a slash after before opens a JavaScript regular expression literal
// rather than a division.
func regexCanStart(before []byte) bool {
	text := strings.TrimRight(string(before), " \t\r\n\v\f")
	if text == "" {
		return true
	}
	last := text[len(text)-1]
	if isWordByte(last) {
		start := len(text)
		for start > 0 && isWordByte(text[start-1]) {
			start--
		}
		switch text[start:] {
		case "return", "typeof", "instanceof", "in", "of", "new", "delete", "void", "throw", "case", "do", "else", "yield", "await":
			return true
		}
		return false
	}
	if strings.HasSuffix(text, "++") || strings.HasSuffix(text, "--") {
		return false
	}
	if last == '!' && len(text) > 1 && (isWordByte(text[len(text)-2]) || text[len(text)-2] == ')' || text[len(text)-2] == ']') {
		return false
	}
	return strings.IndexByte("(,=:[!&|?{};+-*%<>~^", last) >= 0
}

func isWordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '$'
}

func isAlphaByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isAlphaNumByte(c byte) bool {
	return isAlphaByte(c) || c >= '0' && c <= '9'
}

// regexEnd returns the byte after a regular expression literal opened at open, when its line
// finishes it.
func regexEnd(b []byte, open int) (int, bool) {
	class := false
	for j := open + 1; j < len(b); j++ {
		switch b[j] {
		case '\n':
			return 0, false
		case '\\':
			j++
		case '[':
			class = true
		case ']':
			class = false
		case '/':
			if !class {
				return j + 1, true
			}
		}
	}
	return 0, false
}

// interpolationEnd returns the byte after the closing bracket of an interpolation that starts at
// at inside the string literal opened at open. It returns 0 when the language has no interpolation
// there or the interpolation never closes.
func interpolationEnd(lang Lang, quote byte, b []byte, open, at int) int {
	rest := b[at:]
	before := func(n int) byte {
		if open >= n {
			return b[open-n]
		}
		return 0
	}
	var codeFrom int
	var close byte
	switch {
	case lang == Kotlin && quote == '"' && bytes.HasPrefix(rest, []byte("${")):
		codeFrom, close = at+2, '}'
	case lang == TS && quote == '`' && bytes.HasPrefix(rest, []byte("${")):
		codeFrom, close = at+2, '}'
	case lang == Ruby && quote != '\'' && bytes.HasPrefix(rest, []byte("#{")):
		codeFrom, close = at+2, '}'
	case (lang == Python || lang == Csharp) && (quote == '"' || quote == '\''):
		formatted := false
		if lang == Python {
			k := open
			for k > 0 && isAlphaByte(b[k-1]) && open-k < 3 {
				k--
			}
			for _, x := range b[k:open] {
				if x == 'f' || x == 'F' {
					formatted = true
				}
			}
		} else {
			formatted = before(1) == '$' ||
				before(1) == '@' && before(2) == '$' ||
				before(1) == '$' && before(2) == '@'
		}
		if formatted && bytes.HasPrefix(rest, []byte("{")) && !bytes.HasPrefix(rest, []byte("{{")) {
			codeFrom, close = at+1, '}'
		} else {
			return 0
		}
	case lang == Php && quote == '"' && (bytes.HasPrefix(rest, []byte("{$")) || bytes.HasPrefix(rest, []byte("${"))):
		codeFrom, close = at+1, '}'
	case lang == Swift && quote == '"':
		hashes := 0
		for k := open - 1; k >= 0 && b[k] == '#'; k-- {
			hashes++
		}
		if len(rest) > 0 && rest[0] == '\\' && hashesAt(rest, 1, hashes) &&
			len(rest) > 1+hashes && rest[1+hashes] == '(' {
			codeFrom, close = at+2+hashes, ')'
		} else {
			return 0
		}
	case lang == Powershell && quote == '"' && bytes.HasPrefix(rest, []byte("$(")):
		codeFrom, close = at+2, ')'
	case lang == Powershell && quote == '"' && len(rest) > 1 && rest[0] == '$' &&
		(isAlphaByte(rest[1]) || rest[1] == '_') && (at == 0 || b[at-1] != '`'):
		name := 0
		for _, c := range rest[1:] {
			if !(isAlphaNumByte(c) || c == '_' || c == ':') {
				break
			}
			name++
		}
		return at + 1 + name
	default:
		return 0
	}
	openBracket := byte('{')
	if close == ')' {
		openBracket = '('
	}
	slashComments := lang == Kotlin || lang == TS || lang == Csharp || lang == Php || lang == Swift
	depth := 1
	k := codeFrom
	for k < len(b) {
		if slashComments && b[k] == '/' && k+1 < len(b) && b[k+1] == '*' {
			end := blockCommentEnd(lang == Kotlin || lang == Swift, b, k)
			if end < 0 {
				return 0
			}
			k = end
			continue
		}
		if slashComments && b[k] == '/' && k+1 < len(b) && b[k+1] == '/' {
			if nl := bytes.IndexByte(b[k:], '\n'); nl >= 0 {
				k += nl
			} else {
				k = len(b)
			}
			continue
		}
		if (b[k] == '"' || b[k] == '\'') && (b[k] != quote || depth > 0) {
			q := b[k]
			k++
			for k < len(b) && b[k] != q && b[k] != '\n' {
				if b[k] == '\\' {
					k++
				}
				k++
			}
		} else if b[k] == openBracket {
			depth++
		} else if b[k] == close {
			depth--
			if depth == 0 {
				return k + 1
			}
		} else if b[k] == '\n' && quote != '`' && quote != '"' {
			return 0
		}
		k++
	}
	return 0
}

// rubyPercentLiteral recognizes Ruby's %q{...}, %Q{...} and bare %{...} forms at at. It returns
// the content range to blank, the byte after the literal, and whether interpolation runs there.
// A percent sign after a value is the modulo operator, not a literal, so the caller checks the
// byte before it.
func rubyPercentLiteral(b []byte, at int) (from, to, end int, interpolates, ok bool) {
	if at >= len(b) || b[at] != '%' {
		return 0, 0, 0, false, false
	}
	j := at + 1
	kind := byte('%')
	if j < len(b) && strings.IndexByte("qQwWiIrxs", b[j]) >= 0 {
		kind = b[j]
		j++
	}
	if j >= len(b) {
		return 0, 0, 0, false, false
	}
	open := b[j]
	if isWordByte(open) || open == ' ' || open == '\t' || open == '\n' || open == '\r' {
		return 0, 0, 0, false, false
	}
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
	depth := 1
	k := j + 1
	for k < len(b) {
		if b[k] == '\\' {
			k += 2
			continue
		}
		if open != close && b[k] == open {
			depth++
			k++
			continue
		}
		if b[k] == close {
			depth--
			if depth == 0 {
				return j + 1, k, k + 1, kind != 'q' && kind != 'w' && kind != 'i' && kind != 's', true
			}
		}
		k++
	}
	return j + 1, len(b), len(b), kind != 'q' && kind != 'w' && kind != 'i' && kind != 's', true
}
