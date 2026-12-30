package profile

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// nodeSpawnCall is one blocking child_process call in JavaScript or TypeScript source. Scopes
// are the lines of the enclosing functions, outermost first; owner is the function V8 names the
// wait after (the innermost named function, or the innermost function for a callback-only chain).
type nodeSpawnCall struct {
	scopes     []int
	owner      int
	line       int
	program    string
	hasProgram bool
}

// nodeFirstWord is the program in a shell command line: `sleep` in `sleep 0.2`. interpolated is
// true when the source goes on with a computed part after this prefix. Leading NAME=value words
// are the child's environment, not its program. It mirrors upstream's first_word, including the
// rule that a computed program (`${bin} run`, `git${x}`) is not named.
func nodeFirstWord(command string, interpolated bool) (string, bool) {
	rest := strings.TrimLeftFunc(command, unicode.IsSpace)
	for rest != "" {
		word := strings.Fields(rest)[0]
		name, _, assignment := strings.Cut(word, "=")
		validName := name != "" && strings.IndexFunc(name, func(r rune) bool {
			return !(r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'))
		}) < 0
		after := strings.TrimLeftFunc(rest[len(word):], unicode.IsSpace)
		if assignment && validName {
			if strings.ContainsAny(word, `"'`) {
				return "", false // TOKEN='a b' deploy: the shell owns where the value ends
			}
			rest = after
			continue
		}
		complete := !interpolated || len(rest) > len(word)
		plain := !strings.ContainsAny(word, "|`${")
		if strings.IndexFunc(word, unicode.IsControl) >= 0 {
			plain = false
		}
		if complete && plain {
			return word, true
		}
		return "", false
	}
	return "", false
}

// nodeWholeProgram is an executable passed as its own argv item (`execFileSync(file, args)`).
// Spaces stay part of the program; Markdown table separators and control characters do not.
func nodeWholeProgram(program string) (string, bool) {
	if strings.TrimSpace(program) == "" || strings.ContainsAny(program, "|`") ||
		strings.IndexFunc(program, unicode.IsControl) >= 0 {
		return "", false
	}
	return program, true
}

// nodeSpawnCallSite is spawn_site from upstream: the call's line, and the program when exactly
// one call or several that name the same program belong to the function. A call in a callback
// counts for the function around it, as the wait does.
func nodeSpawnCallSite(calls []nodeSpawnCall, name string, line int) (int, string, bool) {
	top := name == "(top level)"
	own := make([]nodeSpawnCall, 0, len(calls))
	for _, call := range calls {
		if (len(call.scopes) > 0 && call.scopes[len(call.scopes)-1] == line) ||
			call.owner == line || (top && len(call.scopes) == 0) {
			own = append(own, call)
		}
	}
	sites := own
	if len(sites) == 0 {
		for _, call := range calls {
			if nodeIntsContain(call.scopes, line) {
				sites = append(sites, call)
			}
		}
	}
	if len(sites) == 0 {
		return 0, "", false
	}
	first := sites[0]
	if len(sites) == 1 {
		return first.line, first.program, true
	}
	if !first.hasProgram {
		return 0, "", false
	}
	for _, site := range sites[1:] {
		if !site.hasProgram || site.program != first.program {
			return 0, "", false
		}
	}
	return first.line, first.program, true
}

func nodeIntsContain(values []int, want int) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// nodeSpawnCallsIn reads the blocking node:child_process calls in a repository JS/TS file.
// Absolute and parent paths are rejected for the same reason upstream rejects them: a profile
// frame outside the repository is not source this report owns.
func nodeSpawnCallsIn(root, file string) []nodeSpawnCall {
	if file == "" {
		return nil
	}
	clean := filepath.Clean(filepath.FromSlash(file))
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(root, clean))
	if err != nil {
		return nil
	}
	tokens := nodeJSTokens(string(raw))
	openClose := nodeJSTokenPairs(tokens)
	scopes := nodeJSScopes(tokens, openClose)
	calls := make([]nodeSpawnCall, 0)
	for i, token := range tokens {
		if token.kind != 'i' || !isNodeSpawn(token.text) || i+1 >= len(tokens) || tokens[i+1].text != "(" {
			continue
		}
		if i > 0 && (tokens[i-1].text == "function" || tokens[i-1].text == "new") {
			continue
		}
		open := i + 1
		close, ok := openClose[open]
		if !ok {
			continue
		}
		// A method declaration with the same name is not a call. A real call's closing paren is
		// followed by an operator, separator or another closing paren, not a block.
		if close+1 < len(tokens) && tokens[close+1].text == "{" {
			continue
		}
		program, hasProgram := nodeFirstSpawnArgument(tokens, open, close, token.text == "execSync")
		scopesAt, owner := nodeJSScopesAt(scopes, i)
		calls = append(calls, nodeSpawnCall{
			scopes: scopesAt, owner: owner, line: token.line,
			program: program, hasProgram: hasProgram,
		})
	}
	return calls
}

