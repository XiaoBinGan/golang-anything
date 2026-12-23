//go:build cgo

package obligations

import (
	"strconv"
	"strings"
	"unicode/utf8"

	sitter "github.com/smacker/go-tree-sitter"
)

// pyArgs is the shape of one Python call's arguments. A keyword is stored by its written name;
// splat records `*args` or `**kwargs`, for which the bounded reader cannot know every name.
type pyArgs struct {
	positional []*sitter.Node
	keywords   map[string]*sitter.Node
	splat      bool
	call       *sitter.Node
}

func (c *pythonContext) args(call *sitter.Node) pyArgs {
	out := pyArgs{keywords: map[string]*sitter.Node{}, call: call}
	arguments := pyField(call, "arguments")
	if arguments == nil {
		return out
	}
	for _, child := range pyNamed(arguments) {
		switch child.Type() {
		case "keyword_argument":
			name := pyField(child, "name")
			value := pyField(child, "value")
			if name != nil && value != nil {
				out.keywords[pyText(name, c.source)] = value
			}
		case "list_splat", "dictionary_splat", "parenthesized_expression":
			// `*names`, `**options`: every name is not known. The expression itself is still walked
			// so an environment read inside it is not lost.
			out.splat = true
		default:
			out.positional = append(out.positional, child)
		}
	}
	return out
}

func (a pyArgs) positionalAt(i int) *sitter.Node {
	if i < 0 || i >= len(a.positional) {
		return nil
	}
	return a.positional[i]
}

func (a pyArgs) keyword(name string) *sitter.Node {
	return a.keywords[name]
}

// pyLiteralString reads a Python string literal with no interpolation. Adjacent literals are
// concatenated. Bytes literals count, because flags and environment names are text either way;
// f-strings with interpolation are refused, as upstream's literal reader does.
func (c *pythonContext) literalString(n *sitter.Node) (string, bool) {
	if n == nil {
		return "", false
	}
	switch n.Type() {
	case "concatenated_string":
		var b strings.Builder
		for _, child := range pyNamed(n) {
			if child.Type() != "string" {
				return "", false
			}
			part, ok := c.literalString(child)
			if !ok {
				return "", false
			}
			b.WriteString(part)
		}
		return b.String(), true
	case "string":
		for _, child := range pyNamed(n) {
			if child.Type() == "interpolation" {
				return "", false
			}
		}
		raw := pyText(n, c.source)
		return decodePythonString(raw)
	}
	return "", false
}

func decodePythonString(raw string) (string, bool) {
	quote := -1
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\'' || raw[i] == '"' {
			quote = i
			break
		}
		if raw[i] != 'r' && raw[i] != 'R' && raw[i] != 'b' && raw[i] != 'B' &&
			raw[i] != 'u' && raw[i] != 'U' && raw[i] != 'f' && raw[i] != 'F' {
			return "", false
		}
	}
	if quote < 0 {
		return "", false
	}
	prefix := strings.ToLower(raw[:quote])
	if strings.Contains(prefix, "f") {
		return "", false
	}
	q := raw[quote]
	triple := quote+3 <= len(raw) && raw[quote:quote+3] == string([]byte{q, q, q})
	open := quote + 1
	close := len(raw) - 1
	if triple {
		open = quote + 3
		if len(raw) < open+3 {
			return "", false
		}
		close = len(raw) - 3
	}
	if close < open || !strings.HasPrefix(raw[close:], string([]byte{q})) {
		return "", false
	}
	body := raw[open:close]
	if strings.Contains(prefix, "r") {
		return body, true
	}
	var out strings.Builder
	for i := 0; i < len(body); i++ {
		if body[i] != '\\' {
			out.WriteByte(body[i])
			continue
		}
		if i+1 >= len(body) {
			out.WriteByte('\\')
			break
		}
		i++
		switch body[i] {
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
		case 'a':
			out.WriteByte('\a')
		case '\\':
			out.WriteByte('\\')
		case '\'':
			out.WriteByte('\'')
		case '"':
			out.WriteByte('"')
		case '\n':
			// A backslash-newline joins the lines.
		case 'x':
			if i+2 < len(body) {
				if v, err := strconv.ParseUint(body[i+1:i+3], 16, 8); err == nil {
					out.WriteByte(byte(v))
					i += 2
					continue
				}
			}
			out.WriteByte('x')
		case 'u', 'U':
			width := 4
			if body[i] == 'U' {
				width = 8
			}
			if i+width < len(body) {
				if v, err := strconv.ParseUint(body[i+1:i+1+width], 16, 32); err == nil && utf8.ValidRune(rune(v)) {
					out.WriteRune(rune(v))
					i += width
					continue
				}
			}
			out.WriteByte(body[i])
		default:
			// Python leaves an unknown escape as a backslash and the character.
			out.WriteByte('\\')
			out.WriteByte(body[i])
		}
	}
	return out.String(), true
}

