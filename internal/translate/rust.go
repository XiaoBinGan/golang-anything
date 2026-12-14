//go:build cgo

package translate

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
	"github.com/smacker/go-tree-sitter/rust"
)

// rsTranslator carries one file's state: the source, the signature table (so calls between functions resolve), and
// the imports the generated code needs.
type rsTranslator struct {
	src     []byte
	sigs    map[string]rsSig
	public  map[string]bool
	imports map[string]bool
	skipped map[string]string
}

type rsSig struct {
	params []string // Go types, one per parameter
	ret    string
	ok     bool
	why    string
}

// translateRust turns the top-level functions of a Rust file into Go.
func translateRust(src []byte) Unit {
	t := &rsTranslator{
		src: src, sigs: map[string]rsSig{}, public: map[string]bool{},
		imports: map[string]bool{}, skipped: map[string]string{},
	}
	p := sitter.NewParser()
	p.SetLanguage(rust.GetLanguage())
	tree, err := p.ParseCtx(context.Background(), nil, src)
	if err != nil {
		return Unit{Funcs: map[string]Func{}, Skipped: map[string]string{}}
	}
	root := tree.RootNode()

	// Pass one: every top-level function's signature. A call to a function defined later in the file needs it.
	for i := 0; i < int(root.NamedChildCount()); i++ {
		n := root.NamedChild(i)
		if n.Type() != "function_item" {
			continue
		}
		name := t.text(n.ChildByFieldName("name"))
		t.public[name] = hasVisibility(n)
		params, ret, ok, why := t.signature(n)
		t.sigs[name] = rsSig{params: params, ret: ret, ok: ok, why: why}
	}

	funcs := map[string]Func{}
	for i := 0; i < int(root.NamedChildCount()); i++ {
		n := root.NamedChild(i)
		if n.Type() != "function_item" {
			continue
		}
		name := t.text(n.ChildByFieldName("name"))
		if name == "" {
			continue
		}
		fn, why := t.fn(n, name)
		if why != "" {
			t.skipped[name] = why
			continue
		}
		funcs[name] = fn
	}
	// Every function gets the final import list: the first function was finished before a later one added an
	// import, and its snapshot would have been short.
	final := make([]string, 0, len(t.imports))
	for imp := range t.imports {
		final = append(final, imp)
	}
	for name, fn := range funcs {
		fn.Imports = final
		funcs[name] = fn
	}
	return Unit{Funcs: funcs, Skipped: t.skipped}
}

func (t *rsTranslator) text(n *sitter.Node) string {
	if n == nil {
		return ""
	}
	return n.Content(t.src)
}

func hasVisibility(n *sitter.Node) bool {
	for i := 0; i < int(n.ChildCount()); i++ {
		if n.Child(i).Type() == "visibility_modifier" {
			return true
		}
	}
	return false
}

// signature reads parameters and the return type. Anything outside the Go-representable subset is refused here,
// before a body is touched, so the reason a reader sees names the type rather than a node kind deep in an expression.
func (t *rsTranslator) signature(n *sitter.Node) ([]string, string, bool, string) {
	var out []string
	if ps := n.ChildByFieldName("parameters"); ps != nil {
		for i := 0; i < int(ps.NamedChildCount()); i++ {
			pn := ps.NamedChild(i)
			switch pn.Type() {
			case "parameter":
				ty := t.text(pn.ChildByFieldName("type"))
				gt, ok := rsGoType(ty)
				if !ok {
					return nil, "", false, fmt.Sprintf("parameter type %s has no Go equivalent yet", ty)
				}
				out = append(out, gt)
			case "self_parameter":
				return nil, "", false, "a method: a receiver has to exist first"
			default:
				return nil, "", false, fmt.Sprintf("parameter shape %s is not translated yet", pn.Type())
			}
		}
	}
	ret := ""
	if rn := n.ChildByFieldName("return_type"); rn != nil {
		ty := t.text(rn)
		gt, ok := rsGoType(ty)
		if !ok {
			return nil, "", false, fmt.Sprintf("return type %s has no Go equivalent yet", ty)
		}
		ret = gt
	}
	return out, ret, true, ""
}

// rsGoType maps Rust's spellings onto Go's. The subset is the scalar kinds; a reference to one of them is the
// value kind itself (`&str` is Go's string, `&String` too).
func rsGoType(ty string) (string, bool) {
	switch strings.TrimSpace(ty) {
	case "&str", "String", "&String", "str":
		return "string", true
	case "bool":
		return "bool", true
	case "i8", "i16", "i32", "u8", "u16", "u32", "isize", "usize":
		return "int", true
	case "i64", "u64":
		return "int64", true
	case "f32", "f64":
		return "float64", true
	case "char":
		return "rune", true
	case "()":
		return "", true
	}
	return "", false
}

