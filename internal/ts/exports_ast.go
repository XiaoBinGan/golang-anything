//go:build cgo

package ts

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode"

	sitter "github.com/smacker/go-tree-sitter"
)

type exportTree struct {
	parser *sitter.Parser
	tree   *sitter.Tree
	root   *sitter.Node
	src    []byte
	path   string
	// nodeAliases maps local names imported or destructured from `process` to their module name.
	nodeAliases map[string]string
}

func newExportTree(path, source string) (*exportTree, error) {
	lang, ok := LangOf(path)
	if !ok || lang == Go {
		lang = TypeScript
	}
	grammar := language(lang)
	if grammar == nil {
		grammar = language(TypeScript)
	}
	p := sitter.NewParser()
	p.SetLanguage(grammar)
	src := []byte(source)
	tree, err := p.ParseCtx(context.Background(), nil, src)
	if err != nil {
		p.Close()
		return nil, err
	}
	t := &exportTree{parser: p, tree: tree, root: tree.RootNode(), src: src, path: path}
	t.nodeAliases = t.processAliases()
	return t, nil
}

func (t *exportTree) Close() {
	if t.tree != nil {
		t.tree.Close()
	}
	if t.parser != nil {
		t.parser.Close()
	}
}

func (t *exportTree) text(n *sitter.Node) string {
	if n == nil {
		return ""
	}
	return n.Content(t.src)
}

func (t *exportTree) line(n *sitter.Node) uint32 {
	if n == nil {
		return 0
	}
	return n.StartPoint().Row + 1
}

// ---- AST primitives -------------------------------------------------------

func walkAll(n *sitter.Node, fn func(*sitter.Node)) {
	if n == nil {
		return
	}
	fn(n)
	for i := 0; i < int(n.NamedChildCount()); i++ {
		walkAll(n.NamedChild(i), fn)
	}
}

func directNamed(n *sitter.Node, types ...string) *sitter.Node {
	if n == nil {
		return nil
	}
	for i := 0; i < int(n.NamedChildCount()); i++ {
		c := n.NamedChild(i)
		for _, want := range types {
			if c.Type() == want {
				return c
			}
		}
	}
	return nil
}

func hasToken(n *sitter.Node, token string) bool {
	if n == nil {
		return false
	}
	for i := 0; i < int(n.ChildCount()); i++ {
		if n.Child(i).Type() == token {
			return true
		}
	}
	return false
}

func innerExpr(n *sitter.Node) *sitter.Node {
	for n != nil {
		switch n.Type() {
		case "parenthesized_expression", "as_expression", "satisfies_expression", "non_null_expression":
			var next *sitter.Node
			for i := 0; i < int(n.NamedChildCount()); i++ {
				c := n.NamedChild(i)
				if c.Type() == "type_annotation" || c.Type() == "type_identifier" || c.Type() == "predefined_type" {
					continue
				}
				next = c
				break
			}
			if next == nil {
				return n
			}
			n = next
		default:
			return n
		}
	}
	return nil
}

func isIdentifierNode(n *sitter.Node) bool {
	if n == nil {
		return false
	}
	return n.Type() == "identifier" || n.Type() == "shorthand_property_identifier"
}

func (t *exportTree) moduleName(n *sitter.Node) string {
	if n == nil {
		return ""
	}
	if n.Type() == "string" {
		return t.stringValue(n)
	}
	return t.text(n)
}

func (t *exportTree) identifierName(n *sitter.Node) string {
	if isIdentifierNode(n) {
		return t.text(n)
	}
	return ""
}