func (c *pythonContext) literalStrings(n *sitter.Node) ([]string, bool) {
	if n == nil {
		return nil, false
	}
	switch n.Type() {
	case "list", "tuple", "set", "dictionary":
		var out []string
		for _, child := range pyNamed(n) {
			if child.Type() == "comment" {
				continue
			}
			s, ok := c.literalString(child)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	default:
		s, ok := c.literalString(n)
		if !ok {
			return nil, false
		}
		return []string{s}, true
	}
}

func (c *pythonContext) positionalLiteral(call *sitter.Node, i int) *string {
	args := c.args(call)
	n := args.positionalAt(i)
	if n == nil {
		return nil
	}
	s, ok := c.literalString(n)
	if !ok {
		return nil
	}
	return &s
}

func (c *pythonContext) keywordLiteral(call *sitter.Node, name string) *string {
	n := c.args(call).keyword(name)
	if n == nil {
		return nil
	}
	s, ok := c.literalString(n)
	if !ok {
		return nil
	}
	return &s
}

// callQualified qualifies a callee through imports, and through the reader's followed local
// values (`env = os.environ` then env.get, `get = os.getenv` then get).
func (c *pythonContext) callQualified(fn *sitter.Node, scope uintptr) string {
	if fn == nil {
		return ""
	}
	if q := c.qualify(fn); q != "" {
		return q
	}
	switch fn.Type() {
	case "identifier":
		if v, ok := c.lookupVar(scope, pyText(fn, c.source)); ok {
			switch v.kind {
			case pyEnv:
				return "os.environ"
			case pyGetenv:
				return "os.getenv"
			}
		}
	case "attribute":
		obj := pyField(fn, "object")
		attr := pyField(fn, "attribute")
		if obj != nil && attr != nil {
			base := c.callQualified(obj, scope)
			if base != "" {
				return base + "." + pyText(attr, c.source)
			}
		}
	}
	return ""
}

func (c *pythonContext) envReadKey(key, defNode *sitter.Node, line uint32) {
	if key == nil {
		c.unresolved(FamilyEnv, line, "environment variable name is not a string literal")
		return
	}
	name, ok := c.literalString(key)
	if !ok || name == "" {
		c.unresolved(FamilyEnv, line, "environment variable name is not a string literal")
		return
	}
	var detail *string
	if defNode != nil {
		value := "default " + clipPython(pyText(defNode, c.source))
		detail = &value
	}
	c.recognised(FamilyEnv, "os")
	c.found(FamilyEnv, name, line, nil, detail)
}

func clipPython(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > 40 {
		return string(r[:40]) + "..."
	}
	return s
}

// envFromCall reads os.getenv(...), os.environ.get(...), setdefault and pop. Only a key read is an
// environment surface; update and clear name no variable.
func (c *pythonContext) envFromCall(call *sitter.Node, scope uintptr) bool {
	q := c.callQualified(pyField(call, "function"), scope)
	switch q {
	case "os.getenv", "os.getenvb":
		args := c.args(call)
		c.envReadKey(args.positionalAt(0), args.positionalAt(1), pyLine(call))
		return true
	case "os.environ.get", "os.environ.setdefault", "os.environ.pop", "os.environb.get", "os.environb.setdefault", "os.environb.pop":
		args := c.args(call)
		c.envReadKey(args.positionalAt(0), args.positionalAt(1), pyLine(call))
		return true
	}
	return false
}

func (c *pythonContext) envFromSubscript(n *sitter.Node, scope uintptr) {
	value := pyField(n, "value")
	if value == nil {
		return
	}
	valueName := c.callQualified(value, scope)
	if valueName != "os.environ" && valueName != "os.environb" {
		return
	}
	if c.isWriteTarget(n) {
		return
	}
	key := pyField(n, "subscript")
	if key == nil {
		return
	}
	s, ok := c.literalString(key)
	if !ok || s == "" {
		c.unresolved(FamilyEnv, pyLine(n), "environment variable name is not a string literal")
		return
	}
	c.recognised(FamilyEnv, "os")
	c.found(FamilyEnv, s, pyLine(n), nil, nil)
}

func (c *pythonContext) isWriteTarget(n *sitter.Node) bool {
	if n == nil || n.Parent() == nil {
		return false
	}
	parent := n.Parent()
	switch parent.Type() {
	case "assignment", "augmented_assignment":
		left := pyField(parent, "left")
		return left != nil && left.ID() == n.ID()
	case "for_statement", "for_in_clause":
		left := pyField(parent, "left")
		return left != nil && left.ID() == n.ID()
	case "delete_statement":
		return true
	}
	return false
}

// isMainGuard recognises `if __name__ == "__main__":` in either operand order. The field shape
// differs across grammar versions, so the condition is found from the if node's fields and named
// children.
func (c *pythonContext) isMainGuard(n *sitter.Node) bool {
	if n == nil || n.Type() != "if_statement" {
		return false
	}
	cond := pyField(n, "condition")
	if cond == nil {
		for _, child := range pyNamed(n) {
			if child.Type() == "comparison_operator" {
				cond = child
				break
			}
		}
	}
	if cond == nil {
		return false
	}
	hasName, hasMain := false, false
	for _, child := range pyNamed(cond) {
		text := pyText(child, c.source)
		switch child.Type() {
		case "identifier":
			hasName = hasName || text == "__name__"
		case "string":
			if s, ok := c.literalString(child); ok && s == "__main__" {
				hasMain = true
			}
		}
	}
	return hasName && hasMain
}

// environObjectUse reports use of the whole environment mapping. The named reads (subscript,
// get/setdefault/pop, getenv) are consumed by their own nodes; copying or handing the mapping to
// code makes every variable it contains a surface this reader cannot enumerate.
func (c *pythonContext) environObjectUse(n *sitter.Node, scope uintptr) {
	parent := n.Parent()
	if parent == nil {
		c.unresolved(FamilyEnv, pyLine(n), "the whole environment is read, not named variables")
		return
	}
	switch parent.Type() {
	case "attribute":
		if obj := pyField(parent, "object"); obj != nil && obj.ID() == n.ID() {
			return // the enclosing method call is handled by envFromCall
		}
	case "subscript":
		if value := pyField(parent, "value"); value != nil && value.ID() == n.ID() {
			return // envFromSubscript
		}
	case "assignment", "augmented_assignment":
		left := pyField(parent, "left")
		right := pyField(parent, "right")
		if right != nil && right.ID() == n.ID() && left != nil && left.Type() == "identifier" {
			return // an alias; value() follows it
		}
	case "comparison_operator":
		// Membership (`"NAME" in os.environ`) names one variable. This bounded reader does not
		// enumerate comparison membership yet, so the whole mapping is a safe unresolved site.
		c.recognised(FamilyEnv, "os")
		c.unresolved(FamilyEnv, pyLine(n), "the whole environment is read, not named variables")
		return
	}
	c.recognised(FamilyEnv, "os")
	c.unresolved(FamilyEnv, pyLine(n), "the whole environment is read, not named variables")
}

// argvUse files an unenumerated site when sys.argv is read by hand. Program name [0] is ignored,
// and the slice handed to a followed parser's parse_args/parse_known_args is consumed, as upstream
// argv.rs does. A call of a click command declared here also consumes it.
func (c *pythonContext) argvUse(n *sitter.Node, scope uintptr) {
	if c.argvProgramName(n) {
		return
	}
	var current = n
	for i := 0; i < MaxDepth && current != nil; i++ {
		parent := current.Parent()
		if parent == nil {
			break
		}
		switch parent.Type() {
		case "subscript":
			if value := pyField(parent, "value"); value != nil && value.ID() == current.ID() {
				if c.argvProgramName(parent) {
					return
				}
				current = parent
				continue
			}
		case "attribute":
			if obj := pyField(parent, "object"); obj != nil && obj.ID() == current.ID() {
				c.argvUnresolved(scope, n)
				return
			}
		case "parenthesized_expression", "slice":
			current = parent
			continue
		case "argument_list":
			call := parent.Parent()
			if call != nil && call.Type() == "call" && c.argvConsumed(call, scope) {
				return
			}
			c.argvUnresolved(scope, n)
			return
		default:
			c.argvUnresolved(scope, n)
			return
		}
		current = parent
	}
	c.argvUnresolved(scope, n)
}

func (c *pythonContext) argvUnresolved(scope uintptr, n *sitter.Node) {
	reason := "sys.argv is read directly"
	if !c.once(scope, FamilyFlag, reason) {
		return
	}
	c.unresolved(FamilyFlag, pyLine(n), reason)
	c.unresolved(FamilyCommand, pyLine(n), reason)
}

// argvProgramName reports whether n, or a subscript wrapping it, reads index 0.
func (c *pythonContext) argvProgramName(n *sitter.Node) bool {
	if n == nil {
		return false
	}
	if n.Type() == "subscript" {
		index := pyField(n, "subscript")
		return index != nil && index.Type() == "integer" && pyText(index, c.source) == "0"
	}
	if n.Type() == "attribute" && c.qualify(n) == "sys.argv" && n.Parent() != nil {
		parent := n.Parent()
		if parent.Type() == "subscript" && pyField(parent, "subscript") != nil {
			index := pyField(parent, "subscript")
			return index.Type() == "integer" && pyText(index, c.source) == "0"
		}
	}
	return false
}

func (c *pythonContext) argvConsumed(call *sitter.Node, scope uintptr) bool {
	fn := pyField(call, "function")
	if fn != nil && fn.Type() == "attribute" {
		method := pyField(fn, "attribute")
		obj := pyField(fn, "object")
		if method != nil && obj != nil {
			name := pyText(method, c.source)
			if name == "parse_args" || name == "parse_known_args" {
				if v, ok := c.value(obj, scope); ok && (v.kind == pyParser || v.kind == pySubparsers) {
					return true
				}
			}
		}
	}
	if fn != nil && fn.Type() == "identifier" {
		if _, ok := c.clickDefs[pyText(fn, c.source)]; ok {
			return true
		}
	}
	return false
}

func (c *pythonContext) finish() {
	c.typerFinish()
	c.configFinish()
	// Deduplicate identical findings and sites while preserving source order. The registry
	// deduplicates again when it assembles a ledger; doing it here keeps direct detector tests
	// deterministic.
	seenFound := map[string]bool{}
	found := c.out.Found[:0]
	for _, f := range c.out.Found {
		scope := ""
		if f.Scope != nil {
			scope = *f.Scope
		}
		detail := ""
		if f.Detail != nil {
			detail = *f.Detail
		}
		key := string(f.Family) + "\x00" + f.Name + "\x00" + strconv.FormatUint(uint64(f.Line), 10) + "\x00" + scope + "\x00" + detail
		if seenFound[key] {
			continue
		}
		seenFound[key] = true
		found = append(found, f)
	}
	c.out.Found = found
	seenSite := map[string]bool{}
	sites := c.out.Unresolved[:0]
	for _, u := range c.out.Unresolved {
		key := string(u.Family) + "\x00" + strconv.FormatUint(uint64(u.Line), 10) + "\x00" + u.Reason
		if seenSite[key] {
			continue
		}
		seenSite[key] = true
		sites = append(sites, u)
	}
	c.out.Unresolved = sites
	seenRec := map[string]bool{}
	recs := c.out.Recognised[:0]
	for _, r := range c.out.Recognised {
		key := string(r.Family) + "\x00" + r.Name
		if seenRec[key] {
			continue
		}
		seenRec[key] = true
		recs = append(recs, r)
	}
	c.out.Recognised = recs
}
