package profile

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

// profileSpawnCall is a source call that starts a child process and waits for it.
type profileSpawnCall struct {
	// scopes holds the first lines of the functions/classes around the call, innermost last.
	scopes  []int
	owner   *int
	line    int
	program *string
}

// profileSpawnSite matches a measured function to the source call that began its child. A
// function with one call site gets that call's line and literal program; two sites running the
// same literal program still share one command, otherwise the function's own line is shown
// without guessing a command.
func profileSpawnSite(calls []profileSpawnCall, name string, line int) (int, *string, bool) {
	top := isProfileTopLevel(name, line)
	var own []profileSpawnCall
	for _, c := range calls {
		last := 0
		has := len(c.scopes) > 0
		if has {
			last = c.scopes[len(c.scopes)-1]
		}
		if (has && last == line) || (c.owner != nil && *c.owner == line) || (top && len(c.scopes) == 0) {
			own = append(own, c)
		}
	}
	sites := own
	if len(sites) == 0 {
		for _, c := range calls {
			for _, s := range c.scopes {
				if s == line {
					sites = append(sites, c)
					break
				}
			}
		}
	}
	if len(sites) == 0 {
		return 0, nil, false
	}
	first := sites[0]
	same := true
	for _, s := range sites {
		if s.program == nil || first.program == nil || *s.program != *first.program {
			same = false
			break
		}
	}
	if len(sites) != 1 && !same {
		return 0, nil, false
	}
	return first.line, first.program, true
}

// pythonSpawnSites reads the source file under root, refusing paths outside the repository.
func pythonSpawnSites(root, file string) []profileSpawnCall {
	clean := filepath.Clean(filepath.FromSlash(file))
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(root, clean))
	if err != nil {
		return nil
	}
	return pythonSpawnCalls(string(raw))
}

type pyTokenKind uint8

const (
	pyTokIdent pyTokenKind = iota
	pyTokString
	pyTokNumber
	pyTokPunct
	pyTokNewline
)

type pyToken struct {
	kind         pyTokenKind
	text         string
	line, col    int
	interpolated bool
}

func pyIdentStart(b byte) bool {
	return b == '_' || b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z'
}

func pyIdentPart(b byte) bool {
	return pyIdentStart(b) || b >= '0' && b <= '9'
}

// pyLex is a small Python tokenizer for spawn-call source analysis. It keeps string literal text
// and line/column positions, strips comments, and ignores whitespace except newlines.
func pyLex(source string) []pyToken {
	var out []pyToken
	line, col := 1, 0
	i := 0
	advance := func(n int) {
		for k := 0; k < n && i < len(source); k++ {
			if source[i] == '\n' {
				line++
				col = 0
			} else {
				col++
			}
			i++
		}
	}
	for i < len(source) {
		c := source[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\f' {
			advance(1)
			continue
		}
		if c == '\\' && i+1 < len(source) && source[i+1] == '\n' {
			advance(2)
			continue
		}
		if c == '\n' {
			out = append(out, pyToken{kind: pyTokNewline, text: "\n", line: line, col: col})
			advance(1)
			continue
		}
		if c == '#' {
			for i < len(source) && source[i] != '\n' {
				advance(1)
			}
			continue
		}
		// A string may carry a one- or two-letter prefix (r, b, u, f and combinations).
		quoteAt := -1
		prefix := ""
		if c == '\'' || c == '"' {
			quoteAt = i
		} else if pyIdentStart(c) {
			j := i
			for j < len(source) && j-i < 2 && strings.ContainsRune("rRbBuUfF", rune(source[j])) {
				j++
			}
			if j > i && j < len(source) && (source[j] == '\'' || source[j] == '"') {
				prefix = source[i:j]
				quoteAt = j
			}
		}
		if quoteAt >= 0 {
			startLine, startCol := line, col
			quote := source[quoteAt]
			triple := quoteAt+2 < len(source) && source[quoteAt+1] == quote && source[quoteAt+2] == quote
			j := quoteAt + 1
			if triple {
				j = quoteAt + 3
			}
			isF := strings.ContainsAny(prefix, "fF")
			contentStart := j
			interpolated := false
			prefixEnd := -1
			braceDepth := 0
			for j < len(source) {
				if braceDepth == 0 {
					if source[j] == '\\' {
						j += 2
						continue
					}
					if isF && source[j] == '{' {
						if j+1 < len(source) && source[j+1] == '{' {
							j += 2
							continue
						}
						if !interpolated {
							interpolated = true
							prefixEnd = j
						}
						braceDepth = 1
						j++
						continue
					}
					if isF && source[j] == '}' && j+1 < len(source) && source[j+1] == '}' {
						j += 2
						continue
					}
					if source[j] == quote {
						if triple {
							if j+2 < len(source) && source[j+1] == quote && source[j+2] == quote {
								break
							}
							j++
							continue
						}
						break
					}
					j++
					continue
				}
				// Inside an f-string expression: skip nested string literals and balance braces.
				if source[j] == '\'' || source[j] == '"' {
					nested := source[j]
					j++
					for j < len(source) && source[j] != nested {
						if source[j] == '\\' {
							j++
						}
						j++
					}
					if j < len(source) {
						j++
					}
					continue
				}
				switch source[j] {
				case '{':
					braceDepth++
				case '}':
					braceDepth--
				}
				j++
			}
			if j > len(source) {
				j = len(source)
			}
			end := j
			if !interpolated {
				prefixEnd = end
			}
			content := ""
			if prefixEnd >= contentStart && prefixEnd <= len(source) {
				content = source[contentStart:prefixEnd]
			}
			if interpolated {
				content = strings.ReplaceAll(content, "{{", "{")
			}
			out = append(out, pyToken{kind: pyTokString, text: content, line: startLine, col: startCol, interpolated: interpolated})
			// Consume the closing quotes too.
			closeLen := 1
			if triple {
				closeLen = 3
			}
			if end+closeLen <= len(source) {
				end += closeLen
			}
			for i < end && i < len(source) {
				advance(1)
			}
			continue
		}
		if pyIdentStart(c) {
			start := i
			startLine, startCol := line, col
			for i < len(source) && pyIdentPart(source[i]) {
				advance(1)
			}
			out = append(out, pyToken{kind: pyTokIdent, text: source[start:i], line: startLine, col: startCol})
			continue
		}
		if c >= '0' && c <= '9' {
			start := i
			startLine, startCol := line, col
			for i < len(source) && (pyIdentPart(source[i]) || source[i] == '.') {
				advance(1)
			}
			out = append(out, pyToken{kind: pyTokNumber, text: source[start:i], line: startLine, col: startCol})
			continue
		}
		out = append(out, pyToken{kind: pyTokPunct, text: string(c), line: line, col: col})
		advance(1)
	}
	return out
}

