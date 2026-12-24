package analyze

import "unicode/utf8"

// pythonMainGuard finds the first Python `if __name__ == "__main__":` (or its reversed
// spelling, an `elif`, parenthesized operands, and a conjunction/disjunction whose leftmost
// operand is the guard) that is not inside a function body. It is the bounded Go counterpart of
// upstream's tree-sitter check in `whole_app.rs`: class bodies and module-level blocks such as
// `try` execute at import time and count, while a guard written inside `def` does not.
//
// The returned line is 1-based, and matched is the source slice upstream reports as evidence:
// from the `if`/`elif` keyword through the end of the condition, without the colon.
func pythonMainGuard(text string) (line int, matched string, ok bool) {
	pos := 0
	line = 1
	var defs []int
	for pos < len(text) {
		startLine := line
		start := pos
		// The physical line's indentation decides whether a `def` still encloses this statement.
		nl := indexByteFrom(text, pos, '\n')
		lineEnd := len(text)
		if nl >= 0 {
			lineEnd = nl
		}
		indent := pythonIndent(text[pos:lineEnd])
		tokens, next, nextLine := lexPythonStatement(text, pos, line)
		if len(tokens) == 0 {
			pos, line = next, nextLine
			continue
		}
		for len(defs) > 0 && defs[len(defs)-1] >= indent {
			defs = defs[:len(defs)-1]
		}
		insideDef := len(defs) > 0
		first := tokens[0].text
		if (first == "if" || first == "elif") && !insideDef {
			if colon := pythonConditionEnd(tokens); colon > 0 {
				condition := tokens[1:colon]
				if pythonMainCondition(condition) && len(condition) > 0 {
					return startLine, text[tokens[0].start:condition[len(condition)-1].end], true
				}
			}
		}
		if first == "def" || (first == "async" && len(tokens) > 1 && tokens[1].text == "def") {
			defs = append(defs, indent)
		}
		pos, line = next, nextLine
		if start == pos {
			break
		}
	}
	return 0, "", false
}

func indexByteFrom(text string, from int, want byte) int {
	for i := from; i < len(text); i++ {
		if text[i] == want {
			return i
		}
	}
	return -1
}

func pythonIndent(line string) int {
	n := 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case ' ':
			n++
		case '\t':
			n = (n/8 + 1) * 8
		case '\r':
			continue
		default:
			return n
		}
	}
	return n
}

// pyToken is one token of a Python statement. kind is i (identifier), s (string, raw spelling
// kept), or p (punctuation/operator).
type pyToken struct {
	kind       byte
	text       string
	start, end int
	line       int
}

// lexPythonStatement consumes one logical line starting at offset start. Parenthesized
// expressions, triple-quoted strings and backslash continuations keep it open across physical
// lines. Whitespace and comments are dropped; strings keep their raw spelling so the caller can
// tell b"__main__" or a triple-quoted string from the plain literal.
func lexPythonStatement(src string, start, startLine int) ([]pyToken, int, int) {
	var tokens []pyToken
	pos := start
	line := startLine
	depth := 0
	for pos < len(src) {
		c := src[pos]
		if c == '\r' {
			pos++
			continue
		}
		if c == '\n' {
			pos++
			line++
			if depth == 0 {
				return tokens, pos, line
			}
			continue
		}
		if c == ' ' || c == '\t' || c == '\f' || c == '\v' {
			pos++
			continue
		}
		if c == '#' {
			for pos < len(src) && src[pos] != '\n' {
				pos++
			}
			continue
		}
		if c == '\\' && (pos+1 >= len(src) || src[pos+1] == '\n' || (src[pos+1] == '\r' && pos+2 < len(src) && src[pos+2] == '\n')) {
			if pos+1 < len(src) && src[pos+1] == '\r' {
				pos += 3
			} else {
				pos += 2
			}
			line++
			continue
		}
		// A string with an optional prefix (r, u, b, f and their two-letter combinations).
		if end, ok := pythonStringEnd(src, pos); ok {
			tokens = append(tokens, pyToken{kind: 's', text: src[pos:end], start: pos, end: end, line: line})
			line += countNewlines(src[pos:end])
			pos = end
			continue
		}
		if isPythonIdentStart(c) {
			end := pos + 1
			for end < len(src) && isPythonIdentByte(src[end]) {
				end++
			}
			tokens = append(tokens, pyToken{kind: 'i', text: src[pos:end], start: pos, end: end, line: line})
			pos = end
			continue
		}
		if c >= '0' && c <= '9' {
			end := pos + 1
			for end < len(src) && (isPythonIdentByte(src[end]) || src[end] == '.') {
				end++
			}
			tokens = append(tokens, pyToken{kind: 'n', text: src[pos:end], start: pos, end: end, line: line})
			pos = end
			continue
		}
		switch c {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
		}
		end := pos + 1
		if end < len(src) && ((c == '=' || c == '!') && src[end] == '=' || (c == '<' || c == '>') && src[end] == '=') {
			end++
		}
		tokens = append(tokens, pyToken{kind: 'p', text: src[pos:end], start: pos, end: end, line: line})
		pos = end
	}
	return tokens, pos, line
}

func isPythonIdentStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= utf8.RuneSelf
}

func isPythonIdentByte(c byte) bool {
	return isPythonIdentStart(c) || c >= '0' && c <= '9'
}

// pythonStringEnd reports the end offset of a string literal starting at pos, if there is one.
// It understands the common prefixes, single/triple quotes and escapes; malformed input is
// consumed conservatively so its contents cannot become code tokens.
func pythonStringEnd(src string, pos int) (int, bool) {
	i := pos
	prefix := 0
	for i < len(src) && prefix < 2 {
		c := src[i]
		if c != 'r' && c != 'R' && c != 'u' && c != 'U' && c != 'b' && c != 'B' && c != 'f' && c != 'F' {
			break
		}
		i++
		prefix++
	}
	if i >= len(src) || src[i] != '"' && src[i] != '\'' {
		return 0, false
	}
	quote := src[i]
	delim := 1
	if i+2 < len(src) && src[i+1] == quote && src[i+2] == quote {
		delim = 3
	}
	i += delim
	for i < len(src) {
		c := src[i]
		if c == '\\' {
			i += 2
			continue
		}
		if c == quote {
			if delim == 1 {
				return i + 1, true
			}
			if i+2 < len(src) && src[i+1] == quote && src[i+2] == quote {
				return i + 3, true
			}
		}
		if c == '\n' && delim == 1 {
			return i, true
		}
		i++
	}
	return len(src), true
}

func countNewlines(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			n++
		}
	}
	return n
}

// pythonConditionEnd returns the index of the colon that closes an if/elif condition, or -1.
func pythonConditionEnd(tokens []pyToken) int {
	depth := 0
	for i := 1; i < len(tokens); i++ {
		switch tokens[i].text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			if depth > 0 {
				depth--
			}
		case ":":
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func pythonStripParens(tokens []pyToken) []pyToken {
	for len(tokens) >= 2 && tokens[0].text == "(" && tokens[len(tokens)-1].text == ")" {
		depth := 0
		closesAtEnd := true
		for i := 0; i < len(tokens); i++ {
			switch tokens[i].text {
			case "(", "[", "{":
				depth++
			case ")", "]", "}":
				depth--
			}
			if depth == 0 && i < len(tokens)-1 {
				closesAtEnd = false
				break
			}
		}
		if !closesAtEnd {
			break
		}
		tokens = tokens[1 : len(tokens)-1]
	}
	return tokens
}

// pythonMainCondition reports whether the condition's leftmost operand is exactly
// `__name__ == "__main__"` in either operand order. `and`/`or` recurse into the left operand
// only, as upstream's python_main_condition does, so a guard hidden on the right is not an
// entry point here.
func pythonMainCondition(tokens []pyToken) bool {
	tokens = pythonStripParens(tokens)
	if len(tokens) == 0 {
		return false
	}
	depth := 0
	for i := 0; i < len(tokens); i++ {
		switch tokens[i].text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		case "and", "or":
			if depth == 0 {
				return pythonMainCondition(tokens[:i])
			}
		}
	}
	left, rest, ok := pythonTakeOperand(tokens)
	if !ok || len(rest) == 0 || rest[0].text != "==" {
		return false
	}
	right, tail, ok := pythonTakeOperand(rest[1:])
	if !ok || len(tail) != 0 {
		return false
	}
	leftKind := pythonMainOperand(left)
	rightKind := pythonMainOperand(right)
	return leftKind == 'n' && rightKind == 'm' || leftKind == 'm' && rightKind == 'n'
}

// pythonTakeOperand splits one parenthesized or atomic operand off the front of tokens.
func pythonTakeOperand(tokens []pyToken) ([]pyToken, []pyToken, bool) {
	if len(tokens) == 0 {
		return nil, nil, false
	}
	if tokens[0].text != "(" {
		if tokens[0].kind != 'i' && tokens[0].kind != 's' {
			return nil, nil, false
		}
		return tokens[:1], tokens[1:], true
	}
	depth := 0
	for i := 0; i < len(tokens); i++ {
		switch tokens[i].text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		}
		if depth == 0 {
			return tokens[:i+1], tokens[i+1:], true
		}
	}
	return nil, nil, false
}

// pythonMainOperand classifies a parenthesized operand: 'n' for __name__, 'm' for the plain
// string literal "__main__", and 0 for everything else (bytes, f-strings, triple quotes,
// calls, arithmetic, nested comparisons).
func pythonMainOperand(tokens []pyToken) byte {
	tokens = pythonStripParens(tokens)
	if len(tokens) != 1 {
		return 0
	}
	token := tokens[0]
	if token.kind == 'i' && token.text == "__name__" {
		return 'n'
	}
	if token.kind == 's' && (token.text == `"__main__"` || token.text == `'__main__'`) {
		return 'm'
	}
	return 0
}