// nodeFirstSpawnArgument reads the first argument only when it is exactly a string or template
// literal. execSync takes a shell command line, so its first word is the program; the other two
// take an executable as the whole argument.
func nodeFirstSpawnArgument(tokens []nodeJSToken, open, close int, shell bool) (string, bool) {
	if open+1 >= close {
		return "", false
	}
	arg := tokens[open+1]
	if open+2 != close && tokens[open+2].text != "," {
		return "", false
	}
	switch arg.kind {
	case 's':
		if shell {
			return nodeFirstWord(arg.text, false)
		}
		return nodeWholeProgram(arg.text)
	case 't':
		if shell {
			return nodeFirstWord(arg.text, arg.interpolated)
		}
		if arg.interpolated {
			return "", false
		}
		return nodeWholeProgram(arg.text)
	}
	return "", false
}

// nodeJSToken is the small amount of JavaScript syntax the report needs. Templates keep only
// their first static part and whether an expression follows it; that is all command extraction
// and source spans need.
type nodeJSToken struct {
	kind         byte // i identifier, s string, t template, n number, p punctuation
	text         string
	line         int
	interpolated bool
}

type nodeJSLexer struct {
	src  string
	pos  int
	line int
	out  []nodeJSToken
}

func nodeJSTokens(src string) []nodeJSToken {
	lexer := &nodeJSLexer{src: src, line: 1}
	if strings.HasPrefix(src, "#!") {
		lexer.skipLineComment()
	}
	lexer.run()
	return lexer.out
}

func (l *nodeJSLexer) run() {
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		switch {
		case c == '\n':
			l.line++
			l.pos++
		case c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v':
			l.pos++
		case c == '/' && l.peek(1) == '/':
			l.skipLineComment()
		case c == '/' && l.peek(1) == '*':
			l.skipBlockComment()
		case c == '\'' || c == '"':
			l.scanString(c)
		case c == '`':
			l.scanTemplate()
		case nodeJSIdentStart(c):
			l.scanIdentifier()
		case c >= '0' && c <= '9':
			l.scanNumber()
		case c == '/' && nodeJSRegexAllowed(l.out):
			l.skipRegex()
		case c == '=' && l.peek(1) == '>':
			l.out = append(l.out, nodeJSToken{kind: 'p', text: "=>", line: l.line})
			l.pos += 2
		default:
			l.out = append(l.out, nodeJSToken{kind: 'p', text: string(c), line: l.line})
			l.pos++
		}
	}
}

func (l *nodeJSLexer) peek(offset int) byte {
	if l.pos+offset >= len(l.src) {
		return 0
	}
	return l.src[l.pos+offset]
}

func nodeJSIdentStart(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= utf8.RuneSelf
}

func nodeJSIdentPart(c byte) bool {
	return nodeJSIdentStart(c) || (c >= '0' && c <= '9')
}

func (l *nodeJSLexer) scanIdentifier() {
	start := l.pos
	for l.pos < len(l.src) && nodeJSIdentPart(l.src[l.pos]) {
		l.pos++
	}
	l.out = append(l.out, nodeJSToken{kind: 'i', text: l.src[start:l.pos], line: l.line})
}

func (l *nodeJSLexer) scanNumber() {
	start := l.pos
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			c == '.' || c == '_' {
			l.pos++
			continue
		}
		break
	}
	l.out = append(l.out, nodeJSToken{kind: 'n', text: l.src[start:l.pos], line: l.line})
}

