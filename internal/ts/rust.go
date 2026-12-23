//go:build cgo

package ts

import (
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
)

// rsExports reads the public functions and methods of a Rust file.
//
// Two shapes matter and both are at the top level of a file:
//
//	fn helper() -> i64                 // private: not an export, a bridge cannot reach it
//	pub fn notice(name: &str) -> bool  // an export
//
//	impl OwnedBuildRoot {              // methods live inside an impl block
//	    pub fn check(&self, name: &str) -> bool
//	}
//
// A public method is an export whether or not it takes `&self`: `pub fn new(..) -> Row` is an associated
// function (no receiver) and `pub fn width(&self)` is a method. The difference shows up in the params —
// a `&self` method carries `self` — because the port has to decide who owns the struct before it can
// answer a method call.
func rsExports(root *sitter.Node, text func(*sitter.Node) string) []Fn {
	var out []Fn
	for i := 0; i < int(root.NamedChildCount()); i++ {
		n := root.NamedChild(i)
		switch n.Type() {
		case "function_item":
			fn := rsFn(n, text, "", false)
			if !fn.public {
				continue
			}
			rustBlockUnsupported(&fn)
			out = append(out, fn.Fn)
		case "impl_item":
			receiver := rsImplType(n, text)
			decl := n.ChildByFieldName("body")
			if decl == nil {
				continue
			}
			for j := 0; j < int(decl.NamedChildCount()); j++ {
				m := decl.NamedChild(j)
				if m.Type() != "function_item" {
					continue
				}
				method := rsFn(m, text, receiver, true)
				// An associated function (`pub fn new(...) -> Row`) takes no receiver and is still callable
				// from outside; a private one is not an export either way.
				if !method.public {
					continue
				}
				rustBlockUnsupported(&method)
				out = append(out, method.Fn)
			}
		}
	}
	if len(out) == 0 {
		return []Fn{}
	}
	return out
}

// rsFnResult carries the two facts a reader needs beyond Fn itself.
type rsFnResult struct {
	Fn
	public  bool
	hasSelf bool
}

func rsFn(n *sitter.Node, text func(*sitter.Node) string, receiver string, method bool) rsFnResult {
	name := text(n.ChildByFieldName("name"))
	out := rsFnResult{Fn: Fn{
		Name:     name,
		Line:     int(n.StartPoint().Row) + 1,
		EndLine:  int(n.EndPoint().Row) + 1,
		Method:   method,
		Receiver: receiver,
	}}
	for k := 0; k < int(n.NamedChildCount()); k++ {
		if n.NamedChild(k).Type() == "visibility_modifier" {
			out.public = true
		}
	}
	if n.HasError() {
		// Same rule as the other readers: a signature the parser only guessed at is not offered.
		out.Blocked = "sits inside a parse error: the parser recovered around it, so its signature is a guess"
	}
	if params := n.ChildByFieldName("parameters"); params != nil {
		for j := 0; j < int(params.NamedChildCount()); j++ {
			p := params.NamedChild(j)
			switch p.Type() {
			case "self_parameter":
				out.hasSelf = true
				out.Params = append(out.Params, Param{Name: "self", Type: receiver})
			case "parameter":
				param := Param{Type: "any"}
				if pat := p.ChildByFieldName("pattern"); pat != nil {
					param.Name = text(pat)
				}
				if t := p.ChildByFieldName("type"); t != nil {
					param.Type = rsType(text(t))
				}
				out.Params = append(out.Params, param)
			case "variadic_parameter":
				out.Params = append(out.Params, Param{Name: text(p), Type: "any", Rest: true})
			}
		}
	}
	if ret := n.ChildByFieldName("return_type"); ret != nil {
		out.Returns = rsType(text(ret))
	}
	// `panic!`, `unwrap()` and `expect()` are the lines where the original stops: each needs a recorded
	// failing case, the same way a `throw` does in the other dialects.
	if body := n.ChildByFieldName("body"); body != nil {
		var walk func(node *sitter.Node)
		walk = func(node *sitter.Node) {
			switch node.Type() {
			case "macro_invocation":
				head := text(node)
				if strings.HasPrefix(head, "panic!") || strings.HasPrefix(head, "unreachable!") ||
					strings.HasPrefix(head, "todo!") || strings.HasPrefix(head, "unimplemented!") {
					out.ThrowLines = append(out.ThrowLines, int(node.StartPoint().Row)+1)
				}
			case "call_expression":
				callee := ""
				if f := node.ChildByFieldName("function"); f != nil {
					callee = text(f)
				}
				if strings.HasSuffix(callee, ".unwrap") || strings.HasSuffix(callee, ".expect") {
					out.ThrowLines = append(out.ThrowLines, int(node.StartPoint().Row)+1)
				}
			}
			for i := 0; i < int(node.NamedChildCount()); i++ {
				walk(node.NamedChild(i))
			}
		}
		walk(body)
	}
	if len(out.Params) == 0 {
		out.Params = []Param{}
	}
	return out
}

