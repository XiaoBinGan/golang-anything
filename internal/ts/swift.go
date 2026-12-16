//go:build cgo

package ts

import (
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
)

// swiftExports reads the callable surface of a Swift file: public free functions and public static funcs inside
// a type. Instance methods need an object the bridge cannot build, so they are skipped the way Java and C# do.
func swiftExports(root *sitter.Node, text func(*sitter.Node) string) []Fn {
	var out []Fn
	var walk func(n *sitter.Node, receiver string)
	walk = func(n *sitter.Node, receiver string) {
		for i := 0; i < int(n.NamedChildCount()); i++ {
			child := n.NamedChild(i)
			switch child.Type() {
			case "class_declaration", "struct_declaration", "enum_declaration", "extension_declaration":
				name := ""
				for j := 0; j < int(child.NamedChildCount()); j++ {
					c := child.NamedChild(j)
					if c.Type() == "type_identifier" {
						name = text(c)
						break
					}
				}
				for j := 0; j < int(child.NamedChildCount()); j++ {
					c := child.NamedChild(j)
					if c.Type() == "class_body" || c.Type() == "enum_class_body" {
						walk(c, name)
					}
				}
			case "function_declaration":
				fn, ok := swiftFn(child, text)
				if !ok {
					continue
				}
				if receiver != "" {
					if !fn.Method {
						continue
					}
					fn.Receiver = receiver
				} else if fn.Method {
					continue
				}
				// Arrays and custom classes have no literal the Swift recorder writes; the same blocking the
				// typed languages use keeps one unsupported export from producing zero cases and a failing gate.
				blockUnsupportedTypes(&fn)
				if fn.Returns == "" && fn.Blocked == "" {
					fn.Blocked = "returns Void: the recorder prints a value per call, so a void function stays in the original"
				}
				out = append(out, fn)
			}
		}
	}
	walk(root, "")
	return out
}

func swiftFn(n *sitter.Node, text func(*sitter.Node) string) (Fn, bool) {
	fn := Fn{Line: int(n.StartPoint().Row) + 1, EndLine: int(n.EndPoint().Row) + 1}
	public := false
	optional := false
	for i := 0; i < int(n.NamedChildCount()); i++ {
		c := n.NamedChild(i)
		switch c.Type() {
		case "modifiers":
			for _, w := range strings.Fields(text(c)) {
				switch w {
				case "public", "open":
					public = true
				case "static", "class":
					// `class func` is a type-level func too; the modifier is spelled `class` in Swift.
					fn.Method = true
				}
			}
		case "simple_identifier":
			if fn.Name == "" {
				fn.Name = text(c)
			}
		case "parameter":
			if strings.Contains(text(c), "?") {
				// `s: String?` — swiftType strips the ?, but the recorder's printers print plain values,
				// not Optionals, so the export is blocked below with a reason that says optional.
				optional = true
			}
			if p, ok := swiftParam(c, text); ok {
				fn.Params = append(fn.Params, p)
			}
		case "user_type":
			fn.Returns = swiftType(text(c))
		case "optional_type":
			fn.Returns = swiftType(text(c))
			optional = true
		case "type_parameters":
			fn.Generic = true
		case "function_body":
			fn.EndLine = int(c.EndPoint().Row) + 1
		}
	}
	if !public || fn.Name == "" {
		return Fn{}, false
	}
	if optional && fn.Blocked == "" {
		fn.Blocked = "uses an optional type (String?/Int?): the recorder prints plain values, not Optionals"
	}
	return fn, true
}

func swiftParam(n *sitter.Node, text func(*sitter.Node) string) (Param, bool) {
	t := strings.TrimSpace(text(n))
	colon := strings.LastIndex(t, ":")
	if colon < 0 {
		return Param{}, false
	}
	label := strings.TrimSpace(t[:colon])
	typ := strings.TrimSpace(t[colon+1:])
	if typ == "" {
		return Param{}, false
	}
	name := ""
	external := ""
	parts := strings.Fields(label)
	if len(parts) == 1 {
		external, name = parts[0], parts[0]
	} else if len(parts) >= 2 {
		external, name = parts[0], parts[len(parts)-1]
	}
	if name == "_" || name == "" {
		name = "arg"
	}
	if external == "" {
		external = "_"
	}
	return Param{Name: name, Type: swiftType(typ), Label: external}, true
}

// swiftType narrows Swift's spellings to the recorder dialects.
func swiftType(t string) string {
	t = strings.TrimSpace(t)
	t = strings.TrimSuffix(strings.TrimSuffix(t, "?"), "!")
	if i := strings.Index(t, "<"); i > 0 {
		t = t[:i]
	}
	switch t {
	case "Int":
		return "int"
	case "Int64":
		return "long"
	case "Int32":
		return "int"
	case "Int16":
		return "short"
	case "Int8":
		return "sbyte"
	case "UInt":
		return "uint"
	case "UInt64":
		return "ulong"
	case "UInt32":
		return "uint"
	case "UInt16":
		return "ushort"
	case "UInt8":
		return "byte"
	case "Double", "CGFloat":
		return "float"
	case "Float":
		return "float32"
	case "Bool":
		return "boolean"
	case "String":
		return "String"
	case "Character":
		return "char"
	}
	return "any"
}
