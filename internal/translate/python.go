//go:build cgo

package translate

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
	"github.com/smacker/go-tree-sitter/python"
)

// pyTranslator carries one Python file's state: module constants (a set membership needs its set), the
// signature table for same-file calls, and the imports the generated code needs.
type pyTranslator struct {
	src        []byte
	imports    map[string]bool
	consts     map[string]pyConst // module-level constants, already as Go expressions
	constLines []string
	sigs       map[string]pySig
	public     map[string]bool
	skipped    map[string]string
	usedConst  map[string]bool
	retTypes   []string
}

type pyConst struct {
	expr string
	typ  string
}

type pySig struct {
	params []string // Go parameter names
	ret    string
	ok     bool
	why    string
}

// translatePython turns the top-level functions of a Python file into Go for the subset the manual describes.
func translatePython(src []byte) Unit {
	t := &pyTranslator{
		src: src, imports: map[string]bool{}, consts: map[string]pyConst{},
		sigs: map[string]pySig{}, public: map[string]bool{}, skipped: map[string]string{},
		usedConst: map[string]bool{},
	}
	p := sitter.NewParser()
	p.SetLanguage(python.GetLanguage())
	tree, err := p.ParseCtx(context.Background(), nil, src)
	if err != nil {
		return Unit{Funcs: map[string]Func{}, Skipped: map[string]string{}}
	}
	root := tree.RootNode()

	// First pass: module constants and function definitions.
	for i := 0; i < int(root.NamedChildCount()); i++ {
		n := root.NamedChild(i)
		switch n.Type() {
		case "expression_statement":
			inner := n.NamedChild(0)
			if inner == nil || inner.Type() != "assignment" {
				continue
			}
			left := inner.ChildByFieldName("left")
			right := inner.ChildByFieldName("right")
			if left == nil || right == nil || left.Type() != "identifier" {
				continue
			}
			name := t.text(left)
			expr, ty, err := t.literalConst(right)
			if err != nil || ty == "" {
				continue
			}
			t.consts[name] = pyConst{expr: expr, typ: ty}
		case "function_definition":
			name := t.text(n.ChildByFieldName("name"))
			if name == "" {
				continue
			}
			t.public[name] = !strings.HasPrefix(name, "_")
			names, why := t.paramNames(n)
			t.sigs[name] = pySig{params: names, ok: why == "", why: why}
		}
	}

	funcs := map[string]Func{}
	for i := 0; i < int(root.NamedChildCount()); i++ {
		n := root.NamedChild(i)
		if n.Type() != "function_definition" {
			continue
		}
		name := t.text(n.ChildByFieldName("name"))
		fn, why := t.fn(n, name)
		if why != "" {
			t.skipped[name] = why
			continue
		}
		funcs[name] = fn
	}
	// Only the constants a translated function actually used are emitted: an unused package-level variable
	// compiles, but it would also be a constant whose reader cannot tell why it is there.
	for name := range t.usedConst {
		c := t.consts[name]
		t.constLines = append(t.constLines, fmt.Sprintf("var pyConst_%s = %s", GoName(name), c.expr))
	}
	final := make([]string, 0, len(t.imports))
	for imp := range t.imports {
		final = append(final, imp)
	}
	for name, fn := range funcs {
		fn.Imports = final
		funcs[name] = fn
	}
	return Unit{Funcs: funcs, Skipped: t.skipped, Consts: t.constLines}
}

func (t *pyTranslator) text(n *sitter.Node) string {
	if n == nil {
		return ""
	}
	return n.Content(t.src)
}

// paramNames answers the parameter names and a reason when a shape is not a plain name (defaults, *args).
func (t *pyTranslator) paramNames(n *sitter.Node) ([]string, string) {
	var out []string
	ps := n.ChildByFieldName("parameters")
	if ps == nil {
		return out, ""
	}
	for i := 0; i < int(ps.NamedChildCount()); i++ {
		p := ps.NamedChild(i)
		switch p.Type() {
		case "identifier":
			out = append(out, t.text(p))
		case "default_parameter":
			name := p.ChildByFieldName("name")
			if name == nil {
				return nil, "a default parameter without a name"
			}
			out = append(out, t.text(name))
		case "typed_parameter":
			name := p.NamedChild(0)
			if name == nil || name.Type() != "identifier" {
				return nil, "a typed parameter whose name is not an identifier"
			}
			out = append(out, t.text(name))
		case "list_splat_pattern", "dictionary_splat_pattern":
			return nil, "a *args / **kwargs parameter is not translated yet"
		default:
			return nil, fmt.Sprintf("parameter shape %s is not translated yet", p.Type())
		}
	}
	return out, ""
}