// fn translates one function: names, then the body block.
func (t *rsTranslator) fn(n *sitter.Node, name string) (Func, string) {
	sig := t.sigs[name]
	if !sig.ok {
		return Func{}, sig.why
	}
	var params []Param
	idx := 0
	if ps := n.ChildByFieldName("parameters"); ps != nil {
		for i := 0; i < int(ps.NamedChildCount()); i++ {
			pn := ps.NamedChild(i)
			if pn.Type() != "parameter" {
				continue
			}
			pat := t.text(pn.ChildByFieldName("pattern"))
			if !isIdent(pat) {
				return Func{}, fmt.Sprintf("parameter pattern %q is not a plain name", pat)
			}
			params = append(params, Param{Name: pat, Type: sig.params[idx]})
			idx++
		}
	}
	scope := map[string]string{}
	for _, p := range params {
		scope[p.Name] = p.Type
	}
	body := n.ChildByFieldName("body")
	if body == nil {
		return Func{}, "no body: a declaration without a body cannot be translated"
	}
	stmts, err := t.bodyBlock(body, scope, sig.ret)
	if err != nil {
		return Func{}, err.Error()
	}
	imports := make([]string, 0, len(t.imports))
	for imp := range t.imports {
		imports = append(imports, imp)
	}
	return Func{
		Name: name, Params: params, Returns: sig.ret,
		Body: strings.Join(stmts, "\n"), Imports: imports, Public: t.public[name], Dialect: "rust",
	}, ""
}

// bodyBlock translates a block's statements and its tail expression.
func (t *rsTranslator) bodyBlock(block *sitter.Node, scope map[string]string, ret string) ([]string, error) {
	var out []string
	for i := 0; i < int(block.NamedChildCount()); i++ {
		n := block.NamedChild(i)
		switch n.Type() {
		case "let_declaration":
			pat := n.ChildByFieldName("pattern")
			if pat == nil || pat.Type() != "identifier" {
				return nil, fmt.Errorf("let pattern %q is not a plain name", t.text(pat))
			}
			name := t.text(pat)
			val := n.ChildByFieldName("value")
			if val == nil {
				return nil, fmt.Errorf("let %s has no value", name)
			}
			expr, ty, err := t.expr(val, scope)
			if err != nil {
				return nil, err
			}
			if ty == "" {
				return nil, fmt.Errorf("let %s: the value's type could not be worked out", name)
			}
			// An annotated let (`let x: usize = ...`) is the same Go: the declaration's type says it.
			out = append(out, fmt.Sprintf("%s := %s", GoName(name), expr))
			scope[name] = ty
		case "expression_statement":
			inner := n.NamedChild(0)
			if inner == nil {
				continue
			}
			expr, _, err := t.expr(inner, scope)
			if err != nil {
				return nil, err
			}
			out = append(out, expr)
		case "return_expression":
			if n.NamedChildCount() == 0 {
				out = append(out, "return")
				continue
			}
			expr, _, err := t.expr(n.NamedChild(0), scope)
			if err != nil {
				return nil, err
			}
			out = append(out, "return "+expr)
		default:
			// The tail expression: the block's value, which a function returns.
			expr, ty, err := t.expr(n, scope)
			if err != nil {
				return nil, err
			}
			if ret == "" {
				out = append(out, expr+"\n\treturn")
			} else {
				if ty != "" && ty != ret && !sameWidth(ty, ret) {
					return nil, fmt.Errorf("the tail answers %s, but the signature says %s", ty, ret)
				}
				out = append(out, "return "+expr)
			}
		}
	}
	return out, nil
}

func sameWidth(a, b string) bool {
	// int and int64 are the same arithmetic; the Go conversion is the signature's job, not the body's.
	nums := map[string]bool{"int": true, "int64": true}
	return nums[a] && nums[b]
}

func isIdent(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		ok := r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (i > 0 && r >= '0' && r <= '9')
		if !ok {
			return false
		}
	}
	return true
}