type pyScope struct {
	startLine, endLine, indent int
}

type pySourceInfo struct {
	tokens     []pyToken
	lines      []string
	firstIndex map[int]int
	lineDepth  map[int]int
	scopes     []pyScope
}

func pyAnalyzeSource(source string) *pySourceInfo {
	tokens := pyLex(source)
	info := &pySourceInfo{
		tokens:     tokens,
		lines:      strings.Split(strings.ReplaceAll(source, "\r\n", "\n"), "\n"),
		firstIndex: map[int]int{},
		lineDepth:  map[int]int{},
	}
	depth := 0
	for i, t := range tokens {
		if t.kind == pyTokNewline {
			continue
		}
		if _, ok := info.firstIndex[t.line]; !ok {
			info.firstIndex[t.line] = i
			info.lineDepth[t.line] = depth
		}
		if t.kind == pyTokPunct {
			switch t.text {
			case "(", "[", "{":
				depth++
			case ")", "]", "}":
				if depth > 0 {
					depth--
				}
			}
		}
	}
	for i, t := range tokens {
		defIndent := -1
		defLine := t.line
		if t.kind == pyTokIdent && t.text == "def" {
			first, ok := info.firstIndex[t.line]
			if ok && (first == i || (tokens[first].kind == pyTokIdent && tokens[first].text == "async" && first+1 == i)) {
				if first == i {
					defIndent = t.col
				} else {
					defIndent = tokens[first].col
				}
			}
		} else if t.kind == pyTokIdent && t.text == "class" {
			if first, ok := info.firstIndex[t.line]; ok && first == i {
				defIndent = t.col
			}
		}
		if defIndent < 0 {
			continue
		}
		startLine := defLine
		for j := defLine - 1; j >= 1; j-- {
			text := info.lines[j-1]
			trimmed := strings.TrimSpace(text)
			if trimmed == "" {
				break
			}
			indent := len(text) - len(strings.TrimLeft(text, " \t"))
			if indent == defIndent && strings.HasPrefix(trimmed, "@") {
				startLine = j
				continue
			}
			break
		}
		end := len(info.lines)
		for j := defLine + 1; j <= len(info.lines); j++ {
			first, ok := info.firstIndex[j]
			if !ok {
				continue
			}
			if tokens[first].col <= defIndent && info.lineDepth[j] == 0 {
				end = j - 1
				break
			}
		}
		info.scopes = append(info.scopes, pyScope{startLine: startLine, endLine: end, indent: defIndent})
	}
	return info
}

