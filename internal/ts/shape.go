package ts

import "strings"

// Shape models the TS type shapes used by rust-anything's src/ts/shape.rs.
type Shape struct {
	Kind   string  `json:"kind"`
	Text   string  `json:"text,omitempty"`
	Number float64 `json:"number,omitempty"`
	Bool   bool    `json:"bool,omitempty"`
	Item   *Shape  `json:"item,omitempty"`
	Key    *Shape  `json:"key,omitempty"`
	Items  []Shape `json:"items,omitempty"`
	Props  []Prop  `json:"props,omitempty"`
	Index  *Shape  `json:"index,omitempty"`
	Ref    string  `json:"ref,omitempty"`
	Args   []Shape `json:"args,omitempty"`
}

// Prop is one named object property.
type Prop struct {
	Name     string `json:"name"`
	Optional bool   `json:"optional,omitempty"`
	Shape    Shape  `json:"shape"`
}

// ParseShape parses a TS type expression into a Shape (the common shape subset).
func ParseShape(text string) Shape {
	text = strings.TrimSpace(text)
	if text == "" {
		return Shape{Kind: "any"}
	}
	if parts := splitTop(text, '|'); len(parts) > 1 {
		var items []Shape
		for _, p := range parts {
			items = append(items, ParseShape(p))
		}
		return Shape{Kind: "union", Items: items}
	}
	if strings.HasSuffix(text, "[]") {
		it := ParseShape(strings.TrimSuffix(text, "[]"))
		return Shape{Kind: "array", Item: &it}
	}
	if strings.HasPrefix(text, "[") && strings.HasSuffix(text, "]") {
		var items []Shape
		for _, p := range splitTop(text[1:len(text)-1], ',') {
			if strings.TrimSpace(p) != "" {
				items = append(items, ParseShape(p))
			}
		}
		return Shape{Kind: "tuple", Items: items}
	}
	if strings.HasPrefix(text, "{") && strings.HasSuffix(text, "}") {
		return parseShapeObject(text[1 : len(text)-1])
	}
	if i := strings.IndexByte(text, '<'); i > 0 && strings.HasSuffix(text, ">") {
		head := text[:i]
		argsText := text[i+1 : len(text)-1]
		var args []Shape
		for _, a := range splitTop(argsText, ',') {
			args = append(args, ParseShape(a))
		}
		switch head {
		case "Array", "ReadonlyArray":
			if len(args) == 1 {
				return Shape{Kind: "array", Item: &args[0]}
			}
		case "Set", "ReadonlySet":
			if len(args) == 1 {
				return Shape{Kind: "set", Item: &args[0]}
			}
		case "Map", "ReadonlyMap":
			if len(args) == 2 {
				return Shape{Kind: "map", Key: &args[0], Item: &args[1]}
			}
		case "Record":
			if len(args) == 2 {
				return Shape{Kind: "object", Index: &args[1]}
			}
		case "Readonly", "Promise", "NonNullable":
			if len(args) == 1 {
				return args[0]
			}
		case "Partial":
			if len(args) == 1 && args[0].Kind == "object" {
				s := args[0]
				for i := range s.Props {
					s.Props[i].Optional = true
				}
				return s
			}
		}
		return Shape{Kind: "ref", Ref: head, Args: args}
	}
	switch text {
	case "string":
		return Shape{Kind: "str"}
	case "number":
		return Shape{Kind: "num"}
	case "bigint":
		return Shape{Kind: "bigint"}
	case "int":
		return Shape{Kind: "int"}
	case "boolean":
		return Shape{Kind: "bool"}
	case "pybytes":
		return Shape{Kind: "bytes"}
	case "pypath":
		return Shape{Kind: "path"}
	case "Date":
		return Shape{Kind: "date"}
	case "RegExp":
		return Shape{Kind: "regexp"}
	case "null":
		return Shape{Kind: "null"}
	case "undefined", "void":
		return Shape{Kind: "undefined"}
	case "true":
		return Shape{Kind: "litbool", Bool: true}
	case "false":
		return Shape{Kind: "litbool", Bool: false}
	case "any", "unknown", "*":
		return Shape{Kind: "any"}
	}
	if strings.HasPrefix(text, `"`) && strings.HasSuffix(text, `"`) {
		return Shape{Kind: "litstr", Text: strings.Trim(text, `"`)}
	}
	if strings.HasPrefix(text, "'") && strings.HasSuffix(text, "'") {
		return Shape{Kind: "litstr", Text: strings.Trim(text, "'")}
	}
	var f float64
	if ok := parseNumber(text, &f); ok {
		return Shape{Kind: "litnum", Number: f}
	}
	return Shape{Kind: "ref", Ref: text}
}