// fn translates one function. Python is untyped: a parameter's Go type is inferred from how the body uses it, and
// a parameter the body never pins down is a reason to leave the export to the decision table.
func (t *pyTranslator) fn(n *sitter.Node, name string) (Func, string) {
	sig := t.sigs[name]
	if !sig.ok {
		return Func{}, sig.why
	}
	body := n.ChildByFieldName("body")
	if body == nil {
		return Func{}, "no body: a declaration without a body cannot be translated"
	}
	hints := t.inferParamTypes(body, sig.params)
	var params []Param
	scope := map[string]string{}
	for _, p := range sig.params {
		ty := hints[p]
		if ty == "" {
			return Func{}, fmt.Sprintf("parameter %s has no type the body pins down (annotate it or add a use)", p)
		}
		params = append(params, Param{Name: p, Type: ty})
		scope[p] = ty
	}
	t.retTypes = nil
	stmts, err := t.blockStmts(body, scope)
	if err != nil {
		return Func{}, err.Error()
	}
	ret := ""
	for _, rt := range t.retTypes {
		if rt == "" || rt == "none" {
			continue
		}
		if ret == "" {
			ret = rt
		} else if ret != rt {
			return Func{}, fmt.Sprintf("the function returns both %s and %s", ret, rt)
		}
	}
	imports := make([]string, 0, len(t.imports))
	for imp := range t.imports {
		imports = append(imports, imp)
	}
	return Func{
		Name: name, Params: params, Returns: ret,
		Body: strings.Join(stmts, "\n"), Imports: imports, Public: t.public[name], Dialect: "python",
	}, ""
}

// retTypes collects what `return` statements answer, so the Go signature can name the type.
var _ = fmt.Sprintf

func (t *pyTranslator) inferParamTypes(body *sitter.Node, names []string) map[string]string {
	out := map[string]string{}
	set := func(name, ty string) {
		if out[name] == "" {
			out[name] = ty
		}
	}
	var walk func(n *sitter.Node)
	walk = func(n *sitter.Node) {
		switch n.Type() {
		case "call":
			fn := n.ChildByFieldName("function")
			args := n.ChildByFieldName("arguments")
			if fn != nil && fn.Type() == "attribute" {
				obj := t.text(fn.ChildByFieldName("object"))
				meth := t.text(fn.ChildByFieldName("attribute"))
				if pyStringMethod(meth) {
					set(obj, "string")
				}
			}
			if fn != nil && fn.Type() == "identifier" && t.text(fn) == "len" && args != nil && args.NamedChildCount() == 1 {
				// len(x): the type of x matters (rune count for a string, len for a list), so it stays a hint only
				// when another use already said what x is.
				_ = args
			}
		case "comparison_operator":
			// `x in SET` where SET is a set of strings, or `x == "…"`: x is a string.
			for i := 0; i+2 < int(n.ChildCount()); i += 2 {
				left := n.Child(i)
				op := t.text(n.Child(i + 1))
				right := n.Child(i + 2)
				switch op {
				case "in", "not in":
					if left.Type() == "identifier" {
						if right.Type() == "identifier" {
							if c, ok := t.consts[t.text(right)]; ok && c.typ == "set" {
								set(t.text(left), "string")
							}
						}
						if right.Type() == "set" || right.Type() == "list" || right.Type() == "tuple" {
							set(t.text(left), "string")
						}
					}
				case "==", "!=", "<", ">", "<=", ">=":
					if left.Type() == "identifier" && right.Type() == "string" {
						set(t.text(left), "string")
					}
					if right.Type() == "identifier" && left.Type() == "string" {
						set(t.text(right), "string")
					}
				}
			}
		}
		for i := 0; i < int(n.NamedChildCount()); i++ {
			walk(n.NamedChild(i))
		}
	}
	walk(body)
	return out
}