func (info *pySourceInfo) scopesAt(line int) []int {
	var found []pyScope
	for _, s := range info.scopes {
		if line >= s.startLine && line <= s.endLine {
			found = append(found, s)
		}
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].startLine != found[j].startLine {
			return found[i].startLine < found[j].startLine
		}
		return found[i].indent < found[j].indent
	})
	out := make([]int, 0, len(found))
	for _, s := range found {
		out = append(out, s.startLine)
	}
	return out
}

// pythonSpawnCalls finds subprocess and os.system calls in a Python source file, including
// aliased modules and imported functions, and names the literal program when the call gives one.
func pythonSpawnCalls(source string) []profileSpawnCall {
	info := pyAnalyzeSource(source)
	tokens := info.tokens
	subprocessNames := map[string]bool{
		"run": true, "call": true, "check_call": true, "check_output": true,
		"getoutput": true, "getstatusoutput": true, "Popen": true,
	}
	spawns := func(module, name string) bool {
		return module == "subprocess" && subprocessNames[name] || module == "os" && name == "system"
	}
	modules := map[string]string{}
	imported := map[string]bool{}
	skip := map[int]bool{}
	atImport := func(i int) bool {
		t := tokens[i]
		first, ok := info.firstIndex[t.line]
		return ok && first == i
	}
	for i := 0; i < len(tokens); i++ {
		t := tokens[i]
		if t.kind != pyTokIdent || !atImport(i) {
			continue
		}
		switch t.text {
		case "import":
			start := i
			j := i + 1
			for j < len(tokens) && tokens[j].kind != pyTokNewline {
				if tokens[j].kind != pyTokIdent {
					j++
					continue
				}
				module := tokens[j].text
				j++
				for j+1 < len(tokens) && tokens[j].text == "." && tokens[j+1].kind == pyTokIdent {
					module += "." + tokens[j+1].text
					j += 2
				}
				alias := module
				if j+1 < len(tokens) && tokens[j].kind == pyTokIdent && tokens[j].text == "as" && tokens[j+1].kind == pyTokIdent {
					alias = tokens[j+1].text
					j += 2
				}
				if module == "subprocess" || module == "os" {
					modules[alias] = module
				}
				for j < len(tokens) && tokens[j].kind != pyTokNewline && tokens[j].text != "," {
					j++
				}
				if j < len(tokens) && tokens[j].text == "," {
					j++
				}
			}
			for k := start; k < j && k < len(tokens); k++ {
				skip[k] = true
			}
			i = j - 1
		case "from":
			start := i
			j := i + 1
			var module strings.Builder
			for j < len(tokens) && tokens[j].kind != pyTokNewline {
				if tokens[j].kind == pyTokIdent && tokens[j].text == "import" {
					break
				}
				if tokens[j].kind == pyTokIdent || tokens[j].text == "." {
					module.WriteString(tokens[j].text)
				}
				j++
			}
			if j < len(tokens) && tokens[j].kind == pyTokIdent && tokens[j].text == "import" {
				j++
			}
			depth := 0
			for j < len(tokens) {
				tok := tokens[j]
				if tok.kind == pyTokNewline && depth == 0 {
					break
				}
				if tok.kind == pyTokNewline {
					j++
					continue
				}
				if tok.kind == pyTokPunct {
					switch tok.text {
					case "(":
						depth++
					case ")":
						if depth > 0 {
							depth--
						}
					}
					j++
					continue
				}
				if tok.kind == pyTokIdent {
					name := tok.text
					j++
					alias := name
					if j+1 < len(tokens) && tokens[j].kind == pyTokIdent && tokens[j].text == "as" && tokens[j+1].kind == pyTokIdent {
						alias = tokens[j+1].text
						j += 2
					}
					if spawns(module.String(), name) {
						imported[alias] = true
					}
					continue
				}
				j++
			}
			for k := start; k < j && k < len(tokens); k++ {
				skip[k] = true
			}
			i = j - 1
		}
	}

	var out []profileSpawnCall
	for i := 0; i < len(tokens); i++ {
		t := tokens[i]
		if t.kind != pyTokIdent || skip[i] {
			continue
		}
		if i > 0 && tokens[i-1].kind == pyTokPunct && tokens[i-1].text == "." {
			continue
		}
		if i > 0 && tokens[i-1].kind == pyTokIdent && (tokens[i-1].text == "def" || tokens[i-1].text == "class") {
			continue
		}
		open := -1
		if imported[t.text] && i+1 < len(tokens) && tokens[i+1].kind == pyTokPunct && tokens[i+1].text == "(" {
			open = i + 1
		} else if i+3 < len(tokens) && tokens[i+1].text == "." && tokens[i+2].kind == pyTokIdent &&
			tokens[i+3].kind == pyTokPunct && tokens[i+3].text == "(" {
			if module, ok := modules[t.text]; ok && spawns(module, tokens[i+2].text) {
				open = i + 3
			}
		}
		if open < 0 {
			continue
		}
		args, _ := pyCallArgs(tokens, open)
		var arg []pyToken
		foundArgsKeyword := false
		for _, a := range args {
			if len(a) >= 2 && a[0].kind == pyTokIdent && a[1].kind == pyTokPunct && a[1].text == "=" {
				if a[0].text == "args" {
					arg = a[2:]
					foundArgsKeyword = true
					break
				}
				continue
			}
		}
		if !foundArgsKeyword && len(args) > 0 {
			first := args[0]
			if !(len(first) >= 2 && first[0].kind == pyTokIdent && first[1].kind == pyTokPunct && first[1].text == "=") {
				arg = first
			}
		}
		program := pythonProgramFromTokens(arg)
		scopes := info.scopesAt(t.line)
		var owner *int
		if len(scopes) > 0 {
			v := scopes[len(scopes)-1]
			owner = &v
		}
		out = append(out, profileSpawnCall{scopes: scopes, owner: owner, line: t.line, program: program})
	}
	return out
}