// expr translates one expression and answers its Go type.
func (t *rsTranslator) expr(n *sitter.Node, scope map[string]string) (string, string, error) {
	switch n.Type() {
	case "identifier":
		name := t.text(n)
		if ty, ok := scope[name]; ok {
			return GoName(name), ty, nil
		}
		return "", "", fmt.Errorf("unknown name %q", name)

	case "string_literal":
		s, err := decodeRustString(t.text(n))
		if err != nil {
			return "", "", err
		}
		return GoStringLiteral(s), "string", nil

	case "raw_string_literal":
		s, err := decodeRustRawString(t.text(n))
		if err != nil {
			return "", "", err
		}
		return GoStringLiteral(s), "string", nil

	case "boolean_literal":
		return t.text(n), "bool", nil

	case "integer_literal":
		lit, ty := rustIntLiteral(t.text(n))
		return lit, ty, nil

	case "float_literal":
		return strings.TrimSuffix(t.text(n), "f32"), "float64", nil

	case "char_literal":
		r, err := decodeRustChar(t.text(n))
		if err != nil {
			return "", "", err
		}
		return GoRuneLiteral(r), "rune", nil

	case "unary_expression":
		op := t.text(n.ChildByFieldName("operator"))
		if op == "" {
			// The operator is an anonymous child on some node shapes.
			op = strings.TrimSpace(strings.TrimPrefix(t.text(n), t.text(n.NamedChild(0))))
		}
		inner := n.NamedChild(namedIndexOf(n, "operator") + 1)
		if inner == nil {
			return "", "", fmt.Errorf("unary expression without an operand")
		}
		v, ty, err := t.expr(inner, scope)
		if err != nil {
			return "", "", err
		}
		switch op {
		case "!":
			return "!(" + v + ")", "bool", nil
		case "-":
			return "-(" + v + ")", ty, nil
		case "*":
			return "", "", fmt.Errorf("dereference is not translated yet")
		}
		return "", "", fmt.Errorf("unary operator %q is not translated yet", op)

	case "reference_expression":
		v := n.ChildByFieldName("value")
		if v == nil {
			v = n.NamedChild(0)
		}
		expr, ty, err := t.expr(v, scope)
		if err != nil {
			return "", "", err
		}
		return expr, ty, nil

	case "parenthesized_expression":
		expr, ty, err := t.expr(n.NamedChild(0), scope)
		if err != nil {
			return "", "", err
		}
		return "(" + expr + ")", ty, nil

	case "binary_expression":
		left := n.ChildByFieldName("left")
		right := n.ChildByFieldName("right")
		opNode := n.ChildByFieldName("operator")
		if left == nil || right == nil {
			return "", "", fmt.Errorf("binary expression without two sides")
		}
		op := ""
		if opNode != nil {
			op = t.text(opNode)
		} else {
			op = t.between(left, right, n)
		}
		l, lt, err := t.expr(left, scope)
		if err != nil {
			return "", "", err
		}
		r, rt, err := t.expr(right, scope)
		if err != nil {
			return "", "", err
		}
		switch op {
		case "==", "!=", "<", ">", "<=", ">=":
			return "(" + l + " " + op + " " + r + ")", "bool", nil
		case "&&", "||":
			return "(" + l + " " + op + " " + r + ")", "bool", nil
		case "+":
			if lt == "string" || rt == "string" {
				return "(" + l + " + " + r + ")", "string", nil
			}
			return "(" + l + " + " + r + ")", numberType(lt, rt), nil
		case "-", "*", "/", "%":
			ty := numberType(lt, rt)
			if ty == "float64" && op == "%" {
				return "", "", fmt.Errorf("float %% is not Go")
			}
			return "(" + l + " " + op + " " + r + ")", ty, nil
		}
		return "", "", fmt.Errorf("binary operator %q is not translated yet", op)

	case "call_expression":
		return t.call(n, scope)

	case "macro_invocation":
		return t.macro(n, scope)

	case "if_expression":
		return t.ifExpr(n, scope)

	case "closure_expression":
		return t.closure(n, scope)

	case "type_cast_expression":
		value := n.NamedChild(0)
		ty := t.text(n.NamedChild(1))
		gt, ok := rsGoType(ty)
		if !ok {
			return "", "", fmt.Errorf("cast to %s has no Go equivalent yet", ty)
		}
		v, _, err := t.expr(value, scope)
		if err != nil {
			return "", "", err
		}
		return gt + "(" + v + ")", gt, nil

	case "index_expression":
		return "", "", fmt.Errorf("indexing is not translated yet")

	case "struct_expression":
		return "", "", fmt.Errorf("a struct literal is not translated yet")

	case "try_expression":
		return "", "", fmt.Errorf("`?` is not translated yet")

	case "match_expression":
		return "", "", fmt.Errorf("match is not translated yet")
	}
	return "", "", fmt.Errorf("expression %s is not translated yet", n.Type())
}

// between answers the operator text sitting between two child nodes (anonymous tokens are not named children).
func (t *rsTranslator) between(left, right, parent *sitter.Node) string {
	start := left.EndByte()
	end := right.StartByte()
	if start > end || int(end) > len(t.src) {
		return ""
	}
	return strings.TrimSpace(string(t.src[start:end]))
}

// namedIndexOf answers the index among named children of the child whose type is typ, or -1.
func namedIndexOf(n *sitter.Node, typ string) int {
	for i := 0; i < int(n.NamedChildCount()); i++ {
		if n.NamedChild(i).Type() == typ {
			return i
		}
	}
	return -1
}

func numberType(a, b string) string {
	if a == "float64" || b == "float64" {
		return "float64"
	}
	if a == "int64" || b == "int64" {
		return "int64"
	}
	return "int"
}