func (l *nodeJSLexer) skipLineComment() {
	for l.pos < len(l.src) && l.src[l.pos] != '\n' {
		l.pos++
	}
}

func (l *nodeJSLexer) skipBlockComment() {
	l.pos += 2
	for l.pos < len(l.src) {
		if l.src[l.pos] == '\n' {
			l.line++
			l.pos++
			continue
		}
		if l.src[l.pos] == '*' && l.peek(1) == '/' {
			l.pos += 2
			return
		}
		l.pos++
	}
}

func (l *nodeJSLexer) scanString(quote byte) {
	line := l.line
	l.pos++
	var raw strings.Builder
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		if c == '\\' {
			raw.WriteByte(c)
			l.pos++
			if l.pos < len(l.src) {
				next := l.src[l.pos]
				raw.WriteByte(next)
				if next == '\n' {
					l.line++
				}
				l.pos++
			}
			continue
		}
		if c == quote {
			l.pos++
			break
		}
		if c == '\n' {
			l.line++
		}
		raw.WriteByte(c)
		l.pos++
	}
	l.out = append(l.out, nodeJSToken{kind: 's', text: nodeJSDecodeString(raw.String()), line: line})
}

func (l *nodeJSLexer) scanTemplate() {
	line := l.line
	l.pos++
	var prefix strings.Builder
	interpolated := false
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		if c == '\\' {
			if !interpolated {
				prefix.WriteByte(c)
			}
			l.pos++
			if l.pos < len(l.src) {
				if !interpolated {
					prefix.WriteByte(l.src[l.pos])
				}
				if l.src[l.pos] == '\n' {
					l.line++
				}
				l.pos++
			}
			continue
		}
		if c == '`' {
			l.pos++
			break
		}
		if c == '$' && l.peek(1) == '{' {
			interpolated = true
			l.pos += 2
			l.skipTemplateExpression()
			continue
		}
		if !interpolated {
			prefix.WriteByte(c)
		}
		if c == '\n' {
			l.line++
		}
		l.pos++
	}
	l.out = append(l.out, nodeJSToken{
		kind: 't', text: nodeJSDecodeString(prefix.String()), line: line, interpolated: interpolated,
	})
}

// skipTemplateExpression advances past a ${...} expression, including strings, comments and
// nested template literals that may contain braces.
func (l *nodeJSLexer) skipTemplateExpression() {
	depth := 1
	for l.pos < len(l.src) && depth > 0 {
		c := l.src[l.pos]
		switch {
		case c == '\n':
			l.line++
			l.pos++
		case c == '\'' || c == '"':
			l.skipRawString(c)
		case c == '`':
			l.skipRawTemplate()
		case c == '/' && l.peek(1) == '/':
			l.skipLineComment()
		case c == '/' && l.peek(1) == '*':
			l.skipBlockComment()
		case c == '{':
			depth++
			l.pos++
		case c == '}':
			depth--
			l.pos++
		default:
			l.pos++
		}
	}
}

func (l *nodeJSLexer) skipRawString(quote byte) {
	l.pos++
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		if c == '\\' {
			l.pos += 2
			continue
		}
		if c == quote {
			l.pos++
			return
		}
		if c == '\n' {
			l.line++
		}
		l.pos++
	}
}

func (l *nodeJSLexer) skipRawTemplate() {
	l.pos++
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		if c == '\\' {
			l.pos += 2
			continue
		}
		if c == '`' {
			l.pos++
			return
		}
		if c == '$' && l.peek(1) == '{' {
			l.pos += 2
			l.skipTemplateExpression()
			continue
		}
		if c == '\n' {
			l.line++
		}
		l.pos++
	}
}

func nodeJSRegexAllowed(tokens []nodeJSToken) bool {
	if len(tokens) == 0 {
		return true
	}
	last := tokens[len(tokens)-1]
	if last.kind == 'p' {
		switch last.text {
		case ")", "]", "}":
			return false
		}
		return true
	}
	if last.kind == 'i' {
		switch last.text {
		case "return", "throw", "case", "delete", "void", "typeof", "new", "in", "of", "else", "do", "yield", "await":
			return true
		}
	}
	return false
}

