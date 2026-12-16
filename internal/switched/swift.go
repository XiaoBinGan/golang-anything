package switched

import (
	"fmt"
	"strings"
)

// swiftParamSpec is one parameter of a Swift declaration as written: external label, internal name, type.
type swiftParamSpec struct {
	Label string
	Name  string
	Type  string
}

// swiftDeclaration reads the parameter list and return type of a function declaration in text. It reports
// false when the declaration cannot be found, carries default values, or has a type the wrapper cannot convert.
func swiftDeclaration(text, fn string) ([]swiftParamSpec, string, bool) {
	marker := "func " + fn + "("
	i := strings.Index(text, marker)
	if i < 0 {
		return nil, "", false
	}
	open := i + len("func "+fn)
	depth := 0
	closeAt := -1
	for j := open; j < len(text); j++ {
		switch text[j] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				closeAt = j
			}
		}
		if closeAt >= 0 {
			break
		}
	}
	if closeAt < 0 {
		return nil, "", false
	}
	paramsText := text[open+1 : closeAt]
	rest := strings.TrimSpace(text[closeAt+1:])
	ret := "Void"
	if strings.HasPrefix(rest, "->") {
		rest = strings.TrimPrefix(rest, "->")
		end := strings.IndexAny(rest, "{\n")
		if end < 0 {
			return nil, "", false
		}
		ret = strings.TrimSpace(rest[:end])
	}
	if strings.Contains(paramsText, "=") {
		return nil, "", false
	}
	parts := swiftSplitCommas(paramsText)
	params := make([]swiftParamSpec, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		colon := strings.Index(part, ":")
		if colon < 0 {
			return nil, "", false
		}
		fields := strings.Fields(part[:colon])
		typ := strings.TrimSpace(part[colon+1:])
		if len(fields) == 0 || typ == "" {
			return nil, "", false
		}
		label, name := fields[0], fields[0]
		if len(fields) >= 2 {
			label, name = fields[0], fields[len(fields)-1]
		}
		params = append(params, swiftParamSpec{Label: label, Name: name, Type: typ})
	}
	return params, ret, true
}

func swiftSplitCommas(s string) []string {
	var out []string
	depth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(', '[', '<':
			depth++
		case ')', ']', '>':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	out = append(out, s[start:])
	return out
}

// swiftReturnExpr turns the text reply into the function's return type.
func swiftReturnExpr(ret string) (string, bool) {
	switch ret {
	case "Void", "":
		return "", true
	case "String":
		return "s", true
	case "Bool":
		return "s == \"true\"", true
	case "Character":
		return "Character(s)", true
	case "Int", "Int8", "Int16", "Int32", "Int64", "UInt", "UInt8", "UInt16", "UInt32", "UInt64",
		"Double", "Float", "CGFloat":
		return ret + "(s)!", true
	}
	return "", false
}

// swiftCheck verifies a Swift function can be wrapped, before its declaration is renamed.
func swiftCheck(text, fn string) error {
	if strings.Contains(text, "static func "+fn+"(") || strings.Contains(text, "class func "+fn+"(") {
		return fmt.Errorf("enable has no Swift takeover for type members yet: %s is a static/class func", fn)
	}
	params, ret, ok := swiftDeclaration(text, fn)
	_ = params
	if !ok {
		return fmt.Errorf("enable cannot wrap Swift function %s: unsupported or defaulted signature", fn)
	}
	if _, ok := swiftReturnExpr(ret); !ok {
		return fmt.Errorf("enable cannot convert the Swift return type %q of %s", ret, fn)
	}
	return nil
}

// renderSwift writes the takeover block for top-level Swift functions. It rebinds each renamed declaration
// to a wrapper that asks Port.swift (the tab protocol), the same way the Kotlin block does.
func renderSwift(opts Options, names []string, rel, text, name string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "// >>> golang-anything: %s is on. `golang-anything disable` removes this block.\n", name)
	wrap := javaWrappable(opts, names)
	fmt.Fprintf(&b, "// golang-anything renamed: %s\n", strings.Join(sortedCopy(wrap), " "))
	for _, fn := range sortedCopy(wrap) {
		params, ret, ok := swiftDeclaration(text, "__go_anything_original_"+fn)
		if !ok {
			continue
		}
		convert, ok := swiftReturnExpr(ret)
		if !ok {
			continue
		}
		decl := make([]string, len(params))
		callArgs := make([]string, len(params))
		for i, p := range params {
			switch p.Label {
			case "_":
				decl[i] = "_ " + p.Name + ": " + p.Type
			default:
				if p.Label == p.Name {
					decl[i] = p.Name + ": " + p.Type
				} else {
					decl[i] = p.Label + " " + p.Name + ": " + p.Type
				}
			}
			callArgs[i] = p.Name
		}
		visibility := ""
		if strings.Contains(text, "public func __go_anything_original_"+fn+"(") ||
			strings.Contains(text, "open func __go_anything_original_"+fn+"(") {
			visibility = "public "
		}
		sig := visibility + "func " + fn + "(" + strings.Join(decl, ", ") + ")"
		call := "Port.call(" + fmt.Sprintf("%q", fn) + ", [" + strings.Join(callArgs, ", ") + "])"
		if ret == "Void" || ret == "" {
			fmt.Fprintf(&b, "%s {\n    _ = %s\n}\n", sig, call)
		} else {
			fmt.Fprintf(&b, "%s -> %s {\n    let s = %s\n    return %s\n}\n", sig, ret, call, convert)
		}
	}
	fmt.Fprintf(&b, "// <<< golang-anything: %s\n", name)
	return b.String()
}