// call translates a call: a function in this file, a closure held in a local, or a method on a string.
func (t *rsTranslator) call(n *sitter.Node, scope map[string]string) (string, string, error) {
	fnNode := n.ChildByFieldName("function")
	argNode := n.ChildByFieldName("arguments")
	if fnNode == nil {
		return "", "", fmt.Errorf("call without a callee")
	}
	var args []*sitter.Node
	if argNode != nil {
		for i := 0; i < int(argNode.NamedChildCount()); i++ {
			args = append(args, argNode.NamedChild(i))
		}
	}
	switch fnNode.Type() {
	case "identifier":
		name := t.text(fnNode)
		if ty, ok := scope[name]; ok && strings.HasPrefix(ty, "func(") {
			// A closure held in a local: `wat_str(describe)`.
			var outArgs []string
			for _, a := range args {
				v, _, err := t.expr(a, scope)
				if err != nil {
					return "", "", err
				}
				outArgs = append(outArgs, v)
			}
			ret := ty[strings.LastIndex(ty, " ")+1:]
			return GoName(name) + "(" + strings.Join(outArgs, ", ") + ")", ret, nil
		}
		sig, ok := t.sigs[name]
		if !ok {
			return "", "", fmt.Errorf("call to %s: not a function in this file", name)
		}
		if !sig.ok {
			return "", "", fmt.Errorf("call to %s: %s", name, sig.why)
		}
		if len(args) != len(sig.params) {
			return "", "", fmt.Errorf("call to %s with %d argument(s), it takes %d", name, len(args), len(sig.params))
		}
		var outArgs []string
		for i, a := range args {
			v, ty, err := t.expr(a, scope)
			if err != nil {
				return "", "", err
			}
			if ty != "" && sig.params[i] != "" && ty != sig.params[i] && !sameWidth(ty, sig.params[i]) {
				return "", "", fmt.Errorf("call to %s: argument %d is %s, the parameter is %s", name, i+1, ty, sig.params[i])
			}
			outArgs = append(outArgs, v)
		}
		return GoName(name) + "(" + strings.Join(outArgs, ", ") + ")", sig.ret, nil

	case "field_expression":
		recvNode := fnNode.ChildByFieldName("value")
		meth := t.text(fnNode.ChildByFieldName("field"))
		if recvNode == nil {
			return "", "", fmt.Errorf("method call without a receiver")
		}
		recv, recvType, err := t.expr(recvNode, scope)
		if err != nil {
			return "", "", err
		}
		var vals []string
		var tys []string
		for _, a := range args {
			v, ty, err := t.expr(a, scope)
			if err != nil {
				return "", "", err
			}
			vals = append(vals, v)
			tys = append(tys, ty)
		}
		return t.method(meth, recv, recvType, vals, tys, len(args))

	case "scoped_identifier":
		path := t.text(fnNode)
		// `String::from(s)` and friends: the constructor is the value it takes.
		if strings.HasPrefix(path, "String::") && len(args) == 1 {
			v, ty, err := t.expr(args[0], scope)
			if err != nil {
				return "", "", err
			}
			if ty != "string" {
				return "", "", fmt.Errorf("%s expects a string, got %s", path, ty)
			}
			return v, "string", nil
		}
		return "", "", fmt.Errorf("the call to %s is not translated yet", path)
	}
	return "", "", fmt.Errorf("call shape %s is not translated yet", fnNode.Type())
}

// method translates `recv.method(args…)` for the string methods the subset knows.
func (t *rsTranslator) method(meth, recv, recvType string, args, tys []string, nargs int) (string, string, error) {
	switch meth {
	case "replace":
		if nargs != 2 || recvType != "string" {
			return "", "", fmt.Errorf("replace takes two strings")
		}
		t.imports["strings"] = true
		from := args[0]
		if tys[0] == "rune" {
			from = "string(" + from + ")"
		}
		return "strings.ReplaceAll(" + recv + ", " + from + ", " + args[1] + ")", "string", nil
	case "to_string", "to_owned", "clone", "as_str":
		return recv, recvType, nil
	case "len":
		return "len(" + recv + ")", "int", nil
	case "is_empty":
		return "(len(" + recv + ") == 0)", "bool", nil
	case "contains", "starts_with", "ends_with":
		if nargs != 1 {
			return "", "", fmt.Errorf("%s takes one argument", meth)
		}
		t.imports["strings"] = true
		fn := map[string]string{"contains": "Contains", "starts_with": "HasPrefix", "ends_with": "HasSuffix"}[meth]
		return "strings." + fn + "(" + recv + ", " + args[0] + ")", "bool", nil
	case "trim":
		t.imports["strings"] = true
		return "strings.TrimSpace(" + recv + ")", "string", nil
	case "trim_start", "trim_end":
		t.imports["strings"] = true
		t.imports["unicode"] = true
		fn := "TrimLeftFunc"
		if meth == "trim_end" {
			fn = "TrimRightFunc"
		}
		return "strings." + fn + "(" + recv + ", unicode.IsSpace)", "string", nil
	case "to_lowercase":
		t.imports["strings"] = true
		return "strings.ToLower(" + recv + ")", "string", nil
	case "to_uppercase":
		t.imports["strings"] = true
		return "strings.ToUpper(" + recv + ")", "string", nil
	case "repeat":
		t.imports["strings"] = true
		return "strings.Repeat(" + recv + ", " + args[0] + ")", "string", nil
	}
	return "", "", fmt.Errorf("method %s is not translated yet", meth)
}