func (l *nodeJSLexer) skipRegex() {
	l.pos++
	inClass := false
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		if c == '\\' {
			l.pos += 2
			continue
		}
		if c == '\n' {
			l.line++
			l.pos++
			return
		}
		if c == '[' {
			inClass = true
		} else if c == ']' {
			inClass = false
		} else if c == '/' && !inClass {
			l.pos++
			for l.pos < len(l.src) && nodeJSIdentPart(l.src[l.pos]) {
				l.pos++
			}
			return
		}
		l.pos++
	}
}

// nodeJSDecodeString decodes the JavaScript string escapes a literal program can contain.
func nodeJSDecodeString(raw string) string {
	var out strings.Builder
	for i := 0; i < len(raw); {
		if raw[i] != '\\' || i+1 >= len(raw) {
			out.WriteByte(raw[i])
			i++
			continue
		}
		i++
		c := raw[i]
		i++
		switch c {
		case 'n':
			out.WriteByte('\n')
		case 'r':
			out.WriteByte('\r')
		case 't':
			out.WriteByte('\t')
		case 'b':
			out.WriteByte('\b')
		case 'f':
			out.WriteByte('\f')
		case 'v':
			out.WriteByte('\v')
		case '0':
			out.WriteByte(0)
		case '\n':
			// A backslash-newline is a line continuation.
		case '\r':
			if i < len(raw) && raw[i] == '\n' {
				i++
			}
		case 'x':
			if i+2 <= len(raw) {
				if value, ok := nodeHex(raw[i : i+2]); ok {
					out.WriteByte(byte(value))
					i += 2
					continue
				}
			}
			out.WriteByte('x')
		case 'u':
			if i < len(raw) && raw[i] == '{' {
				end := strings.IndexByte(raw[i+1:], '}')
				if end >= 0 {
					if value, ok := nodeHex(raw[i+1 : i+1+end]); ok && value <= utf8.MaxRune {
						out.WriteRune(rune(value))
						i += end + 2
						continue
					}
				}
			} else if i+4 <= len(raw) {
				if value, ok := nodeHex(raw[i : i+4]); ok {
					out.WriteRune(rune(value))
					i += 4
					continue
				}
			}
			out.WriteByte('u')
		default:
			out.WriteByte(c)
		}
	}
	return out.String()
}

func nodeHex(text string) (int, bool) {
	if text == "" {
		return 0, false
	}
	value := 0
	for i := 0; i < len(text); i++ {
		c := text[i]
		var digit int
		switch {
		case c >= '0' && c <= '9':
			digit = int(c - '0')
		case c >= 'a' && c <= 'f':
			digit = int(c-'a') + 10
		case c >= 'A' && c <= 'F':
			digit = int(c-'A') + 10
		default:
			return 0, false
		}
		value = value*16 + digit
	}
	return value, true
}

// nodeJSTokenPairs records matching parentheses, brackets and braces. Malformed source simply
// leaves the unmatched token out; command extraction then treats the call as having no site.
func nodeJSTokenPairs(tokens []nodeJSToken) map[int]int {
	pairs := map[int]int{}
	stack := make([]int, 0)
	for i, token := range tokens {
		if token.kind != 'p' {
			continue
		}
		switch token.text {
		case "(", "[", "{":
			stack = append(stack, i)
		case ")", "]", "}":
			if len(stack) == 0 {
				continue
			}
			open := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			pairs[open] = i
		}
	}
	return pairs
}

// nodeJSScope is one runtime function body. startTok/endTok bound the tokens V8 attributes to
// it; named is false for a function or arrow passed straight as a call argument.
type nodeJSScope struct {
	line     int
	startTok int
	endTok   int
	named    bool
}