func (t *exportTree) stringValue(n *sitter.Node) string {
	if n == nil {
		return ""
	}
	if n.Type() != "string" && n.Type() != "template_string" {
		return ""
	}
	s := t.text(n)
	if len(s) >= 2 {
		quote := s[0]
		if s[len(s)-1] == quote {
			s = s[1 : len(s)-1]
		}
	}
	replacer := strings.NewReplacer(`\\`, `\`, `\'`, `'`, `\"`, `"`, `\n`, "\n", `\t`, "\t", `\r`, "\r")
	return replacer.Replace(s)
}

func (t *exportTree) propertyName(n *sitter.Node) string {
	if n == nil {
		return ""
	}
	switch n.Type() {
	case "property_identifier", "identifier", "private_property_identifier", "shorthand_property_identifier":
		return t.text(n)
	case "string":
		return t.stringValue(n)
	case "number":
		return t.text(n)
	}
	return ""
}

func (t *exportTree) typeAnnotationText(n *sitter.Node) string {
	if n == nil {
		return ""
	}
	s := strings.TrimSpace(t.text(n))
	s = strings.TrimSpace(strings.TrimPrefix(s, ":"))
	return s
}

func (t *exportTree) firstStringChild(n *sitter.Node, field string) string {
	if n == nil {
		return ""
	}
	c := n.ChildByFieldName(field)
	if c == nil {
		for i := 0; i < int(n.NamedChildCount()); i++ {
			if n.NamedChild(i).Type() == "string" {
				c = n.NamedChild(i)
				break
			}
		}
	}
	return t.stringValue(c)
}

func exportIsTypeOnly(stmt *sitter.Node) bool {
	if stmt == nil {
		return false
	}
	for i := 0; i < int(stmt.ChildCount()); i++ {
		c := stmt.Child(i)
		if c.Type() == "export" {
			continue
		}
		if c.Type() == "type" {
			return true
		}
		if c.Type() == "ERROR" && c.NamedChildCount() > 0 && c.NamedChild(0).Type() == "type" {
			return true
		}
		// The first meaningful token decides: `export type` is type-only; `export {` is not.
		if c.Type() != "default" {
			return false
		}
	}
	return false
}

func specIsTypeOnly(spec *sitter.Node) bool {
	if spec == nil {
		return false
	}
	for i := 0; i < int(spec.ChildCount()); i++ {
		c := spec.Child(i)
		if c.Type() == "type" {
			return true
		}
		if c.Type() == "identifier" || c.Type() == "string" {
			return false
		}
	}
	return false
}

func (t *exportTree) declarationNode(stmt *sitter.Node) *sitter.Node {
	if stmt == nil {
		return nil
	}
	if n := stmt.ChildByFieldName("declaration"); n != nil {
		return n
	}
	for i := 0; i < int(stmt.NamedChildCount()); i++ {
		c := stmt.NamedChild(i)
		switch c.Type() {
		case "function_declaration", "generator_function_declaration", "function_signature",
			"class_declaration", "lexical_declaration", "variable_declaration",
			"interface_declaration", "type_alias_declaration":
			return c
		}
	}
	return nil
}

func (t *exportTree) defaultValue(stmt *sitter.Node) *sitter.Node {
	if stmt == nil || !hasToken(stmt, "default") {
		return nil
	}
	if n := stmt.ChildByFieldName("value"); n != nil {
		return n
	}
	for i := 0; i < int(stmt.NamedChildCount()); i++ {
		c := stmt.NamedChild(i)
		if c.Type() == "export_clause" || c.Type() == "namespace_export" {
			continue
		}
		return c
	}
	return nil
}

// ---- function metadata ----------------------------------------------------

func isFunctionNode(n *sitter.Node) bool {
	if n == nil {
		return false
	}
	switch n.Type() {
	case "function_declaration", "generator_function_declaration", "function_signature",
		"function_expression", "generator_function", "arrow_function", "method_definition":
		return true
	}
	return false
}

func isFunctionValue(n *sitter.Node) bool {
	if n == nil {
		return false
	}
	switch n.Type() {
	case "arrow_function", "function_expression", "generator_function", "method_definition":
		return true
	}
	return false
}

func isThisNode(n *sitter.Node) bool {
	n = innerExpr(n)
	return n != nil && n.Type() == "this"
}

func isClassNode(n *sitter.Node) bool {
	if n == nil {
		return false
	}
	switch n.Type() {
	case "class_declaration", "class", "class_expression":
		return true
	}
	return false
}

func isNonArrowFunction(n *sitter.Node) bool {
	if n == nil || n.Type() == "arrow_function" {
		return false
	}
	return isFunctionNode(n)
}

func functionBody(n *sitter.Node) *sitter.Node {
	if n == nil {
		return nil
	}
	body := n.ChildByFieldName("body")
	if body != nil && body.Type() == "statement_block" {
		return body
	}
	for i := 0; i < int(n.NamedChildCount()); i++ {
		if c := n.NamedChild(i); c.Type() == "statement_block" {
			return c
		}
	}
	return nil
}

func functionName(t *exportTree, n *sitter.Node) string {
	if n == nil {
		return ""
	}
	if name := n.ChildByFieldName("name"); name != nil {
		return t.text(name)
	}
	return ""
}

func isAsyncFunction(n *sitter.Node) bool {
	return n != nil && hasToken(n, "async")
}

func isGeneratorFunction(n *sitter.Node) bool {
	if n == nil {
		return false
	}
	if n.Type() == "generator_function_declaration" || n.Type() == "generator_function" {
		return true
	}
	return hasToken(n, "*")
}

func (t *exportTree) paramsOf(fn *sitter.Node, doc *JsDoc) []Param {
	params := fn.ChildByFieldName("parameters")
	if params == nil {
		return []Param{}
	}
	out := make([]Param, 0, params.NamedChildCount())
	for i := 0; i < int(params.NamedChildCount()); i++ {
		p := params.NamedChild(i)
		pattern := p.ChildByFieldName("pattern")
		initializer := p.ChildByFieldName("value")
		if p.Type() == "assignment_pattern" {
			// JavaScript's grammar spells `name = value` as an assignment_pattern with left/right,
			// where TypeScript wraps it in a required_parameter with pattern/value.
			if pattern == nil {
				pattern = p.ChildByFieldName("left")
			}
			if initializer == nil {
				initializer = p.ChildByFieldName("right")
			}
		}
		if pattern == nil {
			switch p.Type() {
			case "rest_pattern", "identifier":
				pattern = p
			default:
				for j := 0; j < int(p.NamedChildCount()); j++ {
					c := p.NamedChild(j)
					if c.Type() == "identifier" || c.Type() == "rest_pattern" ||
						c.Type() == "object_pattern" || c.Type() == "array_pattern" {
						pattern = c
						break
					}
				}
			}
		}
		name := t.bindingName(pattern)
		if name == "" {
			name = fmt.Sprintf("arg%d", i)
		}
		var tag *ParamTag
		if doc != nil {
			tag = doc.Param(name)
		}
		typeNode := p.ChildByFieldName("type")
		rest := pattern != nil && pattern.Type() == "rest_pattern"

		typ := ""
		if typeNode != nil {
			typ = t.typeAnnotationText(typeNode)
		} else if tag != nil && tag.TSType != "" {
			typ = tag.TSType
		} else if !rest && initializer != nil {
			typ = inferredDefaultType(initializer)
		}
		if typ == "" {
			typ = "unknown"
		}

		optional := p.Type() == "optional_parameter" || initializer != nil
		if typeNode == nil && tag != nil && tag.Optional {
			optional = true
		}
		if rest {
			optional = true
		}
		param := Param{Name: name, Type: typ, Optional: optional, Rest: rest}
		if initializer != nil {
			param.Default = strings.TrimSpace(t.text(initializer))
		}
		out = append(out, param)
	}
	return out
}

func (t *exportTree) bindingName(p *sitter.Node) string {
	if p == nil {
		return ""
	}
	if p.Type() == "identifier" {
		return t.text(p)
	}
	if p.Type() == "rest_pattern" {
		for i := 0; i < int(p.NamedChildCount()); i++ {
			if n := t.bindingName(p.NamedChild(i)); n != "" {
				return n
			}
		}
	}
	return ""
}

func inferredDefaultType(n *sitter.Node) string {
	if n == nil {
		return "unknown"
	}
	switch n.Type() {
	case "true", "false":
		return "boolean"
	case "number":
		return "number"
	case "string", "template_string":
		return "string"
	case "unary_expression":
		if n.NamedChildCount() == 1 && n.NamedChild(0).Type() == "number" {
			return "number"
		}
	}
	return "unknown"
}

func anyRest(params []Param) bool {
	for _, p := range params {
		if p.Rest {
			return true
		}
	}
	return false
}

func (t *exportTree) functionTypeParams(fn *sitter.Node) []string {
	if fn == nil {
		return nil
	}
	tp := fn.ChildByFieldName("type_parameters")
	if tp == nil {
		tp = directNamed(fn, "type_parameters")
	}
	if tp == nil {
		return nil
	}
	body := strings.TrimSpace(t.text(tp))
	body = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(body, "<"), ">"))
	if body == "" {
		return nil
	}
	parts := splitTopLevel(body, ',')
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func splitTopLevel(s string, sep rune) []string {
	var out []string
	depth := 0
	start := 0
	for i, r := range s {
		switch r {
		case '<', '(', '[', '{':
			depth++
		case '>', ')', ']', '}':
			if depth > 0 {
				depth--
			}
		default:
			if r == sep && depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	out = append(out, s[start:])
	return out
}

func usesInstanceofCode(code string) bool {
	for _, word := range strings.FieldsFunc(code, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '$')
	}) {
		if word == "instanceof" {
			return true
		}
	}
	return false
}

func hasValueReturn(body *sitter.Node) bool {
	found := false
	walkOwnScope(body, func(n *sitter.Node) {
		if found || n.Type() != "return_statement" {
			return
		}
		for i := 0; i < int(n.NamedChildCount()); i++ {
			if n.NamedChild(i).Type() != "comment" {
				found = true
				return
			}
		}
	})
	return found
}

// walkOwnScope visits n without entering nested functions or class bodies. It is used for
// questions about the surrounding function's own return value and `this`.
func walkOwnScope(n *sitter.Node, fn func(*sitter.Node)) {
	if n == nil {
		return
	}
	walkOwnScopeRoot(n, false, fn)
}

func walkOwnScopeRoot(n *sitter.Node, root bool, fn func(*sitter.Node)) {
	if n == nil {
		return
	}
	if !root {
		if isNonArrowFunction(n) {
			return
		}
		if n.Type() == "arrow_function" {
			// Arrows do not own `this` or their own return value, but their body is still a
			// nested function scope: do not let callback returns decide the outer result.
			return
		}
		if isClassNode(n) {
			return
		}
	}
	fn(n)
	for i := 0; i < int(n.NamedChildCount()); i++ {
		walkOwnScopeRoot(n.NamedChild(i), false, fn)
	}
}

func (t *exportTree) functionReturns(fn *sitter.Node, doc *JsDoc, body *sitter.Node) string {
	ret := fn.ChildByFieldName("return_type")
	if ret != nil {
		return t.typeAnnotationText(ret)
	}
	if doc != nil && doc.Returns != "" {
		return doc.Returns
	}
	return "unknown"
}

// paramPatterns returns the binding pattern of each parameter, in the same order as paramsOf.
func paramPatterns(params *sitter.Node) []*sitter.Node {
	if params == nil {
		return nil
	}
	out := make([]*sitter.Node, 0, params.NamedChildCount())
	for i := 0; i < int(params.NamedChildCount()); i++ {
		p := params.NamedChild(i)
		pattern := p.ChildByFieldName("pattern")
		if p.Type() == "assignment_pattern" {
			if pattern == nil {
				pattern = p.ChildByFieldName("left")
			}
		}
		if pattern == nil {
			switch p.Type() {
			case "rest_pattern", "identifier":
				pattern = p
			default:
				for j := 0; j < int(p.NamedChildCount()); j++ {
					c := p.NamedChild(j)
					if c.Type() == "identifier" || c.Type() == "rest_pattern" ||
						c.Type() == "object_pattern" || c.Type() == "array_pattern" {
						pattern = c
						break
					}
				}
			}
		}
		out = append(out, pattern)
	}
	return out
}

// patternBindingNames lists the identifiers a destructuring pattern binds, in source order.
func (t *exportTree) patternBindingNames(n *sitter.Node) []string {
	var out []string
	var walk func(*sitter.Node)
	walk = func(x *sitter.Node) {
		if x == nil {
			return
		}
		if x.Type() == "identifier" || x.Type() == "shorthand_property_identifier_pattern" {
			out = append(out, t.text(x))
			return
		}
		for i := 0; i < int(x.NamedChildCount()); i++ {
			walk(x.NamedChild(i))
		}
	}
	walk(n)
	return out
}

// patternRestCopies records bindings that own a shallow copy: `{...copy}` and `[...copy]`.
func (t *exportTree) patternRestCopies(n *sitter.Node, out *[]string) {
	if n == nil {
		return
	}
	if n.Type() == "rest_pattern" && n.NamedChildCount() > 0 && n.NamedChild(0).Type() == "identifier" {
		*out = append(*out, t.text(n.NamedChild(0)))
		return
	}
	for i := 0; i < int(n.NamedChildCount()); i++ {
		t.patternRestCopies(n.NamedChild(i), out)
	}
}

func (t *exportTree) effectNames(params []Param, bindings *sitter.Node) []string {
	names := make([]string, 0, len(params)+2)
	for _, p := range params {
		names = append(names, p.Name)
	}
	for _, name := range []string{"process", "os"} {
		if !containsString(names, name) && bindsName(bindings, t.src, name) {
			names = append(names, name)
		}
	}
	return names
}

func (t *exportTree) effectBlocker(params []Param, bindings *sitter.Node, code string) string {
	names := t.effectNames(params, bindings)
	var untyped []string
	for _, p := range params {
		if p.Type == "unknown" && !p.Rest {
			untyped = append(untyped, p.Name)
		}
	}
	if why := tsCalledParam(untyped, code); why != "" {
		return why
	}
	return tsFunctionReason(names, code)
}

// observedFnEffects reports in-place changes of the wire parameters and standard output writes.
// A destructured parameter is reported once, by its wire name, when any binding it owns changes.
func (t *exportTree) observedFnEffects(params []Param, bindings *sitter.Node, code string) ([]string, bool) {
	patterns := paramPatterns(bindings)
	// The rest parameter is not one of the formal parameter items upstream: when every item is
	// a plain identifier the simple path covers it too, and the complex path ignores it.
	simple := len(patterns) == len(params)
	if simple {
		for _, p := range patterns {
			if p == nil || (p.Type() != "identifier" && p.Type() != "rest_pattern") {
				simple = false
				break
			}
		}
	}
	if simple {
		return t.observedEffects(params, code)
	}
	var copies, names, owners []string
	for i, p := range params {
		if i >= len(patterns) || patterns[i] == nil || patterns[i].Type() == "rest_pattern" {
			continue
		}
		t.patternRestCopies(patterns[i], &copies)
		switch p.Type {
		case "string", "number", "boolean", "bigint":
			continue
		}
		for _, binding := range t.patternBindingNames(patterns[i]) {
			names = append(names, binding)
			owners = append(owners, p.Name)
		}
	}
	mutates, prints := tsObserved(names, code, copies)
	var out []string
	for i, binding := range names {
		owner := owners[i]
		if (len(out) == 0 || out[len(out)-1] != owner) && containsString(mutates, binding) {
			out = append(out, owner)
		}
	}
	if out == nil {
		out = []string{}
	}
	return out, prints
}

func (t *exportTree) observedEffects(params []Param, code string) ([]string, bool) {
	names := make([]string, 0, len(params))
	for _, p := range params {
		switch p.Type {
		case "string", "number", "boolean", "bigint":
			continue
		}
		names = append(names, p.Name)
	}
	mutates, prints := tsObserved(names, code, nil)
	if mutates == nil {
		mutates = []string{}
	}
	return mutates, prints
}

// processAliases mirrors the file's imports and local destructuring of `process`, so
// process.emitWarning is recognized through `import { emitWarning as warn } from 'process'`.
func (t *exportTree) processAliases() map[string]string {
	out := map[string]string{}
	isProcess := func(name string) bool { return name == "process" || name == "node:process" }
	addImports := func(stmt *sitter.Node) {
		if hasToken(stmt, "type") || exportIsTypeOnly(stmt) {
			// `import type` has no runtime binding. A named `type` specifier is checked below.
			if !strings.Contains(t.text(stmt), "import {") {
				return
			}
		}
		from := t.firstStringChild(stmt, "source")
		if !isProcess(from) {
			return
		}
		clause := directNamed(stmt, "import_clause")
		if clause == nil {
			return
		}
		for i := 0; i < int(clause.NamedChildCount()); i++ {
			part := clause.NamedChild(i)
			switch part.Type() {
			case "identifier":
				out[t.text(part)] = "process"
			case "namespace_import":
				for j := 0; j < int(part.NamedChildCount()); j++ {
					if id := part.NamedChild(j); id.Type() == "identifier" {
						out[t.text(id)] = "process"
					}
				}
			case "named_imports":
				for j := 0; j < int(part.NamedChildCount()); j++ {
					spec := part.NamedChild(j)
					if spec.Type() != "import_specifier" {
						continue
					}
					if hasToken(spec, "type") {
						continue
					}
					nameNode := spec.ChildByFieldName("name")
					if nameNode == nil {
						continue
					}
					imported := t.text(nameNode)
					local := imported
					if alias := spec.ChildByFieldName("alias"); alias != nil {
						local = t.text(alias)
					}
					switch imported {
					case "emitWarning":
						out[local] = "process.emitWarning"
					case "default":
						out[local] = "process"
					}
				}
			}
		}
	}
	addDecl := func(decl *sitter.Node) {
		if decl == nil {
			return
		}
		for i := 0; i < int(decl.NamedChildCount()); i++ {
			d := decl.NamedChild(i)
			if d.Type() != "variable_declarator" {
				continue
			}
			init := d.ChildByFieldName("value")
			pattern := d.ChildByFieldName("name")
			if init == nil || pattern == nil {
				continue
			}
			fromProcess := false
			callInit := false
			switch init.Type() {
			case "identifier":
				fromProcess = t.text(init) == "process"
			case "call_expression":
				fn := init.ChildByFieldName("function")
				args := directNamed(init, "arguments")
				if fn != nil && t.text(fn) == "require" && args != nil && args.NamedChildCount() > 0 {
					arg := args.NamedChild(0)
					fromProcess = arg.Type() == "string" && isProcess(t.stringValue(arg))
					callInit = true
				}
			}
			if !fromProcess {
				continue
			}
			switch pattern.Type() {
			case "identifier":
				if callInit {
					out[t.text(pattern)] = "process"
				}
			case "object_pattern":
				var visit func(*sitter.Node)
				visit = func(p *sitter.Node) {
					if p == nil {
						return
					}
					switch p.Type() {
					case "pair_pattern":
						key := p.ChildByFieldName("key")
						value := p.ChildByFieldName("value")
						if key != nil && t.text(key) == "emitWarning" {
							if names := t.patternBindingNames(value); len(names) > 0 {
								out[names[0]] = "process.emitWarning"
							}
						}
					case "shorthand_property_identifier_pattern":
						if t.text(p) == "emitWarning" {
							out["emitWarning"] = "process.emitWarning"
						}
					case "object_assignment_pattern":
						left := p.ChildByFieldName("left")
						if left != nil && t.text(left) == "emitWarning" {
							out["emitWarning"] = "process.emitWarning"
						}
					default:
						for j := 0; j < int(p.NamedChildCount()); j++ {
							visit(p.NamedChild(j))
						}
					}
				}
				visit(pattern)
			}
		}
	}
	for i := 0; i < int(t.root.NamedChildCount()); i++ {
		stmt := t.root.NamedChild(i)
		switch stmt.Type() {
		case "import_statement":
			addImports(stmt)
		case "lexical_declaration", "variable_declaration":
			addDecl(stmt)
		case "export_statement":
			if decl := t.declarationNode(stmt); decl != nil {
				if decl.Type() == "lexical_declaration" || decl.Type() == "variable_declaration" {
					addDecl(decl)
				}
			}
		}
	}
	return out
}

func (t *exportTree) functionEntry(fn *sitter.Node, doc *JsDoc, exported string) *ExportedFn {
	name := exported
	if name == "" {
		name = functionName(t, fn)
	}
	if name == "" {
		return nil
	}
	params := t.paramsOf(fn, doc)
	body := functionBody(fn)
	generator := isGeneratorFunction(fn)
	returns := t.functionReturns(fn, doc, body)
	if returns == "unknown" && body != nil && !generator && !hasValueReturn(body) {
		returns = "void"
	}
	code := t.text(fn)
	blocker := ""
	if anyRest(params) {
		blocker = "takes a rest parameter"
	} else if body != nil {
		blocker = t.effectBlocker(params, fn.ChildByFieldName("parameters"), code)
	}
	mutates, prints := t.observedFnEffects(params, fn.ChildByFieldName("parameters"), code)
	return &ExportedFn{
		Name:           name,
		File:           t.path,
		Line:           t.line(fn),
		Params:         params,
		Returns:        returns,
		IsAsync:        isAsyncFunction(fn),
		IsGenerator:    generator,
		TypeParams:     t.functionTypeParams(fn),
		UsesInstanceof: usesInstanceofCode(code),
		Blocker:        blocker,
		Mutates:        mutates,
		Prints:         prints,
		Warnings:       tsPortWarnings(code, t.nodeAliases),
	}
}

func (t *exportTree) expressionFnEntry(localName string, init *sitter.Node, doc *JsDoc, exported *string) *ExportedFn {
	if !isFunctionValue(init) {
		return nil
	}
	name := localName
	if exported != nil && *exported != "" {
		name = *exported
	}
	if name == "" {
		return nil
	}
	if init.Type() == "method_definition" {
		if hasToken(init, "get") || hasToken(init, "set") || hasToken(init, "static") {
			return nil
		}
	}
	params := t.paramsOf(init, doc)
	body := functionBody(init)
	generator := isGeneratorFunction(init)
	returns := t.functionReturns(init, doc, body)
	blockBody := body != nil
	if init.Type() != "arrow_function" && init.Type() != "function_expression" &&
		init.Type() != "generator_function" && init.Type() != "method_definition" {
		blockBody = true
	}
	if returns == "unknown" && blockBody && !generator && !hasValueReturn(body) {
		returns = "void"
	}
	code := t.text(init)
	blocker := ""
	if anyRest(params) {
		blocker = "takes a rest parameter"
	} else {
		blocker = t.effectBlocker(params, init.ChildByFieldName("parameters"), code)
	}
	mutates, prints := t.observedFnEffects(params, init.ChildByFieldName("parameters"), code)
	return &ExportedFn{
		Name:           name,
		File:           t.path,
		Line:           t.line(init),
		Params:         params,
		Returns:        returns,
		IsAsync:        isAsyncFunction(init),
		IsGenerator:    generator,
		TypeParams:     t.functionTypeParams(init),
		UsesInstanceof: usesInstanceofCode(code),
		Blocker:        blocker,
		Mutates:        mutates,
		Prints:         prints,
		Warnings:       tsPortWarnings(code, t.nodeAliases),
	}
}

type localDecl struct {
	kind string // "function" or "variable"
	node *sitter.Node
	doc  *JsDoc
}

func (t *exportTree) topLocals() map[string]localDecl {
	out := map[string]localDecl{}
	for i := 0; i < int(t.root.NamedChildCount()); i++ {
		stmt := t.root.NamedChild(i)
		doc := LeadingJSDoc(string(t.src), int(stmt.StartByte()))
		switch stmt.Type() {
		case "function_declaration", "generator_function_declaration", "function_signature":
			name := functionName(t, stmt)
			if name != "" && functionBody(stmt) != nil {
				out[name] = localDecl{kind: "function", node: stmt, doc: doc}
			}
		case "lexical_declaration", "variable_declaration":
			for j := 0; j < int(stmt.NamedChildCount()); j++ {
				d := stmt.NamedChild(j)
				if d.Type() != "variable_declarator" {
					continue
				}
				name := t.identifierName(d.ChildByFieldName("name"))
				if name != "" {
					out[name] = localDecl{kind: "variable", node: d, doc: doc}
				}
			}
		}
	}
	return out
}

func (t *exportTree) declaratorEntry(d *sitter.Node, doc *JsDoc, localName, exported string) *ExportedFn {
	init := d.ChildByFieldName("value")
	if init == nil {
		return nil
	}
	var exp *string
	if exported != "" {
		exp = &exported
	}
	return t.expressionFnEntry(localName, init, doc, exp)
}

// ---- exported functions ---------------------------------------------------

func exportedFunctionsImpl(path, source string) []ExportedFn {
	return tsFunctions(path, source, false)
}

func declaredFunctionsImpl(path, source string) []ExportedFn {
	return tsFunctions(path, source, true)
}

func tsFunctions(path, source string, declarations bool) []ExportedFn {
	tree, err := newExportTree(path, source)
	if err != nil {
		return nil
	}
	defer tree.Close()
	locals := tree.topLocals()
	var out []ExportedFn
	type listedExport struct{ local, exported string }
	var listed []listedExport

	for i := 0; i < int(tree.root.NamedChildCount()); i++ {
		stmt := tree.root.NamedChild(i)
		if stmt.Type() != "export_statement" || exportIsTypeOnly(stmt) {
			continue
		}
		doc := LeadingJSDoc(source, int(stmt.StartByte()))
		defaultExport := hasToken(stmt, "default")
		decl := tree.declarationNode(stmt)
		clause := directNamed(stmt, "export_clause")
		sourcePath := tree.firstStringChild(stmt, "source")

		if decl != nil {
			switch decl.Type() {
			case "function_declaration", "generator_function_declaration", "function_signature":
				bodyPresent := functionBody(decl) != nil
				if bodyPresent != !declarations {
					continue
				}
				exported := ""
				if defaultExport {
					exported = "default"
				}
				if e := tree.functionEntry(decl, doc, exported); e != nil {
					out = append(out, *e)
				}
			case "lexical_declaration", "variable_declaration":
				if declarations {
					continue
				}
				for j := 0; j < int(decl.NamedChildCount()); j++ {
					d := decl.NamedChild(j)
					if d.Type() != "variable_declarator" {
						continue
					}
					name := tree.identifierName(d.ChildByFieldName("name"))
					if name == "" {
						continue
					}
					if e := tree.declaratorEntry(d, doc, name, ""); e != nil {
						out = append(out, *e)
					}
				}
			}
		}

		if !declarations && defaultExport && decl == nil {
			if val := tree.defaultValue(stmt); val != nil && isFunctionValue(val) {
				if e := tree.expressionFnEntry("default", val, doc, strPtr("default")); e != nil {
					out = append(out, *e)
				}
			}
		}

		if !declarations && clause != nil && sourcePath == "" {
			for j := 0; j < int(clause.NamedChildCount()); j++ {
				spec := clause.NamedChild(j)
				if spec.Type() != "export_specifier" || specIsTypeOnly(spec) {
					continue
				}
				local := tree.moduleName(spec.ChildByFieldName("name"))
				exported := local
				if alias := spec.ChildByFieldName("alias"); alias != nil {
					exported = tree.text(alias)
				}
				if local != "" && exported != "" {
					listed = append(listed, listedExport{local: local, exported: exported})
				}
			}
		}
	}

	for _, spec := range listed {
		local, ok := locals[spec.local]
		if !ok {
			continue
		}
		switch local.kind {
		case "function":
			if e := tree.functionEntry(local.node, local.doc, spec.exported); e != nil {
				out = append(out, *e)
			}
		case "variable":
			if e := tree.declaratorEntry(local.node, local.doc, spec.local, spec.exported); e != nil {
				out = append(out, *e)
			}
		}
	}

	if !declarations {
		for _, e := range tree.commonJSOf() {
			var fn *ExportedFn
			if id := tree.identifierName(e.value); id != "" {
				local, ok := locals[id]
				if !ok {
					continue
				}
				switch local.kind {
				case "function":
					fn = tree.functionEntry(local.node, local.doc, e.name)
					if fn != nil && fn.Blocker == "" && tree.functionUsesThis(local.node) {
						fn.Blocker = "uses `this`, the object it is called on"
					}
				case "variable":
					fn = tree.declaratorEntry(local.node, local.doc, id, e.name)
					if fn != nil && fn.Blocker == "" {
						init := local.node.ChildByFieldName("value")
						if tree.expressionUsesThis(init) {
							fn.Blocker = "uses `this`, the object it is called on"
						}
					}
				}
			} else {
				doc := LeadingJSDoc(source, int(e.at))
				fn = tree.expressionFnEntry(e.name, e.value, doc, strPtr(e.name))
				if fn != nil && fn.Blocker == "" && tree.expressionUsesThis(e.value) {
					fn.Blocker = "uses `this`, the object it is called on"
				}
			}
			if fn != nil {
				fn.WholeModule = e.whole
				out = append(out, *fn)
			}
		}
	}

	for i := range out {
		if out[i].Blocker == "" && !jsIdentifierName(out[i].Name) {
			out[i].Blocker = "its export name is not a JavaScript identifier"
		}
		// This last pass mirrors upstream's js_only_reason, which lets every signature and
		// source blocker win and then keeps an export that returns nothing unless a changed
		// argument or standard output lets the recorder observe what it did.
		out[i].Blocker = tsUnobservedBlocker(out[i].Blocker, out[i].Returns, out[i].Mutates, out[i].Prints)
	}
	return out
}

func strPtr(s string) *string { return &s }

// ---- re-exports, local types, export/local maps --------------------------

type importOrigin struct {
	from string
	name string
}

func (t *exportTree) importClause(stmt *sitter.Node) *sitter.Node {
	if stmt == nil {
		return nil
	}
	if n := stmt.ChildByFieldName("import_clause"); n != nil {
		return n
	}
	return directNamed(stmt, "import_clause")
}

func reexportsImpl(path, source string) []ReExport {
	tree, err := newExportTree(path, source)
	if err != nil {
		return nil
	}
	defer tree.Close()
	imported := map[string]importOrigin{}
	var out []ReExport
	for i := 0; i < int(tree.root.NamedChildCount()); i++ {
		stmt := tree.root.NamedChild(i)
		switch stmt.Type() {
		case "import_statement":
			from := tree.firstStringChild(stmt, "source")
			if from == "" || hasToken(stmt, "type") {
				continue
			}
			clause := tree.importClause(stmt)
			if clause == nil {
				continue
			}
			for j := 0; j < int(clause.NamedChildCount()); j++ {
				c := clause.NamedChild(j)
				switch c.Type() {
				case "identifier":
					imported[tree.text(c)] = importOrigin{from: from, name: "default"}
				case "named_imports":
					for k := 0; k < int(c.NamedChildCount()); k++ {
						spec := c.NamedChild(k)
						if spec.Type() != "import_specifier" || specIsTypeOnly(spec) {
							continue
						}
						name := tree.moduleName(spec.ChildByFieldName("name"))
						local := name
						if alias := spec.ChildByFieldName("alias"); alias != nil {
							local = tree.text(alias)
						}
						if name != "" && local != "" {
							imported[local] = importOrigin{from: from, name: name}
						}
					}
				}
			}
		case "export_statement":
			if exportIsTypeOnly(stmt) {
				continue
			}
			from := tree.firstStringChild(stmt, "source")
			clause := directNamed(stmt, "export_clause")
			if from != "" {
				if clause != nil {
					var names [][2]string
					for j := 0; j < int(clause.NamedChildCount()); j++ {
						spec := clause.NamedChild(j)
						if spec.Type() != "export_specifier" || specIsTypeOnly(spec) {
							continue
						}
						local := tree.moduleName(spec.ChildByFieldName("name"))
						exported := local
						if alias := spec.ChildByFieldName("alias"); alias != nil {
							exported = tree.text(alias)
						}
						if local != "" && exported != "" {
							names = append(names, [2]string{local, exported})
						}
					}
					if len(names) > 0 {
						out = append(out, ReExport{Kind: "named", From: from, Names: names})
					}
				} else if hasToken(stmt, "*") && directNamed(stmt, "namespace_export") == nil {
					out = append(out, ReExport{Kind: "all", From: from})
				}
				continue
			}
			if clause != nil {
				for j := 0; j < int(clause.NamedChildCount()); j++ {
					spec := clause.NamedChild(j)
					if spec.Type() != "export_specifier" || specIsTypeOnly(spec) {
						continue
					}
					local := tree.moduleName(spec.ChildByFieldName("name"))
					exported := local
					if alias := spec.ChildByFieldName("alias"); alias != nil {
						exported = tree.text(alias)
					}
					if origin, ok := imported[local]; ok && exported != "" {
						out = append(out, ReExport{Kind: "named", From: origin.from, Names: [][2]string{{origin.name, exported}}})
					}
				}
			}
		}
	}
	return out
}

func localTypesImpl(path, source string) []LocalType {
	tree, err := newExportTree(path, source)
	if err != nil {
		return nil
	}
	defer tree.Close()
	var out []LocalType
	for i := 0; i < int(tree.root.NamedChildCount()); i++ {
		stmt := tree.root.NamedChild(i)
		decl := stmt
		if stmt.Type() == "export_statement" {
			decl = tree.declarationNode(stmt)
		}
		if decl == nil {
			continue
		}
		switch decl.Type() {
		case "interface_declaration":
			name := tree.text(decl.ChildByFieldName("name"))
			if name != "" {
				out = append(out, LocalType{Name: name, Text: strings.TrimSpace(tree.text(decl)), Alias: false})
			}
		case "type_alias_declaration":
			name := tree.text(decl.ChildByFieldName("name"))
			value := decl.ChildByFieldName("value")
			if name != "" && value != nil {
				out = append(out, LocalType{
					Name:  name,
					Text:  strings.TrimSpace(tree.text(value)),
					Alias: decl.ChildByFieldName("type_parameters") == nil && directNamed(decl, "type_parameters") == nil,
				})
			}
		}
	}
	return out
}

// ---- CommonJS -------------------------------------------------------------

func isCommonJSImpl(path, source string) bool {
	if !strings.Contains(source, "exports") {
		return false
	}
	tree, err := newExportTree(path, source)
	if err != nil {
		return false
	}
	defer tree.Close()
	for i := 0; i < int(tree.root.NamedChildCount()); i++ {
		stmt := tree.root.NamedChild(i)
		if stmt.Type() != "expression_statement" || stmt.NamedChildCount() == 0 {
			continue
		}
		value := innerExpr(stmt.NamedChild(0))
		for value != nil && value.Type() == "assignment_expression" {
			if _, ok := tree.commonJSTarget(value.ChildByFieldName("left")); ok {
				return true
			}
			value = innerExpr(value.ChildByFieldName("right"))
		}
	}
	return false
}

func commonJSLocalsImpl(path, source string) [][2]string {
	tree, err := newExportTree(path, source)
	if err != nil {
		return nil
	}
	defer tree.Close()
	var out [][2]string
	for _, e := range tree.commonJSOf() {
		if id := tree.identifierName(e.value); id != "" {
			out = append(out, [2]string{e.name, id})
		}
	}
	return out
}

func exportLocalsImpl(path, source string) [][2]string {
	tree, err := newExportTree(path, source)
	if err != nil {
		return nil
	}
	defer tree.Close()
	out := tree.commonJSLocals()
	for i := 0; i < int(tree.root.NamedChildCount()); i++ {
		stmt := tree.root.NamedChild(i)
		if stmt.Type() != "export_statement" || exportIsTypeOnly(stmt) {
			continue
		}
		from := tree.firstStringChild(stmt, "source")
		clause := directNamed(stmt, "export_clause")
		if clause != nil && from == "" {
			for j := 0; j < int(clause.NamedChildCount()); j++ {
				spec := clause.NamedChild(j)
				if spec.Type() != "export_specifier" || specIsTypeOnly(spec) {
					continue
				}
				local := tree.moduleName(spec.ChildByFieldName("name"))
				exported := local
				if alias := spec.ChildByFieldName("alias"); alias != nil {
					exported = tree.text(alias)
				}
				if local != "" && exported != "" {
					out = append(out, [2]string{exported, local})
				}
			}
		}
		decl := tree.declarationNode(stmt)
		if decl != nil {
			switch decl.Type() {
			case "function_declaration", "generator_function_declaration", "function_signature":
				if id := functionName(tree, decl); id != "" && !hasToken(stmt, "default") {
					out = append(out, [2]string{id, id})
				}
			}
		}
		if hasToken(stmt, "default") {
			if decl != nil && (decl.Type() == "function_declaration" || decl.Type() == "generator_function_declaration" || decl.Type() == "function_signature") {
				if id := functionName(tree, decl); id != "" {
					out = append(out, [2]string{"default", id})
				}
			} else if val := innerExpr(tree.defaultValue(stmt)); isIdentifierNode(val) {
				out = append(out, [2]string{"default", tree.text(val)})
			}
		}
	}
	return out
}

func (t *exportTree) commonJSLocals() [][2]string {
	var out [][2]string
	for _, e := range t.commonJSOf() {
		if id := t.identifierName(e.value); id != "" {
			out = append(out, [2]string{e.name, id})
		}
	}
	return out
}

type cjsTargetInfo struct {
	whole bool
	name  string
}

type cjsExport struct {
	name  string
	value *sitter.Node
	at    uint32
	whole bool
}

func (t *exportTree) isModuleExports(n *sitter.Node) bool {
	n = innerExpr(n)
	if n == nil || n.Type() != "member_expression" {
		return false
	}
	return t.propertyName(n.ChildByFieldName("property")) == "exports" &&
		t.identifierName(innerExpr(n.ChildByFieldName("object"))) == "module"
}

func (t *exportTree) isExports(n *sitter.Node) bool {
	n = innerExpr(n)
	if t.isModuleExports(n) {
		return true
	}
	return t.identifierName(n) == "exports"
}

func (t *exportTree) isTheExportsName(n *sitter.Node) bool {
	return t.identifierName(innerExpr(n)) == "exports"
}

func (t *exportTree) fillsExports(value *sitter.Node) bool {
	value = innerExpr(value)
	if value == nil || value.Type() != "call_expression" {
		return false
	}
	callee := value.ChildByFieldName("function")
	if callee == nil {
		for i := 0; i < int(value.NamedChildCount()); i++ {
			if value.NamedChild(i).Type() == "member_expression" {
				callee = value.NamedChild(i)
				break
			}
		}
	}
	if callee == nil || callee.Type() != "member_expression" ||
		t.identifierName(innerExpr(callee.ChildByFieldName("object"))) != "Object" ||
		t.propertyName(callee.ChildByFieldName("property")) != "assign" {
		return false
	}
	args := value.ChildByFieldName("arguments")
	if args == nil {
		for i := 0; i < int(value.NamedChildCount()); i++ {
			if value.NamedChild(i).Type() == "arguments" {
				args = value.NamedChild(i)
				break
			}
		}
	}
	if args == nil || args.NamedChildCount() == 0 {
		return false
	}
	return t.isExports(args.NamedChild(0))
}

func (t *exportTree) namesExports(value *sitter.Node) bool {
	found := false
	walkAll(value, func(n *sitter.Node) {
		if n.Type() == "identifier" && (t.text(n) == "exports" || t.text(n) == "module") {
			found = true
		}
	})
	return found
}

func (t *exportTree) commonJSTarget(left *sitter.Node) (cjsTargetInfo, bool) {
	left = innerExpr(left)
	if left == nil {
		return cjsTargetInfo{}, false
	}
	switch left.Type() {
	case "member_expression":
		prop := t.propertyName(left.ChildByFieldName("property"))
		obj := left.ChildByFieldName("object")
		if prop == "exports" && t.identifierName(innerExpr(obj)) == "module" {
			return cjsTargetInfo{whole: true}, true
		}
		if t.isExports(obj) && prop != "" {
			return cjsTargetInfo{name: prop}, true
		}
	case "subscript_expression":
		obj := left.ChildByFieldName("object")
		if obj == nil {
			for i := 0; i < int(left.NamedChildCount()); i++ {
				if left.NamedChild(i).Type() == "identifier" || left.NamedChild(i).Type() == "member_expression" {
					obj = left.NamedChild(i)
					break
				}
			}
		}
		index := left.ChildByFieldName("index")
		if index == nil {
			for i := int(left.NamedChildCount()) - 1; i >= 0; i-- {
				if c := left.NamedChild(i); c.Type() == "string" {
					index = c
					break
				}
			}
		}
		if t.isExports(obj) && index != nil && index.Type() == "string" {
			if name := t.stringValue(index); name != "" {
				return cjsTargetInfo{name: name}, true
			}
		}
	}
	return cjsTargetInfo{}, false
}

func (t *exportTree) throughExports(left *sitter.Node) bool {
	left = innerExpr(left)
	if left == nil || (left.Type() != "member_expression" && left.Type() != "subscript_expression") {
		return false
	}
	return t.identifierName(innerExpr(left.ChildByFieldName("object"))) == "exports"
}

func (t *exportTree) assignName(out *[]cjsExport, name string, value *sitter.Node, at uint32) bool {
	for _, e := range *out {
		if e.whole && e.name == name {
			return false
		}
	}
	kept := (*out)[:0]
	for _, e := range *out {
		if e.name != name {
			kept = append(kept, e)
		}
	}
	*out = append(kept, cjsExport{name: name, value: value, at: at})
	return true
}

func (t *exportTree) assignObject(out *[]cjsExport, object *sitter.Node) {
	if object == nil || object.Type() != "object" {
		return
	}
	hasSpread := false
	for i := 0; i < int(object.NamedChildCount()); i++ {
		if object.NamedChild(i).Type() == "spread_element" {
			hasSpread = true
			break
		}
	}
	if !hasSpread {
		*out = (*out)[:0]
	}
	for i := 0; i < int(object.NamedChildCount()); i++ {
		prop := object.NamedChild(i)
		var name string
		var value *sitter.Node
		switch prop.Type() {
		case "pair":
			name = t.propertyName(prop.ChildByFieldName("key"))
			value = innerExpr(prop.ChildByFieldName("value"))
			if value == nil || name == "" {
				continue
			}
		case "method_definition":
			name = t.propertyName(prop.ChildByFieldName("name"))
			if name == "" {
				continue
			}
			value = prop
			// Remove an earlier value even when this property is a getter or setter, matching
			// the upstream object walk which retains before checking the property kind.
			t.removeCJSName(out, name)
			if hasToken(prop, "get") || hasToken(prop, "set") {
				continue
			}
			*out = append(*out, cjsExport{name: name, value: value, at: prop.StartByte()})
			continue
		case "shorthand_property_identifier":
			name = t.propertyName(prop)
			value = prop
			if name == "" {
				continue
			}
		default:
			continue
		}
		t.removeCJSName(out, name)
		*out = append(*out, cjsExport{name: name, value: value, at: prop.StartByte()})
	}
}

func (t *exportTree) removeCJSName(out *[]cjsExport, name string) {
	kept := (*out)[:0]
	for _, e := range *out {
		if e.name != name {
			kept = append(kept, e)
		}
	}
	*out = kept
}

func (t *exportTree) assignCommonJS(out *[]cjsExport, expression *sitter.Node, attached *bool) {
	type target struct {
		info cjsTargetInfo
		at   uint32
	}
	var targets []target
	whole := false
	again := false
	value := innerExpr(expression)
	for value != nil && value.Type() == "assignment_expression" {
		left := value.ChildByFieldName("left")
		right := value.ChildByFieldName("right")
		if left == nil || right == nil {
			return
		}
		op := strings.TrimSpace(t.textRange(left.EndByte(), right.StartByte()))
		if op != "=" {
			return
		}
		info, ok := t.commonJSTarget(left)
		if ok && info.whole {
			whole = true
		}
		if left.Type() == "identifier" && t.text(left) == "exports" {
			again = true
		}
		if *attached || !t.throughExports(left) {
			if ok {
				targets = append(targets, target{info: info, at: value.StartByte()})
			}
		}
		value = innerExpr(right)
	}
	if value == nil {
		return
	}
	same := t.isExports(value) || t.fillsExports(value)
	if whole && !same {
		*attached = again
	} else if whole && t.isTheExportsName(value) {
		*attached = true
	} else if again {
		*attached = whole || t.isModuleExports(value) || (*attached && same)
	}
	for _, target := range targets {
		if target.info.whole {
			if t.isExports(value) {
				continue
			}
			switch value.Type() {
			case "object":
				t.assignObject(out, value)
			case "identifier", "function_expression", "arrow_function", "class", "class_expression":
				*out = (*out)[:0]
				*out = append(*out, cjsExport{name: "default", value: value, at: target.at, whole: true})
			default:
				if t.namesExports(value) {
					kept := (*out)[:0]
					for _, e := range *out {
						if e.name != "default" {
							kept = append(kept, e)
						}
					}
					*out = kept
				} else {
					*out = (*out)[:0]
				}
				*out = append(*out, cjsExport{name: "default", value: value, at: target.at, whole: true})
			}
			continue
		}
		if target.info.name == "" {
			continue
		}
		t.assignName(out, target.info.name, value, target.at)
	}
}

func (t *exportTree) textRange(start, end uint32) string {
	if int(start) < 0 || int(end) > len(t.src) || start > end {
		return ""
	}
	return string(t.src[start:end])
}

func (t *exportTree) objectNamed(name string) *sitter.Node {
	for i := 0; i < int(t.root.NamedChildCount()); i++ {
		stmt := t.root.NamedChild(i)
		if stmt.Type() != "lexical_declaration" && stmt.Type() != "variable_declaration" {
			continue
		}
		for j := 0; j < int(stmt.NamedChildCount()); j++ {
			d := stmt.NamedChild(j)
			if d.Type() != "variable_declarator" || t.identifierName(d.ChildByFieldName("name")) != name {
				continue
			}
			init := innerExpr(d.ChildByFieldName("value"))
			if init != nil && init.Type() == "object" {
				return init
			}
		}
	}
	return nil
}

func (t *exportTree) propertyOf(left *sitter.Node, name string) (string, bool) {
	left = innerExpr(left)
	if left == nil {
		return "", false
	}
	var key string
	switch left.Type() {
	case "member_expression":
		if t.identifierName(innerExpr(left.ChildByFieldName("object"))) != name {
			return "", false
		}
		key = t.propertyName(left.ChildByFieldName("property"))
	case "subscript_expression":
		if t.identifierName(innerExpr(left.ChildByFieldName("object"))) != name {
			return "", false
		}
		index := left.ChildByFieldName("index")
		if index == nil || index.Type() != "string" {
			return "", false
		}
		key = t.stringValue(index)
	default:
		return "", false
	}
	if key == "" || key == "prototype" {
		return "", false
	}
	return key, true
}

func (t *exportTree) commonJSOf() []cjsExport {
	out := []cjsExport{}
	attached := true
	for i := 0; i < int(t.root.NamedChildCount()); i++ {
		stmt := t.root.NamedChild(i)
		if stmt.Type() == "expression_statement" && stmt.NamedChildCount() > 0 {
			t.assignCommonJS(&out, stmt.NamedChild(0), &attached)
		}
	}
	local := ""
	for _, e := range out {
		if e.whole {
			if id := t.identifierName(e.value); id != "" {
				local = id
				break
			}
		}
	}
	if local == "" {
		return out
	}
	object := t.objectNamed(local)
	var whole, writes []cjsExport
	for _, e := range out {
		if e.whole {
			whole = append(whole, e)
		} else {
			writes = append(writes, e)
		}
	}
	out = out[:0]
	if object != nil {
		t.assignObject(&out, object)
	} else {
		out = append(out, whole...)
	}
	for i := 0; i < int(t.root.NamedChildCount()); i++ {
		stmt := t.root.NamedChild(i)
		if stmt.Type() != "expression_statement" || stmt.NamedChildCount() == 0 {
			continue
		}
		value := innerExpr(stmt.NamedChild(0))
		type writeName struct {
			name string
			at   uint32
		}
		var names []writeName
		for value != nil && value.Type() == "assignment_expression" {
			left := value.ChildByFieldName("left")
			if n, ok := t.propertyOf(left, local); ok {
				names = append(names, writeName{name: n, at: value.StartByte()})
			}
			value = innerExpr(value.ChildByFieldName("right"))
		}
		if value == nil {
			continue
		}
		for _, n := range names {
			writes = append(writes, cjsExport{name: n.name, value: value, at: n.at})
		}
	}
	sort.SliceStable(writes, func(i, j int) bool { return writes[i].at < writes[j].at })
	for _, w := range writes {
		t.assignName(&out, w.name, w.value, w.at)
	}
	return out
}

// ---- this-scope helpers ---------------------------------------------------

func walkClassOuterThis(class *sitter.Node, fn func(*sitter.Node)) {
	for i := 0; i < int(class.NamedChildCount()); i++ {
		c := class.NamedChild(i)
		switch c.Type() {
		case "class_heritage":
			walkThisScope(c, false, fn)
		case "class_body":
			for j := 0; j < int(c.NamedChildCount()); j++ {
				el := c.NamedChild(j)
				for k := 0; k < int(el.NamedChildCount()); k++ {
					if el.NamedChild(k).Type() == "computed_property_name" {
						walkThisScope(el.NamedChild(k), false, fn)
					}
				}
			}
		}
	}
}

func walkThisScope(n *sitter.Node, root bool, fn func(*sitter.Node)) {
	if n == nil {
		return
	}
	if isClassNode(n) {
		walkClassOuterThis(n, fn)
		return
	}
	if !root && isNonArrowFunction(n) {
		return
	}
	fn(n)
	for i := 0; i < int(n.NamedChildCount()); i++ {
		c := n.NamedChild(i)
		if !root && c.Type() == "arrow_function" {
			// Arrows share the enclosing `this`; enter their body but not nested functions.
			walkThisScope(c, true, fn)
			continue
		}
		walkThisScope(c, false, fn)
	}
}

func (t *exportTree) expressionUsesThis(n *sitter.Node) bool {
	found := false
	walkThisScope(n, true, func(x *sitter.Node) {
		if x.Type() == "this" {
			found = true
		}
	})
	return found
}

func (t *exportTree) functionUsesThis(fn *sitter.Node) bool {
	if fn == nil {
		return false
	}
	found := false
	// Start at the function and let its own body run, while nested non-arrow functions and
	// class methods stay out of the walk.
	walkThisScope(fn, true, func(x *sitter.Node) {
		if x.Type() == "this" {
			found = true
		}
	})
	return found
}

func (t *exportTree) targetForThis(left *sitter.Node) string {
	left = innerExpr(left)
	if left == nil {
		return ""
	}
	switch left.Type() {
	case "member_expression":
		if isThisNode(left.ChildByFieldName("object")) {
			name := t.propertyName(left.ChildByFieldName("property"))
			if name == "" || strings.HasPrefix(name, "#") {
				return ""
			}
			return fmt.Sprintf("public field `%s`", name)
		}
	case "subscript_expression":
		if isThisNode(left.ChildByFieldName("object")) {
			return "computed public field"
		}
	}
	for i := 0; i < int(left.NamedChildCount()); i++ {
		if r := t.targetForThis(left.NamedChild(i)); r != "" {
			return r
		}
	}
	return ""
}

func (t *exportTree) jsConstructorField(constructor *sitter.Node) string {
	if constructor == nil {
		return ""
	}
	reason := ""
	walkThisScope(constructor, true, func(n *sitter.Node) {
		if reason != "" {
			return
		}
		switch n.Type() {
		case "assignment_expression":
			reason = t.targetForThis(n.ChildByFieldName("left"))
		case "augmented_assignment_expression":
			reason = t.targetForThis(n.ChildByFieldName("left"))
		case "update_expression":
			reason = t.targetForThis(n.ChildByFieldName("argument"))
		case "for_in_statement", "for_of_statement":
			reason = t.targetForThis(n.ChildByFieldName("left"))
		}
	})
	return reason
}

// ---- exported classes -----------------------------------------------------

func isJavaScriptPath(path string) bool {
	return strings.HasSuffix(path, ".js") || strings.HasSuffix(path, ".jsx") ||
		strings.HasSuffix(path, ".mjs") || strings.HasSuffix(path, ".cjs")
}

func accessibilityModifier(t *exportTree, n *sitter.Node) string {
	for i := 0; i < int(n.ChildCount()); i++ {
		if n.Child(i).Type() == "accessibility_modifier" {
			return strings.TrimSpace(t.text(n.Child(i)))
		}
	}
	return ""
}

func hasReadonlyModifier(t *exportTree, n *sitter.Node) bool {
	for i := 0; i < int(n.ChildCount()); i++ {
		if n.Child(i).Type() == "readonly" || strings.TrimSpace(t.text(n.Child(i))) == "readonly" {
			return true
		}
	}
	return false
}

func hasPublicParameterProperty(t *exportTree, fn *sitter.Node) bool {
	params := fn.ChildByFieldName("parameters")
	if params == nil {
		return false
	}
	for i := 0; i < int(params.NamedChildCount()); i++ {
		p := params.NamedChild(i)
		acc := accessibilityModifier(t, p)
		if acc == "public" || (acc == "" && hasReadonlyModifier(t, p)) {
			return true
		}
	}
	return false
}

func (t *exportTree) classElementKey(n *sitter.Node) *sitter.Node {
	if n == nil {
		return nil
	}
	name := n.ChildByFieldName("name")
	if name == nil {
		for i := 0; i < int(n.NamedChildCount()); i++ {
			c := n.NamedChild(i)
			if c.Type() == "property_identifier" || c.Type() == "private_property_identifier" ||
				c.Type() == "computed_property_name" || c.Type() == "string" || c.Type() == "number" {
				name = c
				break
			}
		}
	}
	return name
}

func (t *exportTree) classElementName(n *sitter.Node) string {
	name := t.classElementKey(n)
	if name == nil || name.Type() == "computed_property_name" {
		return ""
	}
	return t.propertyName(name)
}

func (t *exportTree) classElementHidden(n *sitter.Node) bool {
	key := t.classElementKey(n)
	if key != nil && (key.Type() == "private_property_identifier" || strings.HasPrefix(t.text(key), "#")) {
		return true
	}
	acc := accessibilityModifier(t, n)
	return acc == "private" || acc == "protected"
}

func classHasHeritage(class *sitter.Node) bool {
	if class == nil {
		return false
	}
	return directNamed(class, "class_heritage") != nil || hasToken(class, "extends")
}

func (t *exportTree) classEntry(node *sitter.Node, binding, exportName string, duplicate bool) (ExportedClass, *uint32) {
	entry := ExportedClass{Name: exportName, File: t.path, Line: t.line(node)}
	var blockers []string
	var stdout *uint32
	if duplicate {
		blockers = append(blockers, "multiple export names share one constructor")
	}
	if !validClassBinding(exportName) {
		blockers = append(blockers, "the export name cannot be used as a class binding")
	}
	if classHasHeritage(node) {
		blockers = append(blockers, "extends another class")
	}
	if hasToken(node, "abstract") {
		blockers = append(blockers, "abstract class")
	}
	body := node.ChildByFieldName("body")
	if body == nil {
		body = directNamed(node, "class_body")
	}
	var methods []ExportedFn
	if body != nil {
		for i := 0; i < int(body.NamedChildCount()); i++ {
			el := body.NamedChild(i)
			switch el.Type() {
			case "method_definition":
				name := t.classElementName(el)
				hidden := t.classElementHidden(el)
				doc := LeadingJSDoc(string(t.src), int(el.StartByte()))
				if name == "constructor" && !hasToken(el, "static") &&
					!hasToken(el, "get") && !hasToken(el, "set") {
					entry.Constructor = t.paramsOf(el, doc)
					if anyRest(entry.Constructor) {
						blockers = append(blockers, "the constructor takes a rest parameter")
					}
					names := t.effectNames(entry.Constructor, el.ChildByFieldName("parameters"))
					if why := tsConstructorReason(names, t.text(el)); why != "" {
						blockers = append(blockers, "constructor: "+why)
					}
					if stdout == nil && constructorPrints(t, el) {
						line := t.line(el)
						stdout = &line
					}
					if hasPublicParameterProperty(t, el) {
						blockers = append(blockers, "public parameter properties")
					}
					if isJavaScriptPath(t.path) {
						if reason := t.jsConstructorField(el); reason != "" {
							blockers = append(blockers, reason)
						}
					}
					continue
				}
				if hidden {
					continue
				}
				if hasToken(el, "get") || hasToken(el, "set") {
					blockers = append(blockers, fmt.Sprintf("accessor `%s`", name))
					continue
				}
				if hasToken(el, "static") {
					if name == "" {
						name = "computed"
					}
					blockers = append(blockers, fmt.Sprintf("static method `%s`", name))
					continue
				}
				if name == "" {
					blockers = append(blockers, "computed method name")
					continue
				}
				params := t.paramsOf(el, doc)
				if anyRest(params) {
					blockers = append(blockers, fmt.Sprintf("method `%s` takes a rest parameter", name))
				}
				if fn := t.functionEntry(el, doc, name); fn != nil {
					// Rest parameters stay a class-level blocker on methods. Printing and changing
					// an argument are not observed by the class recording, so they block the method.
					fn.Blocker = tsReason(t.effectNames(params, el.ChildByFieldName("parameters")), t.text(el))
					fn.Mutates = nil
					fn.Prints = false
					fn.Warnings = nil
					methods = append(methods, *fn)
				}
			case "public_field_definition":
				if hasToken(el, "declare") {
					continue
				}
				if !hasToken(el, "static") && stdout == nil {
					if value := el.ChildByFieldName("value"); value != nil {
						if _, prints := tsObserved(nil, t.text(value), nil); prints {
							line := t.line(el)
							stdout = &line
						}
					}
				}
				name := t.classElementName(el)
				if t.classElementHidden(el) {
					continue
				}
				blockers = append(blockers, fmt.Sprintf("public field `%s`", name))
			case "accessor_property":
				blockers = append(blockers, "accessor property")
			case "static_block":
				blockers = append(blockers, "static block")
			}
		}
	}
	for _, m := range methods {
		if m.IsAsync || m.IsGenerator {
			blockers = append(blockers, fmt.Sprintf("async or generator method `%s`", m.Name))
		}
		returnsSelf := false
		for _, word := range strings.FieldsFunc(m.Returns, func(r rune) bool {
			return !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '$')
		}) {
			if word == binding || word == "this" {
				returnsSelf = true
				break
			}
		}
		if returnsSelf {
			blockers = append(blockers, fmt.Sprintf("method `%s` returns an instance", m.Name))
			break
		}
	}
	entry.Methods = methods
	if len(blockers) > 0 {
		entry.Blocker = strings.Join(blockers, ", ")
	}
	return entry, stdout
}

// constructorPrints reports whether a constructor or a parameter default writes to standard
// output. Recordings of a class observe calls and arguments, not stdout from its constructor.
func constructorPrints(t *exportTree, ctor *sitter.Node) bool {
	if params := ctor.ChildByFieldName("parameters"); params != nil {
		for i := 0; i < int(params.NamedChildCount()); i++ {
			p := params.NamedChild(i)
			init := p.ChildByFieldName("value")
			if init == nil && p.Type() == "assignment_pattern" {
				init = p.ChildByFieldName("right")
			}
			if init != nil {
				if _, prints := tsObserved(nil, t.text(init), nil); prints {
					return true
				}
			}
		}
	}
	if body := functionBody(ctor); body != nil {
		if _, prints := tsObserved(nil, t.text(body), nil); prints {
			return true
		}
	}
	return false
}

// ClassWithStdout pairs an exported class with the line of its first constructor/field write
// to standard output, which the class recording never captures.
type ClassWithStdout struct {
	Class  ExportedClass
	Stdout *uint32
}

// ClassesWithStdout returns exported classes together with the source line of the first
// constructor or field initializer that writes to standard output.
func ClassesWithStdout(path, source string) []ClassWithStdout {
	return classesWithStdoutImpl(path, source)
}

func classesWithStdoutImpl(path, source string) []ClassWithStdout {
	classes, stdouts := classesImpl(path, source)
	out := make([]ClassWithStdout, len(classes))
	for i := range classes {
		out[i] = ClassWithStdout{Class: classes[i], Stdout: stdouts[i]}
	}
	return out
}

func exportedClassesImpl(path, source string) []ExportedClass {
	classes, _ := classesImpl(path, source)
	return classes
}

func classesImpl(path, source string) ([]ExportedClass, []*uint32) {
	tree, err := newExportTree(path, source)
	if err != nil {
		return nil, nil
	}
	defer tree.Close()
	type classLocal struct{ node *sitter.Node }
	type listedClass struct{ binding, name string }
	locals := map[string]classLocal{}
	var listed []listedClass

	for i := 0; i < int(tree.root.NamedChildCount()); i++ {
		stmt := tree.root.NamedChild(i)
		switch stmt.Type() {
		case "class_declaration":
			if hasToken(stmt, "declare") {
				continue
			}
			if name := tree.text(stmt.ChildByFieldName("name")); name != "" {
				locals[name] = classLocal{node: stmt}
			}
		case "export_statement":
			if exportIsTypeOnly(stmt) {
				continue
			}
			from := tree.firstStringChild(stmt, "source")
			clause := directNamed(stmt, "export_clause")
			decl := tree.declarationNode(stmt)
			if hasToken(stmt, "default") {
				if decl != nil && decl.Type() == "class_declaration" {
					if name := tree.text(decl.ChildByFieldName("name")); name != "" && !hasToken(decl, "declare") {
						locals[name] = classLocal{node: decl}
						listed = append(listed, listedClass{binding: name, name: "default"})
					}
				} else if val := innerExpr(tree.defaultValue(stmt)); val != nil {
					if name := tree.identifierName(val); name != "" {
						listed = append(listed, listedClass{binding: name, name: "default"})
					}
				}
				continue
			}
			if decl != nil && decl.Type() == "class_declaration" && from == "" {
				if name := tree.text(decl.ChildByFieldName("name")); name != "" && !hasToken(decl, "declare") {
					locals[name] = classLocal{node: decl}
					listed = append(listed, listedClass{binding: name, name: name})
				}
				continue
			}
			if clause != nil && from == "" {
				for j := 0; j < int(clause.NamedChildCount()); j++ {
					spec := clause.NamedChild(j)
					if spec.Type() != "export_specifier" || specIsTypeOnly(spec) {
						continue
					}
					local := tree.moduleName(spec.ChildByFieldName("name"))
					exported := local
					if alias := spec.ChildByFieldName("alias"); alias != nil {
						exported = tree.text(alias)
					}
					if local != "" && exported != "" {
						listed = append(listed, listedClass{binding: local, name: exported})
					}
				}
			}
		}
	}
	counts := map[string]int{}
	for _, item := range listed {
		counts[item.binding]++
	}
	var out []ExportedClass
	var stdouts []*uint32
	for _, item := range listed {
		local, ok := locals[item.binding]
		if !ok {
			continue
		}
		class, stdout := tree.classEntry(local.node, item.binding, item.name, counts[item.binding] > 1)
		out = append(out, class)
		stdouts = append(stdouts, stdout)
	}
	return out, stdouts
}