// macro translates `format!` and `panic!` (the one the throw-line scan cares about).
func (t *rsTranslator) macro(n *sitter.Node, scope map[string]string) (string, string, error) {
	name := t.text(n.ChildByFieldName("macro"))
	var tt *sitter.Node
	for i := 0; i < int(n.NamedChildCount()); i++ {
		if c := n.NamedChild(i); c.Type() == "token_tree" {
			tt = c
		}
	}
	if tt == nil {
		return "", "", fmt.Errorf("%s! has no argument list", name)
	}
	inner := t.text(tt)
	inner = strings.TrimPrefix(inner, "(")
	inner = strings.TrimSuffix(inner, ")")
	parts := splitTopLevel(inner, ',')
	switch name {
	case "panic":
		if len(parts) != 1 {
			return "", "", fmt.Errorf("panic! with %d arguments", len(parts))
		}
		v, _, err := t.exprText(parts[0], scope)
		if err != nil {
			return "", "", err
		}
		return "panic(" + v + ")", "", nil
	case "format":
		if len(parts) == 0 {
			return "", "", fmt.Errorf("format! with no format string")
		}
		format, err := decodeRustStringLiteral(parts[0])
		if err != nil {
			return "", "", err
		}
		named := map[string]string{}
		var positional []string
		for _, part := range parts[1:] {
			if lhs, rhs, ok := splitNamedArg(part); ok {
				v, _, err := t.exprText(rhs, scope)
				if err != nil {
					return "", "", err
				}
				named[lhs] = v
				continue
			}
			v, _, err := t.exprText(part, scope)
			if err != nil {
				return "", "", err
			}
			positional = append(positional, v)
		}
		goFmt, callArgs, err := rustFormatToGo(format, positional, func(name string) (string, error) {
			if v, ok := named[name]; ok {
				return v, nil
			}
			if _, ok := scope[name]; ok {
				return GoName(name), nil
			}
			return "", fmt.Errorf("format! names {%s}, which is neither an argument nor a local in scope", name)
		})
		if err != nil {
			return "", "", err
		}
		t.imports["fmt"] = true
		if len(callArgs) == 0 {
			return "fmt.Sprintf(" + GoStringLiteral(goFmt) + ")", "string", nil
		}
		return "fmt.Sprintf(" + GoStringLiteral(goFmt) + ", " + strings.Join(callArgs, ", ") + ")", "string", nil
	}
	return "", "", fmt.Errorf("%s! is not translated yet", name)
}

// exprText parses one expression out of its own text (format! arguments arrive as token trees, not expressions) and
// translates it with the same state the surrounding function uses.
func (t *rsTranslator) exprText(text string, scope map[string]string) (string, string, error) {
	// A bare expression does not parse at file level in Rust: `fn x() { let _ = <expr>; }` does, and the let's
	// value node is the expression. The first version parsed the text as a source file and every argument came
	// back as an ERROR node.
	wrapped := "fn x() { let _ = " + text + "; }"
	p := sitter.NewParser()
	p.SetLanguage(rust.GetLanguage())
	tree, err := p.ParseCtx(context.Background(), nil, []byte(wrapped))
	if err != nil {
		return "", "", err
	}
	root := tree.RootNode()
	// source_file → function_item → block → let_declaration → value
	item := root.NamedChild(0)
	if item == nil {
		return "", "", fmt.Errorf("not an expression: %q", text)
	}
	// The translated literal's positions are re-based into the wrapper, so the sub-translator gets the wrapper
	// source (the expression text starts after the prefix).
	sub := &rsTranslator{src: []byte(wrapped), sigs: t.sigs, public: t.public, imports: t.imports, skipped: t.skipped}
	var walk func(n *sitter.Node) *sitter.Node
	walk = func(n *sitter.Node) *sitter.Node {
		if n.Type() == "let_declaration" {
			return n.ChildByFieldName("value")
		}
		for i := 0; i < int(n.NamedChildCount()); i++ {
			if got := walk(n.NamedChild(i)); got != nil {
				return got
			}
		}
		return nil
	}
	value := walk(item)
	if value == nil {
		return "", "", fmt.Errorf("not an expression: %q", text)
	}
	if value.Type() == "ERROR" {
		return "", "", fmt.Errorf("could not read the expression %q", text)
	}
	return sub.expr(value, scope)
}