func pyStringMethod(meth string) bool {
	switch meth {
	case "strip", "lstrip", "rstrip", "split", "splitlines", "replace", "startswith", "endswith",
		"lower", "upper", "casefold", "count", "find", "rfind", "isdigit", "isalpha", "isalnum",
		"isspace", "islower", "isupper", "format", "join", "removeprefix", "removesuffix":
		return true
	}
	return false
}

// blockStmts translates a Python block to Go statements.
func (t *pyTranslator) blockStmts(block *sitter.Node, scope map[string]string) ([]string, error) {
	var out []string
	declared := map[string]bool{}
	for i := 0; i < int(block.NamedChildCount()); i++ {
		n := block.NamedChild(i)
		lines, err := t.stmt(n, scope, declared)
		if err != nil {
			return nil, err
		}
		out = append(out, lines...)
	}
	return out, nil
}

// stmt translates one statement.
func (t *pyTranslator) stmt(n *sitter.Node, scope map[string]string, declared map[string]bool) ([]string, error) {
	switch n.Type() {
	case "return_statement":
		if n.NamedChildCount() == 0 {
			return []string{"return"}, nil
		}
		value := n.NamedChild(0)
		expr, ty, err := t.expr(value, scope)
		if err != nil {
			return nil, err
		}
		if ty == "" || ty == "none" || expr == "nil" {
			return []string{"return"}, nil
		}
		t.retTypes = append(t.retTypes, ty)
		return []string{"return " + expr}, nil

	case "if_statement":
		return t.ifStmt(n, scope, declared)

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

	case "assignment":
		left := n.ChildByFieldName("left")
		right := n.ChildByFieldName("right")
		if left == nil || right == nil || left.Type() != "identifier" {
			return nil, fmt.Errorf("assignment to %s is not translated yet", t.text(left))
		}
		name := t.text(left)
		expr, ty, err := t.expr(right, scope)
		if err != nil {
			return nil, err
		}
		if ty == "" || ty == "none" {
			return nil, fmt.Errorf("assignment to %s: the value's type could not be worked out", name)
		}
		if prev, ok := scope[name]; ok && prev != "" {
			if prev != ty {
				return nil, fmt.Errorf("assignment to %s: %s where %s was declared", name, ty, prev)
			}
			return []string{GoName(name) + " = " + expr}, nil
		}
		scope[name] = ty
		declared[name] = true
		return []string{GoName(name) + " := " + expr}, nil

	case "augmented_assignment":
		left := n.ChildByFieldName("left")
		right := n.ChildByFieldName("right")
		op := strings.TrimSpace(strings.TrimPrefix(t.text(n), t.text(left)))
		op = strings.TrimSuffix(op, t.text(right))
		op = strings.TrimSpace(op)
		expr, ty, err := t.expr(right, scope)
		if err != nil {
			return nil, err
		}
		lt := scope[t.text(left)]
		if lt == "" {
			lt = ty
		}
		return []string{GoName(t.text(left)) + " " + pyAugAssign(op, lt, ty) + " " + expr}, nil

	case "pass_statement":
		return nil, nil
	}
	return nil, fmt.Errorf("statement %s is not translated yet", n.Type())
}

func (t *pyTranslator) zeroReturn() string { return "nil, nil" }

func pyAugAssign(op, leftType, rightType string) string {
	if op == "+=" && (leftType == "string" || rightType == "string") {
		return "+="
	}
	return op
}