func nodeJSScopes(tokens []nodeJSToken, openClose map[int]int) []nodeJSScope {
	closeOpen := make(map[int]int, len(openClose))
	for open, close := range openClose {
		closeOpen[close] = open
	}
	scopes := make([]nodeJSScope, 0)
	for i, token := range tokens {
		switch {
		case token.kind == 'i' && token.text == "function":
			if i > 0 && tokens[i-1].text == "." {
				continue
			}
			j := i + 1
			if j < len(tokens) && tokens[j].text == "*" {
				j++
			}
			hasName := false
			if j < len(tokens) && tokens[j].kind == 'i' {
				hasName = true
				j++
			}
			// Skip a TypeScript generic parameter list before the parameter list.
			for j < len(tokens) && tokens[j].text != "(" {
				if tokens[j].text == "{" || tokens[j].text == ";" || tokens[j].text == "=>" {
					break
				}
				j++
			}
			if j >= len(tokens) || tokens[j].text != "(" {
				continue
			}
			close, ok := openClose[j]
			if !ok {
				continue
			}
			body := nodeJSFunctionBody(tokens, close, openClose)
			if body < 0 {
				continue
			}
			end, ok := openClose[body]
			if !ok {
				continue
			}
			scopes = append(scopes, nodeJSScope{
				line: token.line, startTok: i, endTok: end,
				named: hasName || !nodeJSIsCallback(tokens, i),
			})
		case token.text == "=>":
			start := nodeJSArrowStart(tokens, i, closeOpen)
			if start < 0 {
				continue
			}
			end := nodeJSArrowEnd(tokens, i, openClose)
			if end < i {
				continue
			}
			scopes = append(scopes, nodeJSScope{
				line: tokens[start].line, startTok: start, endTok: end,
				named: !nodeJSIsCallback(tokens, start),
			})
		case token.kind == 'i' && nodeJSMethodStart(tokens, i, openClose):
			body := nodeJSFunctionBody(tokens, openClose[i+1], openClose)
			if body < 0 {
				continue
			}
			end, ok := openClose[body]
			if !ok {
				continue
			}
			scopes = append(scopes, nodeJSScope{
				line: token.line, startTok: i, endTok: end, named: true,
			})
		}
	}
	sort.Slice(scopes, func(i, j int) bool {
		if scopes[i].startTok != scopes[j].startTok {
			return scopes[i].startTok < scopes[j].startTok
		}
		if scopes[i].endTok != scopes[j].endTok {
			return scopes[i].endTok > scopes[j].endTok
		}
		return scopes[i].line < scopes[j].line
	})
	return scopes
}

func nodeJSMethodStart(tokens []nodeJSToken, i int, openClose map[int]int) bool {
	if i+1 >= len(tokens) || tokens[i+1].text != "(" {
		return false
	}
	switch tokens[i].text {
	case "if", "for", "while", "switch", "catch", "with", "function", "return":
		return false
	}
	if i > 0 {
		switch tokens[i-1].text {
		case "function", ".", "new", "=>":
			return false
		}
	}
	close, ok := openClose[i+1]
	if !ok {
		return false
	}
	// `if (x) {}` and the other control forms are excluded above. A normal call followed by a
	// block is not valid JavaScript; a method or accessor declaration is.
	return close+1 < len(tokens) && (tokens[close+1].text == ":" || tokens[close+1].text == "{")
}

// nodeJSFunctionBody finds the body `{` after a parameter list, allowing a TypeScript return
// annotation. An object return type is skipped when its closing brace is followed by the body.
func nodeJSFunctionBody(tokens []nodeJSToken, closeParen int, openClose map[int]int) int {
	j := closeParen + 1
	if j >= len(tokens) {
		return -1
	}
	if tokens[j].text == "{" {
		return j
	}
	if tokens[j].text != ":" {
		return -1
	}
	for j++; j < len(tokens); j++ {
		if tokens[j].text == ";" || tokens[j].text == "=>" || tokens[j].text == "}" {
			return -1
		}
		if tokens[j].text != "{" {
			continue
		}
		close, ok := openClose[j]
		if !ok {
			return -1
		}
		if close+1 < len(tokens) && tokens[close+1].text == "{" {
			return close + 1
		}
		return j
	}
	return -1
}

func nodeJSArrowStart(tokens []nodeJSToken, arrow int, closeOpen map[int]int) int {
	if arrow == 0 {
		return -1
	}
	prev := arrow - 1
	if tokens[prev].text == ")" {
		if open, ok := closeOpen[prev]; ok {
			return open
		}
		return -1
	}
	if tokens[prev].kind == 'i' && nodeJSSingleParam(tokens, prev) {
		return prev
	}
	// A TypeScript return annotation can sit between the parameter list and `=>`.
	for j := prev; j >= 0 && j > prev-32; j-- {
		switch tokens[j].text {
		case ")":
			if open, ok := closeOpen[j]; ok {
				return open
			}
			return -1
		case "=", ";", "{", "}", ",":
			return -1
		}
	}
	return -1
}