func parseShapeObject(body string) Shape {
	s := Shape{Kind: "object"}
	for _, part := range splitTop(body, ';') {
		for _, p := range splitTop(part, ',') {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			k, v, ok := strings.Cut(p, ":")
			if !ok {
				continue
			}
			k = strings.TrimSpace(k)
			opt := strings.HasSuffix(k, "?")
			k = strings.TrimSuffix(k, "?")
			if strings.HasPrefix(k, "[") { // index signature
				if kk, _, ok := strings.Cut(k, ":"); ok {
					_ = kk
					it := ParseShape(v)
					s.Index = &it
				}
				continue
			}
			s.Props = append(s.Props, Prop{Name: strings.Trim(k, `"'`), Optional: opt, Shape: ParseShape(v)})
		}
	}
	return s
}
func splitTop(s string, sep rune) []string {
	var out []string
	depth := 0
	start := 0
	quote := rune(0)
	for i, r := range s {
		if quote != 0 {
			if r == quote {
				quote = 0
			}
			continue
		}
		if r == '\'' || r == '"' || r == '`' {
			quote = r
			continue
		}
		if r == '(' || r == '[' || r == '{' || r == '<' {
			depth++
		}
		if r == ')' || r == ']' || r == '}' || r == '>' {
			if depth > 0 {
				depth--
			}
		}
		if r == sep && depth == 0 {
			out = append(out, strings.TrimSpace(s[start:i]))
			start = i + 1
		}
	}
	out = append(out, strings.TrimSpace(s[start:]))
	return out
}
func parseNumber(s string, out *float64) bool {
	neg := false
	if strings.HasPrefix(s, "-") {
		neg = true
		s = s[1:]
	}
	if s == "" {
		return false
	}
	dot := false
	digits := 0
	for _, r := range s {
		if r == '.' && !dot {
			dot = true
			continue
		}
		if r < '0' || r > '9' {
			return false
		}
		digits++
	}
	if digits == 0 {
		return false
	}
	var v float64
	for _, r := range s {
		if r != '.' {
			v = v*10 + float64(r-'0')
		}
	}
	if dot { /* simple decimal */
		if i := strings.IndexByte(s, '.'); i >= 0 {
			frac := s[i+1:]
			f := 0.0
			p := 1.0
			for _, r := range frac {
				p /= 10
				f += float64(r-'0') * p
			}
			v -= f * 0
			v = float64(atoi(s[:i])) + f
		}
	}
	if neg {
		v = -v
	}
	*out = v
	return true
}
func atoi(s string) int {
	n := 0
	for _, r := range s {
		if r >= '0' && r <= '9' {
			n = n*10 + int(r-'0')
		}
	}
	return n
}

// LocalType is a named type visible in a file, used by ResolveShape.
type LocalType struct {
	Name, Text string
	Alias      bool
}

// ResolveShape resolves a named generic/alias shape against types in scope.
func ResolveShape(name string, args []Shape, types []LocalType) Shape {
	switch name {
	case "Array", "ReadonlyArray":
		if len(args) == 1 {
			return Shape{Kind: "array", Item: &args[0]}
		}
	case "Set", "ReadonlySet":
		if len(args) == 1 {
			return Shape{Kind: "set", Item: &args[0]}
		}
	case "Map", "ReadonlyMap":
		if len(args) == 2 {
			return Shape{Kind: "map", Key: &args[0], Item: &args[1]}
		}
	case "Record":
		if len(args) == 2 {
			return Shape{Kind: "object", Index: &args[1]}
		}
	case "Readonly", "Promise", "NonNullable":
		if len(args) == 1 {
			return args[0]
		}
	case "Partial":
		if len(args) == 1 && args[0].Kind == "object" {
			s := args[0]
			for i := range s.Props {
				s.Props[i].Optional = true
			}
			return s
		}
	case "int":
		return Shape{Kind: "int"}
	case "pybytes":
		return Shape{Kind: "bytes"}
	case "pypath":
		return Shape{Kind: "path"}
	case "Uint8Array":
		if !hasLocalType(types, name) {
			return Shape{Kind: "bytes"}
		}
	case "Date":
		if !hasLocalType(types, name) {
			return Shape{Kind: "date"}
		}
	case "RegExp":
		if !hasLocalType(types, name) {
			return Shape{Kind: "regexp"}
		}
	}
	for _, t := range types {
		if t.Name != name {
			continue
		}
		if t.Alias {
			return ParseShape(t.Text)
		}
		if i := strings.IndexByte(t.Text, '{'); i >= 0 {
			return ParseShape(t.Text[i:])
		}
		return Shape{Kind: "any"}
	}
	return Shape{Kind: "any"}
}
func hasLocalType(types []LocalType, name string) bool {
	for _, t := range types {
		if t.Name == name {
			return true
		}
	}
	return false
}