func (t *pyTranslator) ifStmt(n *sitter.Node, scope map[string]string, declared map[string]bool) ([]string, error) {
	condNode := n.ChildByFieldName("condition")
	consNode := n.ChildByFieldName("consequence")
	if condNode == nil || consNode == nil {
		return nil, fmt.Errorf("if without a condition or consequence")
	}
	cond, _, err := t.expr(condNode, scope)
	if err != nil {
		return nil, err
	}
	innerCons := copyScope(scope)
	consLines, err := t.blockStmts(consNode, innerCons)
	if err != nil {
		return nil, err
	}
	out := []string{"if " + cond + " {"}
	for _, l := range consLines {
		out = append(out, "\t"+l)
	}
	if alt := n.ChildByFieldName("alternative"); alt != nil {
		out = append(out, "} else {")
		innerAlt := copyScope(scope)
		switch alt.Type() {
		case "else_clause":
			body := alt.NamedChild(0)
			if body != nil {
				altLines, err := t.blockStmts(body, innerAlt)
				if err != nil {
					return nil, err
				}
				for _, l := range altLines {
					out = append(out, "\t"+l)
				}
			}
		case "elif_clause":
			sub, err := t.ifStmt(alt, innerAlt, declared)
			if err != nil {
				return nil, err
			}
			for _, l := range sub {
				out = append(out, "\t"+l)
			}
		}
	}
	out = append(out, "}")
	return out, nil
}