// splitNamedArg answers `name = expr` (the format! named argument form), not `==`, `!=`, `<=`, `>=`, `=>`.
func splitNamedArg(part string) (string, string, bool) {
	part = strings.TrimSpace(part)
	i := 0
	for i < len(part) && (part[i] == '_' || part[i] >= 'a' && part[i] <= 'z' || part[i] >= 'A' && part[i] <= 'Z' || i > 0 && part[i] >= '0' && part[i] <= '9') {
		i++
	}
	if i == 0 {
		return "", "", false
	}
	name := part[:i]
	rest := strings.TrimSpace(part[i:])
	if !strings.HasPrefix(rest, "=") || strings.HasPrefix(rest, "==") || strings.HasPrefix(rest, "=>") {
		return "", "", false
	}
	return name, strings.TrimSpace(strings.TrimPrefix(rest, "=")), true
}

// rustFormatToGo turns a Rust format string into a Go one: `{}` and `{name}` become `%v`, `{{` and `}}` become
// literal braces, and a `%` in the text is doubled so fmt prints it. Arguments are listed in the order the
// placeholders appear, which is not the order they were written in.
func rustFormatToGo(format string, positional []string, resolve func(name string) (string, error)) (string, []string, error) {
	var b strings.Builder
	var args []string
	nextPositional := 0
	for i := 0; i < len(format); {
		c := format[i]
		switch c {
		case '{':
			if i+1 < len(format) && format[i+1] == '{' {
				b.WriteByte('{')
				i += 2
				continue
			}
			j := strings.IndexByte(format[i:], '}')
			if j < 0 {
				return "", nil, fmt.Errorf("format string has an unclosed brace")
			}
			inner := format[i+1 : i+j]
			i += j + 1
			if strings.ContainsAny(inner, ":") {
				return "", nil, fmt.Errorf("format spec {:…} is not translated yet")
			}
			var v string
			var err error
			if inner == "" {
				if nextPositional >= len(positional) {
					return "", nil, fmt.Errorf("format string wants more arguments than were given")
				}
				v = positional[nextPositional]
				nextPositional++
			} else if n, e := strconv.Atoi(inner); e == nil {
				if n >= len(positional) {
					return "", nil, fmt.Errorf("format string names argument {%d}, only %d were given", n, len(positional))
				}
				v = positional[n]
			} else {
				v, err = resolve(inner)
				if err != nil {
					return "", nil, err
				}
			}
			b.WriteString("%v")
			args = append(args, v)
		case '}':
			if i+1 < len(format) && format[i+1] == '}' {
				b.WriteByte('}')
				i += 2
				continue
			}
			return "", nil, fmt.Errorf("format string has a lone closing brace")
		case '%':
			b.WriteString("%%")
			i++
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String(), args, nil
}

// ifExpr writes an if-expression as an immediately-invoked function: Go's if is a statement, so the value has to
// be wrapped for it to sit inside a call or a let.
func (t *rsTranslator) ifExpr(n *sitter.Node, scope map[string]string) (string, string, error) {
	condNode := n.ChildByFieldName("condition")
	consNode := n.ChildByFieldName("consequence")
	if condNode == nil || consNode == nil {
		return "", "", fmt.Errorf("if without a condition or a branch")
	}
	cond, ty, err := t.expr(condNode, scope)
	if err != nil {
		return "", "", err
	}
	if ty != "bool" {
		return "", "", fmt.Errorf("if condition is %s, not bool", ty)
	}
	consBody, consType, err := t.blockValue(consNode, scope)
	if err != nil {
		return "", "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "func() %s {\n\tif %s {\n%s\n\t}\n", consType, cond, consBody)
	if alt := n.ChildByFieldName("alternative"); alt != nil {
		altBody, altType, err := t.elseBlock(alt, scope)
		if err != nil {
			return "", "", err
		}
		if altType != consType {
			return "", "", fmt.Errorf("if branches answer %s and %s", consType, altType)
		}
		fmt.Fprintf(&b, "%s\n", altBody)
	} else {
		// Without an else the if-expression has to be `()`, which is a statement in Rust; a value use has none.
		return "", "", fmt.Errorf("if-expression without else is not a value")
	}
	b.WriteString("}()")
	return b.String(), consType, nil
}

// elseBlock translates the else clause of an if-expression.
func (t *rsTranslator) elseBlock(alt *sitter.Node, scope map[string]string) (string, string, error) {
	if alt.Type() == "else_clause" {
		for i := 0; i < int(alt.NamedChildCount()); i++ {
			c := alt.NamedChild(i)
			if c.Type() == "block" {
				body, ty, err := t.blockValue(c, scope)
				if err != nil {
					return "", "", err
				}
				return body, ty, nil
			}
			if c.Type() == "if_expression" {
				// else if: covered by the same IIFE wrapper, nested.
				expr, ty, err := t.expr(c, scope)
				if err != nil {
					return "", "", err
				}
				return "return " + expr, ty, nil
			}
		}
		return "", "", fmt.Errorf("else clause without a block")
	}
	return "", "", fmt.Errorf("alternative shape %s is not translated yet", alt.Type())
}

// blockValue translates a block used as a value: its statements, then `return` of its tail.
func (t *rsTranslator) blockValue(block *sitter.Node, scope map[string]string) (string, string, error) {
	inner := map[string]string{}
	for k, v := range scope {
		inner[k] = v
	}
	var lines []string
	var tail *sitter.Node
	for i := 0; i < int(block.NamedChildCount()); i++ {
		n := block.NamedChild(i)
		if i == int(block.NamedChildCount())-1 && !isStatementNode(n.Type()) {
			tail = n
			continue
		}
		one, err := t.statement(n, inner)
		if err != nil {
			return "", "", err
		}
		lines = append(lines, one...)
	}
	if tail == nil {
		return "", "", fmt.Errorf("a block used as a value has no tail expression")
	}
	expr, ty, err := t.expr(tail, inner)
	if err != nil {
		return "", "", err
	}
	lines = append(lines, "return "+expr)
	return joinIndented(lines, "\t\t"), ty, nil
}

// statement translates one statement inside a block (not the tail).
func (t *rsTranslator) statement(n *sitter.Node, scope map[string]string) ([]string, error) {
	switch n.Type() {
	case "let_declaration":
		pat := n.ChildByFieldName("pattern")
		if pat == nil || pat.Type() != "identifier" {
			return nil, fmt.Errorf("let pattern %q is not a plain name", t.text(pat))
		}
		name := t.text(pat)
		val := n.ChildByFieldName("value")
		if val == nil {
			return nil, fmt.Errorf("let %s has no value", name)
		}
		expr, ty, err := t.expr(val, scope)
		if err != nil {
			return nil, err
		}
		if ty == "" {
			return nil, fmt.Errorf("let %s: the value's type could not be worked out", name)
		}
		scope[name] = ty
		return []string{fmt.Sprintf("%s := %s", GoName(name), expr)}, nil
	case "expression_statement":
		inner := n.NamedChild(0)
		if inner == nil {
			return nil, nil
		}
		expr, _, err := t.expr(inner, scope)
		if err != nil {
			return nil, err
		}
		return []string{expr}, nil
	case "return_expression":
		if n.NamedChildCount() == 0 {
			return []string{"return"}, nil
		}
		expr, _, err := t.expr(n.NamedChild(0), scope)
		if err != nil {
			return nil, err
		}
		return []string{"return " + expr}, nil
	case "if_expression":
		return t.ifStatement(n, scope)
	}
	return nil, fmt.Errorf("statement %s is not translated yet", n.Type())
}

func isStatementNode(t string) bool {
	switch t {
	case "let_declaration", "expression_statement", "return_expression":
		return true
	}
	return false
}

// ifStatement translates an if used for its effect (a statement), which needs no IIFE.
func (t *rsTranslator) ifStatement(n *sitter.Node, scope map[string]string) ([]string, error) {
	condNode := n.ChildByFieldName("condition")
	consNode := n.ChildByFieldName("consequence")
	if condNode == nil || consNode == nil {
		return nil, fmt.Errorf("if without a condition or a branch")
	}
	cond, _, err := t.expr(condNode, scope)
	if err != nil {
		return nil, err
	}
	inner := map[string]string{}
	for k, v := range scope {
		inner[k] = v
	}
	block := func(bn *sitter.Node) ([]string, error) {
		var out []string
		for i := 0; i < int(bn.NamedChildCount()); i++ {
			c := bn.NamedChild(i)
			lines, err := t.statement(c, inner)
			if err != nil {
				return nil, err
			}
			out = append(out, lines...)
		}
		return out, nil
	}
	consLines, err := block(consNode)
	if err != nil {
		return nil, err
	}
	out := []string{fmt.Sprintf("if %s {", cond)}
	for _, l := range consLines {
		out = append(out, "\t"+l)
	}
	if alt := n.ChildByFieldName("alternative"); alt != nil {
		for i := 0; i < int(alt.NamedChildCount()); i++ {
			c := alt.NamedChild(i)
			if c.Type() == "block" {
				alLines, err := block(c)
				if err != nil {
					return nil, err
				}
				out = append(out, "} else {")
				for _, l := range alLines {
					out = append(out, "\t"+l)
				}
			} else if c.Type() == "if_expression" {
				alLines, err := t.ifStatement(c, inner)
				if err != nil {
					return nil, err
				}
				out = append(out, "} else "+alLines[0])
				out = append(out, alLines[1:]...)
			}
		}
	}
	out = append(out, "}")
	return out, nil
}

// closure translates `|s: &str| body` into a Go function literal.
func (t *rsTranslator) closure(n *sitter.Node, scope map[string]string) (string, string, error) {
	inner := map[string]string{}
	for k, v := range scope {
		inner[k] = v
	}
	paramsNode := n.ChildByFieldName("parameters")
	var goParams []string
	var goTypes []string
	if paramsNode != nil {
		for i := 0; i < int(paramsNode.NamedChildCount()); i++ {
			p := paramsNode.NamedChild(i)
			if p.Type() != "parameter" {
				continue
			}
			name := t.text(p.ChildByFieldName("pattern"))
			ty, ok := rsGoType(t.text(p.ChildByFieldName("type")))
			if !ok {
				return "", "", fmt.Errorf("closure parameter %s has a type with no Go equivalent yet", t.text(p.ChildByFieldName("type")))
			}
			inner[name] = ty
			goParams = append(goParams, GoName(name)+" "+ty)
			goTypes = append(goTypes, ty)
		}
	}
	body := n.ChildByFieldName("body")
	if body == nil {
		return "", "", fmt.Errorf("closure without a body")
	}
	expr, retType, err := t.expr(body, inner)
	if err != nil {
		return "", "", err
	}
	if retType == "" {
		return "", "", fmt.Errorf("closure without a value is not translated yet")
	}
	fnType := "func(" + strings.Join(goTypes, ", ") + ") " + retType
	return "func(" + strings.Join(goParams, ", ") + ") " + retType + " { return " + expr + " }", fnType, nil
}

func joinIndented(lines []string, indent string) string {
	for i, l := range lines {
		lines[i] = indent + l
	}
	return strings.Join(lines, "\n")
}

// rustIntLiteral strips Rust's type suffix and answers the Go literal and its type.
func rustIntLiteral(text string) (string, string) {
	suffix := ""
	t := text
	for _, suf := range []string{"_i64", "i64", "_u64", "u64", "_i32", "i32", "_u32", "u32", "_usize", "usize", "_isize", "isize", "_u8", "u8", "_u16", "u16", "_i8", "i8", "_i16", "i16"} {
		if strings.HasSuffix(t, suf) {
			suffix = suf
			t = strings.TrimSuffix(t, suf)
			break
		}
	}
	ty := "int"
	if strings.Contains(suffix, "64") {
		ty = "int64"
	}
	return t, ty
}

// decodeRustString decodes a Rust double-quoted string literal (escape sequences, no raw prefix).
func decodeRustString(text string) (string, error) {
	if !strings.HasPrefix(text, "\"") || !strings.HasSuffix(text, "\"") {
		return "", fmt.Errorf("not a string literal: %s", text)
	}
	body := text[1 : len(text)-1]
	var b strings.Builder
	for i := 0; i < len(body); i++ {
		c := body[i]
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		i++
		if i >= len(body) {
			return "", fmt.Errorf("string literal ends in a backslash")
		}
		switch body[i] {
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case '0':
			b.WriteByte(0)
		case '\\':
			b.WriteByte('\\')
		case '"':
			b.WriteByte('"')
		case '\'':
			b.WriteByte('\'')
		case 'x':
			if i+2 >= len(body) {
				return "", fmt.Errorf("bad \\x escape")
			}
			v, err := strconv.ParseUint(body[i+1:i+3], 16, 8)
			if err != nil {
				return "", err
			}
			b.WriteByte(byte(v))
			i += 2
		case 'u':
			if i+1 >= len(body) || body[i+1] != '{' {
				return "", fmt.Errorf("bad \\u escape")
			}
			j := strings.IndexByte(body[i+2:], '}')
			if j < 0 {
				return "", fmt.Errorf("bad \\u escape")
			}
			v, err := strconv.ParseUint(body[i+2:i+2+j], 16, 32)
			if err != nil {
				return "", err
			}
			b.WriteRune(rune(v))
			i += 2 + j
		default:
			return "", fmt.Errorf("escape \\%c is not translated yet", body[i])
		}
	}
	return b.String(), nil
}

// decodeRustRawString answers the content of `r#"…"#` (also r"…", br#"…"#).
func decodeRustRawString(text string) (string, error) {
	i := 0
	if i < len(text) && text[i] == 'b' {
		i++
	}
	if i >= len(text) || text[i] != 'r' {
		return "", fmt.Errorf("not a raw string: %s", text)
	}
	i++
	hashes := 0
	for i < len(text) && text[i] == '#' {
		hashes++
		i++
	}
	if i >= len(text) || text[i] != '"' {
		return "", fmt.Errorf("not a raw string: %s", text)
	}
	start := i + 1
	end := len(text) - 1 - hashes
	if !strings.HasSuffix(text, "\""+strings.Repeat("#", hashes)) || end < start {
		return "", fmt.Errorf("raw string is not closed: %s", text)
	}
	return text[start:end], nil
}

// decodeRustStringLiteral decodes either form (format! strings are usually raw).
func decodeRustStringLiteral(text string) (string, error) {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "r") || strings.HasPrefix(text, "br") || strings.HasPrefix(text, "cr") {
		return decodeRustRawString(text)
	}
	return decodeRustString(text)
}

// decodeRustChar decodes one character literal.
func decodeRustChar(text string) (rune, error) {
	s, err := decodeRustString("\"" + strings.ReplaceAll(strings.Trim(text, "'"), "\"", "\\\"") + "\"")
	if err != nil {
		return 0, err
	}
	rs := []rune(s)
	if len(rs) != 1 {
		return 0, fmt.Errorf("character literal %s has %d characters", text, len(rs))
	}
	return rs[0], nil
}