func nodeJSSingleParam(tokens []nodeJSToken, i int) bool {
	if i == 0 {
		return true
	}
	switch tokens[i-1].text {
	case "(", "[", "{", ",", ";", "=", ":", "?", "=>", "return", "case", "throw", "yield", "await", "...":
		return true
	}
	return false
}

// nodeJSArrowEnd returns the last token in an arrow's concise expression or braced body.
func nodeJSArrowEnd(tokens []nodeJSToken, arrow int, openClose map[int]int) int {
	j := arrow + 1
	if j >= len(tokens) {
		return arrow
	}
	if tokens[j].text == "{" {
		if close, ok := openClose[j]; ok {
			return close
		}
		return arrow
	}
	parens, brackets, braces := 0, 0, 0
	for k := j; k < len(tokens); k++ {
		switch tokens[k].text {
		case "(":
			parens++
		case ")":
			if parens == 0 && brackets == 0 && braces == 0 {
				return k - 1
			}
			parens--
		case "[":
			brackets++
		case "]":
			if brackets == 0 && parens == 0 && braces == 0 {
				return k - 1
			}
			brackets--
		case "{":
			braces++
		case "}":
			if braces == 0 && parens == 0 && brackets == 0 {
				return k - 1
			}
			braces--
		case ",", ";", "=":
			if parens == 0 && brackets == 0 && braces == 0 {
				return k - 1
			}
		}
	}
	return len(tokens) - 1
}

func nodeJSIsCallback(tokens []nodeJSToken, start int) bool {
	before := start - 1
	if before >= 0 && tokens[before].text == "async" {
		before--
	}
	if before < 0 || (tokens[before].text != "(" && tokens[before].text != ",") {
		return false
	}
	open := nodeJSEnclosingOpenParen(tokens, before)
	if open < 1 {
		return false
	}
	callee := nodeJSCalleeBeforeParen(tokens, open)
	if callee.kind == 'i' {
		switch callee.text {
		case "if", "for", "while", "switch", "catch", "with":
			return false
		}
		return true
	}
	return callee.text == ")" || callee.text == "]"
}

// nodeJSCalleeBeforeParen skips a TypeScript generic argument list and optional-call punctuation
// (`fn<T>(callback)`, `fn?.(callback)`) to find what owns the argument list.
func nodeJSCalleeBeforeParen(tokens []nodeJSToken, open int) nodeJSToken {
	k := open - 1
	if k >= 0 && tokens[k].text == ">" {
		depth := 0
		for j := k; j >= 0; j-- {
			switch tokens[j].text {
			case ">":
				depth++
			case "<":
				depth--
				if depth == 0 {
					k = j - 1
					j = -1
				}
			case ";", "=", "(", ")", "{", "}":
				j = -1
			}
		}
	}
	if k >= 1 && tokens[k].text == "." && tokens[k-1].text == "?" {
		k -= 2
	}
	if k < 0 {
		return nodeJSToken{}
	}
	return tokens[k]
}

func nodeJSEnclosingOpenParen(tokens []nodeJSToken, at int) int {
	if at >= 0 && at < len(tokens) && tokens[at].text == "(" {
		return at
	}
	depth := 0
	for i := at - 1; i >= 0; i-- {
		switch tokens[i].text {
		case ")":
			depth++
		case "(":
			if depth == 0 {
				return i
			}
			depth--
		}
	}
	return -1
}

func nodeJSScopesAt(scopes []nodeJSScope, token int) ([]int, int) {
	var lines []int
	owner := 0
	for _, scope := range scopes {
		if token < scope.startTok || token > scope.endTok {
			continue
		}
		lines = append(lines, scope.line)
		if scope.named {
			owner = scope.line
		}
	}
	if owner == 0 && len(lines) > 0 {
		owner = lines[len(lines)-1]
	}
	return lines, owner
}