func copyScope(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// expr translates one expression and answers its Go type.
func (t *pyTranslator) expr(n *sitter.Node, scope map[string]string) (string, string, error) {
	switch n.Type() {
	case "identifier":
		name := t.text(n)
		if ty, ok := scope[name]; ok {
			return GoName(name), ty, nil
		}
		if c, ok := t.consts[name]; ok {
			t.usedConst[name] = true
			return "pyConst_" + GoName(name), c.typ, nil
		}
		return "", "", fmt.Errorf("unknown name %q", name)

	case "string":
		s, err := decodePyString(t.text(n))
		if err != nil {
			return "", "", err
		}
		return GoStringLiteral(s), "string", nil

	case "integer":
		return strings.ReplaceAll(strings.TrimSuffix(t.text(n), "L"), "_", ""), "int", nil

	case "float":
		return t.text(n), "float64", nil

	case "true":
		return "true", "bool", nil

	case "false":
		return "false", "bool", nil

	case "none":
		return "nil", "none", nil

	case "parenthesized_expression":
		expr, ty, err := t.expr(n.NamedChild(0), scope)
		if err != nil {
			return "", "", err
		}
		return "(" + expr + ")", ty, nil

	case "unary_operator":
		// `-x`
		arg := n.NamedChild(0)
		if arg == nil {
			return "", "", fmt.Errorf("unary operator without an operand")
		}
		expr, ty, err := t.expr(arg, scope)
		if err != nil {
			return "", "", err
		}
		return "(-" + expr + ")", ty, nil

	case "not_operator":
		arg := n.NamedChild(0)
		if arg == nil {
			return "", "", fmt.Errorf("not without an operand")
		}
		expr, ty, err := t.expr(arg, scope)
		if err != nil {
			return "", "", err
		}
		if ty != "bool" {
			return "", "", fmt.Errorf("`not %s` where the operand is %s", t.text(arg), ty)
		}
		return "!(" + expr + ")", "bool", nil

	case "boolean_operator":
		left := n.ChildByFieldName("left")
		right := n.ChildByFieldName("right")
		op := t.text(n.ChildByFieldName("operator"))
		if left == nil || right == nil {
			return "", "", fmt.Errorf("boolean operator without two sides")
		}
		l, lt, err := t.expr(left, scope)
		if err != nil {
			return "", "", err
		}
		r, rt, err := t.expr(right, scope)
		if err != nil {
			return "", "", err
		}
		if lt != "bool" || rt != "bool" {
			return "", "", fmt.Errorf("`%s %s %s` with %s and %s: Go's && and || need bools", t.text(left), op, t.text(right), lt, rt)
		}
		return "(" + l + " " + op + " " + r + ")", "bool", nil

	case "comparison_operator":
		return t.comparison(n, scope)

	case "binary_operator":
		return t.binary(n, scope)

	case "call":
		return t.call(n, scope)

	case "conditional_expression":
		// a if cond else b
		cond := n.ChildByFieldName("condition")
		cons := n.NamedChild(0)
		alt := n.NamedChild(2)
		if cond == nil || cons == nil || alt == nil {
			return "", "", fmt.Errorf("conditional expression with an unexpected shape")
		}
		c, _, err := t.expr(cond, scope)
		if err != nil {
			return "", "", err
		}
		a, aty, err := t.expr(cons, scope)
		if err != nil {
			return "", "", err
		}
		b, bty, err := t.expr(alt, scope)
		if err != nil {
			return "", "", err
		}
		if aty != bty {
			return "", "", fmt.Errorf("conditional expression answers %s and %s", aty, bty)
		}
		return "func() " + aty + " { if " + c + " { return " + a + " }; return " + b + " }()", aty, nil

	case "list", "tuple":
		return t.listLiteral(n, scope)

	case "set":
		return t.literalConst(n)
	}
	return "", "", fmt.Errorf("expression %s is not translated yet", n.Type())
}

// comparison translates `a op b` and the membership forms. A chain (`a < b < c`) is only translated in its
// two-operand shape: Go has no chained comparison and splitting it correctly needs evaluation-order care.
func (t *pyTranslator) comparison(n *sitter.Node, scope map[string]string) (string, string, error) {
	var parts []string
	var ops []string
	for i := 0; i < int(n.ChildCount()); i++ {
		c := n.Child(i)
		if c.IsNamed() {
			parts = append(parts, t.text(c))
		} else {
			ops = append(ops, strings.TrimSpace(t.text(c)))
		}
	}
	if len(parts) != 2 || len(ops) != 1 {
		return "", "", fmt.Errorf("chained comparison %q is not translated yet", t.text(n))
	}
	left := n.Child(0)
	op := ops[0]
	right := n.Child(2)
	// `x is not None` where x is a bool from re.fullmatch: the None check is the truthiness test.
	if (op == "is not" || op == "is") && right.Type() == "none" {
		expr, ty, err := t.expr(left, scope)
		if err != nil {
			return "", "", err
		}
		if ty != "bool" {
			return "", "", fmt.Errorf("`%s is %sNone` where %s is %s: Go has no None to compare", t.text(left), map[bool]string{true: "not ", false: ""}[op == "is not"], t.text(left), ty)
		}
		if op == "is not" {
			return expr, "bool", nil
		}
		return "!(" + expr + ")", "bool", nil
	}
	l, lt, err := t.expr(left, scope)
	if err != nil {
		return "", "", err
	}
	switch op {
	case "in", "not in":
		r, rt, err := t.expr(right, scope)
		if err != nil {
			return "", "", err
		}
		var member string
		switch rt {
		case "set":
			if lt != "string" {
				return "", "", fmt.Errorf("`%s in <set>` with a %s on the left", t.text(left), lt)
			}
			member = r + "[" + l + "]"
		case "string":
			t.imports["strings"] = true
			member = "strings.Contains(" + r + ", " + l + ")"
		default:
			return "", "", fmt.Errorf("membership in a %s is not translated yet", rt)
		}
		if op == "not in" {
			return "!(" + member + ")", "bool", nil
		}
		return member, "bool", nil
	}
	r, rt, err := t.expr(right, scope)
	if err != nil {
		return "", "", err
	}
	if lt == "none" || rt == "none" {
		return "", "", fmt.Errorf("comparing with None is only translated for a bool result")
	}
	if !comparable(lt, rt) {
		return "", "", fmt.Errorf("comparing %s with %s", lt, rt)
	}
	return "(" + l + " " + op + " " + r + ")", "bool", nil
}

func comparable(a, b string) bool {
	if a == b {
		return true
	}
	nums := map[string]bool{"int": true, "float64": true}
	return nums[a] && nums[b]
}

func (t *pyTranslator) binary(n *sitter.Node, scope map[string]string) (string, string, error) {
	left := n.ChildByFieldName("left")
	right := n.ChildByFieldName("right")
	op := t.text(n.ChildByFieldName("operator"))
	if left == nil || right == nil || op == "" {
		return "", "", fmt.Errorf("binary operator with an unexpected shape")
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
	case "+":
		if lt == "string" && rt == "string" {
			return "(" + l + " + " + r + ")", "string", nil
		}
		if lt == "int" && rt == "int" {
			return "(" + l + " + " + r + ")", "int", nil
		}
		if (lt == "float64" || rt == "float64") && comparable(lt, rt) {
			return "(float64(" + l + ") + float64(" + r + "))", "float64", nil
		}
		return "", "", fmt.Errorf("`+` on %s and %s", lt, rt)
	case "-", "*":
		if comparable(lt, rt) && lt != "string" {
			ty := "int"
			if lt == "float64" || rt == "float64" {
				ty = "float64"
			}
			return "(" + l + " " + op + " " + r + ")", ty, nil
		}
		return "", "", fmt.Errorf("`%s` on %s and %s", op, lt, rt)
	case "%":
		if lt == "int" && rt == "int" {
			return "(" + l + " % " + r + ")", "int", nil
		}
		return "", "", fmt.Errorf("`%%` on %s and %s (Python's string formatting is not translated yet)", lt, rt)
	case "/":
		// Python's `/` is true division: two ints give a float, and Go's `/` on ints truncates.
		if comparable(lt, rt) && lt != "string" {
			return "(float64(" + l + ") / float64(" + r + "))", "float64", nil
		}
		return "", "", fmt.Errorf("`/` on %s and %s", lt, rt)
	case "//":
		if lt == "int" && rt == "int" {
			return "(" + l + " / " + r + ")", "int", nil
		}
		return "", "", fmt.Errorf("`//` on %s and %s", lt, rt)
	}
	return "", "", fmt.Errorf("binary operator %q is not translated yet", op)
}

// call translates the Python calls the subset knows: len, the string methods, and re.fullmatch.
func (t *pyTranslator) call(n *sitter.Node, scope map[string]string) (string, string, error) {
	fn := n.ChildByFieldName("function")
	argNode := n.ChildByFieldName("arguments")
	var args []*sitter.Node
	if argNode != nil {
		for i := 0; i < int(argNode.NamedChildCount()); i++ {
			args = append(args, argNode.NamedChild(i))
		}
	}
	switch fn.Type() {
	case "identifier":
		name := t.text(fn)
		switch name {
		case "len":
			if len(args) != 1 {
				return "", "", fmt.Errorf("len takes one argument")
			}
			v, ty, err := t.expr(args[0], scope)
			if err != nil {
				return "", "", err
			}
			switch ty {
			case "string":
				// Python's len counts code points; Go's len counts bytes.
				t.imports["unicode/utf8"] = true
				return "utf8.RuneCountInString(" + v + ")", "int", nil
			case "set":
				return "len(" + v + ")", "int", nil
			}
			return "len(" + v + ")", "int", nil
		case "str":
			if len(args) == 1 {
				v, ty, err := t.expr(args[0], scope)
				if err != nil {
					return "", "", err
				}
				if ty == "string" {
					return v, "string", nil
				}
			}
		case "int":
			if len(args) == 1 {
				v, ty, err := t.expr(args[0], scope)
				if err != nil {
					return "", "", err
				}
				if ty == "int" {
					return v, "int", nil
				}
			}
		}
		// A call to another function in this file: its return type has to be known before the call's type is.
		// The first pass only has parameter names, so a call here is refused unless the callee has a type the
		// body itself pins down (a typed return). That is a gap, said plainly rather than guessed at.
		return "", "", fmt.Errorf("call to %s is not translated yet (same-file calls need a return-type pass)", name)

	case "attribute":
		obj := fn.ChildByFieldName("object")
		meth := t.text(fn.ChildByFieldName("attribute"))
		// re.fullmatch(pattern, s)
		if obj != nil && obj.Type() == "identifier" && t.text(obj) == "re" {
			if meth == "fullmatch" || meth == "match" || meth == "search" {
				if len(args) != 2 {
					return "", "", fmt.Errorf("re.%s takes two arguments", meth)
				}
				patNode := args[0]
				if patNode.Type() != "string" {
					return "", "", fmt.Errorf("re.%s with a non-literal pattern is not translated yet", meth)
				}
				pat, err := decodePyString(t.text(patNode))
				if err != nil {
					return "", "", err
				}
				value, _, err := t.expr(args[1], scope)
				if err != nil {
					return "", "", err
				}
				t.imports["regexp"] = true
				switch meth {
				case "fullmatch":
					return "regexp.MustCompile(" + GoStringLiteral(`\A`+pat+`\z`) + ").MatchString(" + value + ")", "bool", nil
				case "match":
					return "regexp.MustCompile(" + GoStringLiteral(`\A(?:`+pat+`)`) + ").MatchString(" + value + ")", "bool", nil
				default:
					return "regexp.MustCompile(" + GoStringLiteral(pat) + ").MatchString(" + value + ")", "bool", nil
				}
			}
		}
		if obj == nil {
			return "", "", fmt.Errorf("attribute call without an object")
		}
		recv, recvType, err := t.expr(obj, scope)
		if err != nil {
			return "", "", err
		}
		if recvType != "string" {
			return "", "", fmt.Errorf("method %s on a %s is not translated yet", meth, recvType)
		}
		var vals []string
		for _, a := range args {
			v, _, err := t.expr(a, scope)
			if err != nil {
				return "", "", err
			}
			vals = append(vals, v)
		}
		return t.pyMethod(meth, recv, vals, len(args))
	}
	return "", "", fmt.Errorf("call shape %s is not translated yet", fn.Type())
}

func (t *pyTranslator) pyMethod(meth, recv string, args []string, nargs int) (string, string, error) {
	t.imports["strings"] = true
	switch meth {
	case "strip":
		if nargs == 0 {
			return "strings.TrimSpace(" + recv + ")", "string", nil
		}
		if nargs == 1 {
			return "strings.Trim(" + recv + ", " + args[0] + ")", "string", nil
		}
	case "lstrip":
		if nargs == 0 {
			return "strings.TrimLeft(" + recv + ", \" \\t\\n\\r\\f\\v\")", "string", nil
		}
		return "strings.TrimLeft(" + recv + ", " + args[0] + ")", "string", nil
	case "rstrip":
		if nargs == 0 {
			return "strings.TrimRight(" + recv + ", \" \\t\\n\\r\\f\\v\")", "string", nil
		}
		return "strings.TrimRight(" + recv + ", " + args[0] + ")", "string", nil
	case "split":
		if nargs == 0 {
			// Python's split() with no separator splits on runs of whitespace and drops empty strings: Fields.
			return "strings.Fields(" + recv + ")", "[]string", nil
		}
		if args[0] == "nil" {
			if nargs == 1 {
				return "strings.Fields(" + recv + ")", "[]string", nil
			}
			return "", "", fmt.Errorf("split(None, n) is not translated yet")
		}
		if nargs == 1 {
			return "strings.Split(" + recv + ", " + args[0] + ")", "[]string", nil
		}
		return "", "", fmt.Errorf("split with maxsplit is not translated yet")
	case "replace":
		if nargs == 2 {
			return "strings.ReplaceAll(" + recv + ", " + args[0] + ", " + args[1] + ")", "string", nil
		}
		if nargs == 3 {
			return "strings.Replace(" + recv + ", " + args[0] + ", " + args[1] + ", " + args[2] + ")", "string", nil
		}
	case "startswith":
		if nargs == 1 {
			return "strings.HasPrefix(" + recv + ", " + args[0] + ")", "bool", nil
		}
	case "endswith":
		if nargs == 1 {
			return "strings.HasSuffix(" + recv + ", " + args[0] + ")", "bool", nil
		}
	case "lower", "casefold":
		return "strings.ToLower(" + recv + ")", "string", nil
	case "upper":
		return "strings.ToUpper(" + recv + ")", "string", nil
	case "count":
		if nargs == 1 {
			return "strings.Count(" + recv + ", " + args[0] + ")", "int", nil
		}
	case "find":
		if nargs == 1 {
			return "strings.Index(" + recv + ", " + args[0] + ")", "int", nil
		}
	case "isdigit", "isalpha", "isalnum", "isspace":
		return "", "", fmt.Errorf("string predicate %s is not translated yet", meth)
	case "join":
		// s.join(parts): Go's strings.Join takes the parts first.
		if nargs == 1 {
			return "strings.Join(" + args[0] + ", " + recv + ")", "string", nil
		}
	}
	return "", "", fmt.Errorf("string method %s with %d argument(s) is not translated yet", meth, nargs)
}

// listLiteral writes a list or tuple of strings as a Go slice.
func (t *pyTranslator) listLiteral(n *sitter.Node, scope map[string]string) (string, string, error) {
	var parts []string
	ty := ""
	for i := 0; i < int(n.NamedChildCount()); i++ {
		v, vt, err := t.expr(n.NamedChild(i), scope)
		if err != nil {
			return "", "", err
		}
		if ty == "" {
			ty = vt
		} else if ty != vt {
			return "", "", fmt.Errorf("a list mixing %s and %s", ty, vt)
		}
		parts = append(parts, v)
	}
	if ty == "" {
		ty = "string"
	}
	return "[]" + ty + "{" + strings.Join(parts, ", ") + "}", "list:" + ty, nil
}

// literalConst turns a module-level literal into a Go expression: a set of strings becomes a map, which is how
// membership is written in Go.
func (t *pyTranslator) literalConst(n *sitter.Node) (string, string, error) {
	switch n.Type() {
	case "set", "list", "tuple":
		var parts []string
		allStrings := true
		for i := 0; i < int(n.NamedChildCount()); i++ {
			v, ty, err := t.literalConst(n.NamedChild(i))
			if err != nil {
				return "", "", err
			}
			if ty != "string" {
				allStrings = false
			}
			parts = append(parts, v)
		}
		if allStrings {
			var kv []string
			for _, p := range parts {
				kv = append(kv, p+": true")
			}
			return "map[string]bool{" + strings.Join(kv, ", ") + "}", "set", nil
		}
		return "", "", fmt.Errorf("a collection of non-string values is not a module constant this writer handles")
	case "string":
		s, err := decodePyString(t.text(n))
		if err != nil {
			return "", "", err
		}
		return GoStringLiteral(s), "string", nil
	case "integer":
		return strings.ReplaceAll(strings.TrimSuffix(t.text(n), "L"), "_", ""), "int", nil
	case "float":
		return t.text(n), "float64", nil
	case "true":
		return "true", "bool", nil
	case "false":
		return "false", "bool", nil
	case "none":
		return "nil", "none", nil
	}
	return "", "", fmt.Errorf("module constant of kind %s is not translated yet", n.Type())
}

// decodePyString decodes a Python string literal: any quote style, an optional r prefix.
func decodePyString(text string) (string, error) {
	raw := false
	s := text
	for strings.HasPrefix(s, "r") || strings.HasPrefix(s, "R") || strings.HasPrefix(s, "u") || strings.HasPrefix(s, "U") {
		if s[0] == 'r' || s[0] == 'R' {
			raw = true
		}
		s = s[1:]
	}
	if strings.HasPrefix(s, "f") || strings.HasPrefix(s, "F") || strings.HasPrefix(s, "b") || strings.HasPrefix(s, "B") {
		return "", fmt.Errorf("a f-string or bytes literal is not translated yet")
	}
	quote := ""
	for _, q := range []string{`"""`, `'''`, `"`, `'`} {
		if strings.HasPrefix(s, q) && strings.HasSuffix(s, q) && len(s) >= 2*len(q) {
			quote = q
			break
		}
	}
	if quote == "" {
		return "", fmt.Errorf("not a string literal: %s", text)
	}
	body := s[len(quote) : len(s)-len(quote)]
	if raw {
		return body, nil
	}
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
		case '\'':
			b.WriteByte('\'')
		case '"':
			b.WriteByte('"')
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
			if i+4 >= len(body) {
				return "", fmt.Errorf("bad \\u escape")
			}
			v, err := strconv.ParseUint(body[i+1:i+5], 16, 32)
			if err != nil {
				return "", err
			}
			b.WriteRune(rune(v))
			i += 4
		case '\n':
			// A backslash-newline in a Python string is a line continuation.
		default:
			return "", fmt.Errorf("escape \\%c is not translated yet", body[i])
		}
	}
	return b.String(), nil
}