// pyCallArgs returns the top-level comma-separated argument token lists of a call whose opening
// parenthesis is at open.
func pyCallArgs(tokens []pyToken, open int) ([][]pyToken, int) {
	if open >= len(tokens) || tokens[open].text != "(" {
		return nil, open
	}
	var args [][]pyToken
	var cur []pyToken
	depth := 0
	for k := open + 1; k < len(tokens); k++ {
		t := tokens[k]
		if t.kind == pyTokNewline {
			continue
		}
		if t.kind == pyTokPunct {
			switch t.text {
			case "(", "[", "{":
				depth++
			case ")", "]", "}":
				if depth == 0 && t.text == ")" {
					if len(cur) > 0 {
						args = append(args, cur)
					}
					return args, k
				}
				if depth > 0 {
					depth--
				}
			case ",":
				if depth == 0 {
					args = append(args, cur)
					cur = nil
					continue
				}
			}
		}
		cur = append(cur, t)
	}
	if len(cur) > 0 {
		args = append(args, cur)
	}
	return args, len(tokens)
}

// pythonProgramFromTokens names the program a call's argument gives: a string command line, or
// the first element of an argv list/tuple. An interpolated command may still give its literal
// first word (f"tar {flags}" -> tar); a fully computed one gives nothing.
func pythonProgramFromTokens(tokens []pyToken) *string {
	if len(tokens) == 0 {
		return nil
	}
	if len(tokens) == 1 && tokens[0].kind == pyTokString {
		return pythonFirstWord(tokens[0].text, tokens[0].interpolated)
	}
	first := tokens[0]
	if first.kind == pyTokPunct && (first.text == "[" || first.text == "(") {
		closeText := "]"
		if first.text == "(" {
			closeText = ")"
		}
		if len(tokens) < 2 || tokens[len(tokens)-1].kind != pyTokPunct || tokens[len(tokens)-1].text != closeText {
			return nil
		}
		inner := tokens[1 : len(tokens)-1]
		var element []pyToken
		depth := 0
		for _, t := range inner {
			if t.kind == pyTokPunct {
				switch t.text {
				case "(", "[", "{":
					depth++
				case ")", "]", "}":
					if depth > 0 {
						depth--
					}
				case ",":
					if depth == 0 {
						goto done
					}
				}
			}
			element = append(element, t)
		}
	done:
		if len(element) == 1 && element[0].kind == pyTokString && !element[0].interpolated {
			return wholeProgram(element[0].text)
		}
	}
	return nil
}

// pythonFirstWord returns the program at the start of a shell command line. Leading NAME=value
// words are environment assignments, not the program. An interpolated command only names its
// program when the literal first word ends before the computed part; a computed first word and
// characters unsafe in a Markdown table give nothing.
func pythonFirstWord(command string, interpolated bool) *string {
	rest := strings.TrimLeftFunc(command, unicode.IsSpace)
	for rest != "" {
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			return nil
		}
		word := fields[0]
		after := strings.TrimSpace(rest[len(word):])
		assignment := false
		if name, _, ok := strings.Cut(word, "="); ok && name != "" {
			assignment = true
			for _, r := range name {
				if !(r == '_' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
					assignment = false
					break
				}
			}
		}
		if assignment {
			if strings.ContainsAny(word, `"'`) {
				return nil
			}
			rest = after
			continue
		}
		complete := !interpolated || len(rest) > len(word)
		plain := !strings.ContainsAny(word, "|`${") && !strings.ContainsFunc(word, unicode.IsControl)
		if complete && plain {
			return &word
		}
		return nil
	}
	return nil
}

func wholeProgram(path string) *string {
	if strings.TrimSpace(path) == "" || strings.ContainsAny(path, "|`") || strings.ContainsFunc(path, unicode.IsControl) {
		return nil
	}
	return &path
}