// rsImplType answers the type an `impl` block is for: `impl OwnedBuildRoot` → "OwnedBuildRoot",
// `impl fmt::Display for Row` → "Row", `impl<T> Holder<T>` → "Holder<T>".
func rsImplType(n *sitter.Node, text func(*sitter.Node) string) string {
	for i := 0; i < int(n.NamedChildCount()); i++ {
		c := n.NamedChild(i)
		if c.Type() == "type_identifier" || c.Type() == "generic_type" || c.Type() == "scoped_type_identifier" {
			return text(c)
		}
	}
	return ""
}

// rsType drops the arrow and the reference marking so a plan reads `String`, not `-> String`.
//
// A reference is where Rust's ownership shows up in a signature: `&str` at the boundary can be a Go
// `string`, `&mut T` cannot. The type keeps its `&` so the reader of the plan sees which one it is.
func rsType(t string) string {
	t = strings.TrimSpace(t)
	t = strings.TrimPrefix(t, "->")
	t = strings.TrimSpace(t)
	if t == "" {
		return "any"
	}
	return t
}

// rustBlockUnsupported marks a Rust export the recorder cannot write a call for: a &self method, a
// parameter whose type has no literal writer, or a return type without a printer. They were planned as
// exports and then recorded zero cases, which failed gate later; the other typed readers block the same
// shapes.
func rustBlockUnsupported(r *rsFnResult) {
	if r.Blocked != "" {
		return
	}
	if r.hasSelf {
		r.Blocked = "takes &self: the port has to own the struct first, so the recorder skips it"
		return
	}
	for _, p := range r.Params {
		if !rustParamPrintable(p.Type) {
			r.Blocked = "has a parameter type the Rust recorder has no literal for (" + p.Type + ")"
			return
		}
	}
	if !rustReturnPrintable(r.Returns) {
		r.Blocked = "returns a type the recorder cannot print (" + r.Returns + ")"
	}
}

func rustParamPrintable(t string) bool {
	switch strings.TrimSpace(t) {
	case "bool", "char", "String", "&str", "&String", "&[u8]", "Vec<u8>", "&Vec<u8>",
		"i8", "i16", "i32", "i64", "i128", "isize", "u8", "u16", "u32", "u64", "u128", "usize",
		"f32", "f64":
		return true
	}
	return false
}

func rustReturnPrintable(t string) bool {
	t = strings.TrimSpace(t)
	if t == "" || t == "()" {
		return true
	}
	if strings.HasPrefix(t, "Result<") && strings.HasSuffix(t, ">") {
		inner := t[len("Result<") : len(t)-1]
		if i := strings.Index(inner, ","); i >= 0 {
			inner = inner[:i]
		}
		return rustValuePrintable(inner)
	}
	if strings.HasPrefix(t, "Option<") && strings.HasSuffix(t, ">") {
		return rustValuePrintable(t[len("Option<") : len(t)-1])
	}
	if strings.HasPrefix(t, "Vec<") && strings.HasSuffix(t, ">") {
		return rustVecElementPrintable(t[len("Vec<") : len(t)-1])
	}
	if strings.HasPrefix(t, "&'") {
		rest := strings.TrimPrefix(t, "&'")
		if i := strings.Index(rest, " "); i >= 0 {
			return rustReturnPrintable(strings.TrimSpace(rest[i+1:]))
		}
	}
	return rustParamPrintable(t)
}

// rustValuePrintable is the payload an Option or Result can carry. A Result nested in either has no
// printer in the recorder, while an Option inside an Option and Vecs of scalar values do.
func rustValuePrintable(t string) bool {
	t = strings.TrimSpace(t)
	if strings.HasPrefix(t, "Result<") && strings.HasSuffix(t, ">") {
		return false
	}
	if strings.HasPrefix(t, "Option<") && strings.HasSuffix(t, ">") {
		return rustValuePrintable(t[len("Option<") : len(t)-1])
	}
	if strings.HasPrefix(t, "Vec<") && strings.HasSuffix(t, ">") {
		return rustVecElementPrintable(t[len("Vec<") : len(t)-1])
	}
	return rustParamPrintable(t)
}

// rustVecElementPrintable mirrors the recorder's list helpers: elements are scalars or byte containers.
// Vec<u8> is itself a byte container, so Vec<Vec<u8>> works, while Vec<Option<T>> and Vec<Vec<T>> do not.
func rustVecElementPrintable(t string) bool {
	return rustParamPrintable(strings.TrimSpace(t))
}
