//go:build cgo

package obligations

import (
	"context"
	"strconv"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
	"github.com/smacker/go-tree-sitter/typescript/tsx"
	"github.com/smacker/go-tree-sitter/typescript/typescript"
)

// scanTSSurface parses one TS/JS file and reads its bounded environment surface. ok is false
// only when no parser is available; a parse error is a scanned file whose families fail closed.
func scanTSSurface(path, source string) (tsScan, bool) {
	p := sitter.NewParser()
	if strings.HasSuffix(strings.ToLower(path), ".tsx") || strings.HasSuffix(strings.ToLower(path), ".jsx") {
		p.SetLanguage(tsx.GetLanguage())
	} else {
		p.SetLanguage(typescript.GetLanguage())
	}
	tree, err := p.ParseCtx(context.Background(), nil, []byte(source))
	if err != nil || tree == nil {
		return tsScan{}, false
	}
	defer tree.Close()
	root := tree.RootNode()
	ctx := &tsContext{
		source:            []byte(source),
		processNames:      map[string]bool{},
		envAliases:        map[string]bool{},
		viteAliases:       map[string]bool{},
		argvNames:         map[string]bool{},
		imports:           map[string]tsImport{},
		bindCounts:        map[string]int{},
		forwarded:         map[uint32]bool{},
		allowedArgv:       map[int]bool{},
		parserImports:     map[string]uint32{},
		runtimePkgs:       map[string]bool{},
		manualPathAliases: map[string]bool{},
		manualURLNames:    map[string]bool{},
		handledRequires:   map[uint32]bool{},
		reportedLibs:      map[string]bool{},
	}
	if root.HasError() {
		line := tsFirstErrorLine(root)
		for _, family := range []Family{FamilyCommand, FamilyFlag, FamilyRoute, FamilyEnv} {
			ctx.unresolved(family, line, "the file has a syntax error; its command, flag, route and environment surface is not enumerated")
		}
		return ctx.out, true
	}
	ctx.readImportsAndBindings(root)
	ctx.manualFileConvention(path)
	ctx.tsSeedCommander(root)
	ctx.seedAliases(root)
	ctx.seedTSRoutes(root)
	ctx.walk(root)
	ctx.findTSLeaks(root)
	ctx.reportPackageEffects()
	ctx.tsFinishCommander()
	ctx.emitTSRoutes()
	ctx.reportParserImports()
	return ctx.out, true
}

type tsImport struct {
	packageName string
	imported    string // empty for a default or namespace import
}

// tsContext is the state of one TS/JS file. Imports are read before the visit because aliases
// declared below a function are visible inside it; the visit only decides which reads count.
type tsContext struct {
	source            []byte
	out               tsScan
	imports           map[string]tsImport
	processNames      map[string]bool
	envAliases        map[string]bool
	viteAliases       map[string]bool
	argvNames         map[string]bool
	bindCounts        map[string]int
	forwarded         map[uint32]bool
	allowedArgv       map[int]bool
	parserImports     map[string]uint32
	runtimePkgs       map[string]bool
	manualPathAliases map[string]bool
	manualURLNames    map[string]bool
	handledRequires   map[uint32]bool
	reportedLibs      map[string]bool
	routes            *tsRouteState
	utilRuntime       bool
	commanderLib      bool
	yargsLib          bool
	cmds              tsCommanderState
	yargs             tsYargsState
}

func tsText(n *sitter.Node, source []byte) string {
	if n == nil {
		return ""
	}
	return n.Content(source)
}

func tsLine(n *sitter.Node) uint32 {
	if n == nil {
		return 0
	}
	return n.StartPoint().Row + 1
}

func tsNamed(n *sitter.Node) []*sitter.Node {
	if n == nil {
		return nil
	}
	out := make([]*sitter.Node, 0, n.NamedChildCount())
	for i := uint32(0); i < n.NamedChildCount(); i++ {
		out = append(out, n.NamedChild(int(i)))
	}
	return out
}

func tsField(n *sitter.Node, name string) *sitter.Node {
	if n == nil {
		return nil
	}
	child := n.ChildByFieldName(name)
	if child == nil || child.IsNull() {
		return nil
	}
	return child
}

func tsSkipComments(nodes []*sitter.Node) []*sitter.Node {
	out := make([]*sitter.Node, 0, len(nodes))
	for _, n := range nodes {
		if n == nil || n.Type() == "comment" {
			continue
		}
		out = append(out, n)
	}
	return out
}

func tsFirstErrorLine(root *sitter.Node) uint32 {
	var find func(*sitter.Node) *sitter.Node
	find = func(n *sitter.Node) *sitter.Node {
		if n == nil {
			return nil
		}
		if n.IsError() || n.IsMissing() {
			return n
		}
		for _, child := range tsNamed(n) {
			if child.HasError() || child.IsMissing() {
				if found := find(child); found != nil {
					return found
				}
			}
		}
		return nil
	}
	if n := find(root); n != nil {
		return tsLine(n)
	}
	return 1
}

func (c *tsContext) found(name string, line uint32, detail *string) {
	c.foundIn(FamilyEnv, name, line, detail, nil)
}

func (c *tsContext) foundIn(family Family, name string, line uint32, detail, scope *string) {
	c.out.Found = append(c.out.Found, Found{Family: family, Name: name, Line: line, Scope: cloneString(scope), Detail: cloneString(detail)})
}

func (c *tsContext) recognise(family Family, name string) {
	c.out.Recognised = append(c.out.Recognised, Recognition{Family: family, Name: name})
}

func (c *tsContext) unresolved(family Family, line uint32, reason string) {
	c.out.Unresolved = append(c.out.Unresolved, pythonUnresolved{Family: family, Line: line, Reason: reason})
}

func tsUnwrap(n *sitter.Node) *sitter.Node {
	if n == nil {
		return nil
	}
	for i := 0; i < 32; i++ {
		switch n.Type() {
		case "parenthesized_expression", "as_expression", "non_null_expression",
			"satisfies_expression", "ts_as_expression", "type_assertion":
			child := tsField(n, "expression")
			if child == nil {
				names := tsSkipComments(tsNamed(n))
				for _, candidate := range names {
					switch candidate.Type() {
					case "predefined_type", "type_identifier", "generic_type", "union_type",
						"intersection_type", "type_arguments", "type_parameters":
						continue
					}
					child = candidate
					break
				}
			}
			if child == nil {
				return n
			}
			n = child
		default:
			return n
		}
	}
	return n
}

func tsStringValue(n *sitter.Node, source []byte) (string, bool) {
	n = tsUnwrap(n)
	if n == nil {
		return "", false
	}
	if n.Type() == "template_string" {
		for _, child := range tsNamed(n) {
			if child.Type() == "template_substitution" {
				return "", false
			}
		}
		raw := tsText(n, source)
		if len(raw) < 2 || raw[0] != '`' || raw[len(raw)-1] != '`' {
			return "", false
		}
		return raw[1 : len(raw)-1], true
	}
	if n.Type() != "string" {
		return "", false
	}
	return decodePythonString(tsText(n, source))
}

func tsLiteralText(n *sitter.Node, source []byte) (string, bool) {
	n = tsUnwrap(n)
	return tsStringValue(n, source)
}

func tsCallArgs(call *sitter.Node) []*sitter.Node {
	return tsSkipComments(tsNamed(tsField(call, "arguments")))
}

// memberProp returns a static property identifier as written.
func (c *tsContext) memberProp(n *sitter.Node) string {
	n = tsUnwrap(n)
	if n == nil || n.Type() != "member_expression" {
		return ""
	}
	prop := tsField(n, "property")
	if prop == nil {
		names := tsSkipComments(tsNamed(n))
		if len(names) > 1 {
			prop = names[len(names)-1]
		}
	}
	if prop == nil {
		return ""
	}
	return tsText(prop, c.source)
}

func (c *tsContext) requirePackage(call *sitter.Node) string {
	call = tsUnwrap(call)
	if call == nil || call.Type() != "call_expression" {
		return ""
	}
	callee := tsUnwrap(tsField(call, "function"))
	if callee == nil || callee.Type() != "identifier" || tsText(callee, c.source) != "require" {
		return ""
	}
	args := tsCallArgs(call)
	if len(args) != 1 {
		return ""
	}
	spec, ok := tsStringValue(args[0], c.source)
	if !ok {
		return ""
	}
	return tsModuleHead(spec)
}

func (c *tsContext) importCallPackage(call *sitter.Node) string {
	if spec, ok := c.tsDynamicImportSpec(call); ok {
		return tsModuleHead(spec)
	}
	return ""
}

// tsRequireSpec returns the literal specifier of a commonjs require call.
func (c *tsContext) tsRequireSpec(call *sitter.Node) (string, bool) {
	call = tsUnwrap(call)
	if call == nil || call.Type() != "call_expression" {
		return "", false
	}
	callee := tsUnwrap(tsField(call, "function"))
	if callee == nil || callee.Type() != "identifier" || tsText(callee, c.source) != "require" {
		return "", false
	}
	args := tsCallArgs(call)
	if len(args) != 1 {
		return "", false
	}
	return tsStringValue(args[0], c.source)
}

// tsDynamicImportSpec returns the literal specifier of import("x").
func (c *tsContext) tsDynamicImportSpec(call *sitter.Node) (string, bool) {
	call = tsUnwrap(call)
	if call == nil || call.Type() != "call_expression" {
		return "", false
	}
	callee := tsField(call, "function")
	if callee == nil || callee.Type() != "import" {
		return "", false
	}
	args := tsCallArgs(call)
	if len(args) != 1 {
		return "", false
	}
	return tsStringValue(args[0], c.source)
}

// tsRequiredCall recognizes require("x") and require("x").member, the two initializers
// upstream records as a loaded package that binds a value.
func (c *tsContext) tsRequiredCall(expr *sitter.Node) (*sitter.Node, string, bool) {
	expr = tsUnwrap(expr)
	if expr == nil {
		return nil, "", false
	}
	if spec, ok := c.tsRequireSpec(expr); ok {
		return expr, spec, true
	}
	if expr.Type() == "member_expression" || expr.Type() == "subscript_expression" {
		object := tsUnwrap(tsField(expr, "object"))
		if spec, ok := c.tsRequireSpec(object); ok {
			return object, spec, true
		}
	}
	return nil, "", false
}

func (c *tsContext) notePackageUse(spec string, line uint32, bare bool) {
	c.out.PackageUses = append(c.out.PackageUses, tsPackageUse{
		PackageName:   tsModuleHead(spec),
		Specifier:     spec,
		Line:          line,
		Bare:          bare,
		BuiltinPrefix: strings.HasPrefix(spec, "node:") || strings.HasPrefix(spec, "bun:"),
	})
}

func (c *tsContext) isImportMeta(n *sitter.Node) bool {
	n = tsUnwrap(n)
	if n == nil || n.Type() != "member_expression" {
		return false
	}
	if c.memberProp(n) != "meta" {
		return false
	}
	obj := tsUnwrap(tsField(n, "object"))
	return obj != nil && obj.Type() == "import"
}

func (c *tsContext) isProcess(n *sitter.Node, depth int) bool {
	if depth > 64 {
		return false
	}
	n = tsUnwrap(n)
	if n == nil {
		return false
	}
	if n.Type() == "identifier" {
		name := tsText(n, c.source)
		return name == "process" || c.processNames[name]
	}
	if n.Type() == "call_expression" {
		if pkg := c.requirePackage(n); pkg == "process" {
			return true
		}
		if pkg := c.importCallPackage(n); pkg == "process" {
			return true
		}
		if i := c.importsFromIdent(tsField(n, "function")); i.packageName == "process" && i.imported == "" {
			return true
		}
		return false
	}
	if n.Type() == "await_expression" {
		names := tsSkipComments(tsNamed(n))
		if len(names) > 0 {
			return c.isProcess(names[0], depth+1)
		}
		return false
	}
	if n.Type() == "member_expression" {
		prop := c.memberProp(n)
		obj := tsField(n, "object")
		if prop == "default" {
			return c.isProcess(obj, depth+1)
		}
		if prop == "process" {
			o := tsUnwrap(obj)
			if o != nil && o.Type() == "identifier" {
				name := tsText(o, c.source)
				return name == "globalThis" || name == "global"
			}
		}
	}
	return false
}

func (c *tsContext) importsFromIdent(n *sitter.Node) tsImport {
	n = tsUnwrap(n)
	if n == nil || n.Type() != "identifier" {
		return tsImport{}
	}
	return c.imports[tsText(n, c.source)]
}

func (c *tsContext) hasEnvProperty(n *sitter.Node) bool {
	n = tsUnwrap(n)
	if n == nil {
		return false
	}
	if c.isProcess(n, 0) {
		return true
	}
	if n.Type() == "identifier" && tsText(n, c.source) == "Bun" {
		return true
	}
	return c.isImportMeta(n)
}

func (c *tsContext) isEnvMember(n *sitter.Node, depth int) bool {
	if depth > 64 {
		return false
	}
	n = tsUnwrap(n)
	if n == nil || n.Type() != "member_expression" || c.memberProp(n) != "env" {
		return false
	}
	return c.hasEnvProperty(tsField(n, "object"))
}

func (c *tsContext) isViteEnv(n *sitter.Node) bool {
	n = tsUnwrap(n)
	if n == nil {
		return false
	}
	if n.Type() == "identifier" {
		return c.viteAliases[tsText(n, c.source)]
	}
	if n.Type() == "member_expression" && c.memberProp(n) == "env" {
		return c.isImportMeta(tsField(n, "object"))
	}
	return false
}

func (c *tsContext) isEnvObject(n *sitter.Node) bool {
	n = tsUnwrap(n)
	if n == nil {
		return false
	}
	if n.Type() == "identifier" {
		return c.envAliases[tsText(n, c.source)]
	}
	return c.isEnvMember(n, 0)
}

func (c *tsContext) isDenoEnv(n *sitter.Node) bool {
	n = tsUnwrap(n)
	if n == nil || n.Type() != "member_expression" || c.memberProp(n) != "env" {
		return false
	}
	obj := tsUnwrap(tsField(n, "object"))
	return obj != nil && obj.Type() == "identifier" && tsText(obj, c.source) == "Deno"
}

func (c *tsContext) isAmbiguous(n *sitter.Node) bool {
	n = tsUnwrap(n)
	return n != nil && n.Type() == "identifier" && c.bindCounts[tsText(n, c.source)] > 1
}

func (c *tsContext) wholeEnv(at *sitter.Node, expr *sitter.Node) {
	if at == nil {
		return
	}
	if expr != nil && c.forwarded[expr.StartByte()] {
		return
	}
	if c.forwarded[at.StartByte()] {
		return
	}
	c.unresolved(FamilyEnv, tsLine(at), tsWholeEnv)
}

func (c *tsContext) processLeak(at *sitter.Node) {
	if at == nil {
		return
	}
	line := tsLine(at)
	c.unresolved(FamilyEnv, line, tsProcessLeak)
	c.unresolvedCLI(line, tsProcessLeak)
}

func tsDefaultDetail(pattern *sitter.Node, source []byte) *string {
	pattern = tsUnwrap(pattern)
	if pattern == nil {
		return nil
	}
	var right *sitter.Node
	switch pattern.Type() {
	case "object_assignment_pattern", "assignment_pattern":
		names := tsSkipComments(tsNamed(pattern))
		if len(names) >= 2 {
			right = names[len(names)-1]
		}
	default:
		return nil
	}
	if right == nil {
		return nil
	}
	if s, ok := tsLiteralText(right, source); ok {
		detail := "default " + strconv.Quote(s)
		return &detail
	}
	if right.Type() == "number" || right.Type() == "true" || right.Type() == "false" || right.Type() == "null" || right.Type() == "undefined" {
		detail := "default " + tsText(right, source)
		return &detail
	}
	return nil
}

func tsPairKeyValue(n *sitter.Node) (key, value *sitter.Node) {
	if n == nil || n.Type() != "pair_pattern" {
		return nil, nil
	}
	key = tsField(n, "key")
	value = tsField(n, "value")
	if key == nil || value == nil {
		names := tsSkipComments(tsNamed(n))
		if len(names) >= 2 {
			key, value = names[0], names[1]
		}
	}
	return key, value
}

func (c *tsContext) envRead(object *sitter.Node, name string, at *sitter.Node, detail *string) {
	if name == "" {
		return
	}
	if c.isAmbiguous(object) {
		c.unresolved(FamilyEnv, tsLine(at), tsAmbiguousAlias)
		return
	}
	if c.isViteEnv(object) && tsViteConstants[name] {
		return
	}
	if tsObjectMethods[name] {
		c.wholeEnv(at, object)
		return
	}
	c.found(name, tsLine(at), detail)
}

func (c *tsContext) destructureEnv(init, pattern *sitter.Node) {
	if pattern == nil {
		return
	}
	for _, child := range tsSkipComments(tsNamed(pattern)) {
		switch child.Type() {
		case "shorthand_property_identifier_pattern":
			c.envRead(init, tsText(child, c.source), child, nil)
		case "pair_pattern":
			key, value := tsPairKeyValue(child)
			if key == nil {
				c.unresolved(FamilyEnv, tsLine(child), tsComputedEnvName)
				continue
			}
			if key.Type() == "computed_property_name" {
				c.unresolved(FamilyEnv, tsLine(child), tsComputedEnvName)
				continue
			}
			c.envRead(init, tsText(key, c.source), child, tsDefaultDetail(value, c.source))
		case "object_assignment_pattern":
			names := tsSkipComments(tsNamed(child))
			if len(names) == 0 {
				c.unresolved(FamilyEnv, tsLine(child), tsComputedEnvName)
				continue
			}
			c.envRead(init, tsText(names[0], c.source), child, tsDefaultDetail(child, c.source))
		case "rest_pattern":
			c.wholeEnv(child, nil)
		default:
			// A computed key is often a named child without a dedicated pattern wrapper.
			if tsText(child, c.source) == "" {
				c.unresolved(FamilyEnv, tsLine(child), tsComputedEnvName)
			}
		}
	}
}

func (c *tsContext) processDestructure(pattern *sitter.Node) {
	for _, child := range tsSkipComments(tsNamed(pattern)) {
		switch child.Type() {
		case "pair_pattern":
			key, value := tsPairKeyValue(child)
			if key == nil {
				c.processLeak(child)
				continue
			}
			if key.Type() == "computed_property_name" {
				c.processLeak(child)
				continue
			}
			if tsText(key, c.source) == "env" {
				value = tsUnwrap(value)
				if value != nil && value.Type() == "object_pattern" {
					c.destructureEnv(tsField(child, "value"), value)
				}
				// `env: alias` is only an alias declaration; uses are read later.
			}
		case "shorthand_property_identifier_pattern":
			// `env` shorthand is only an alias declaration; uses are read later.
		case "rest_pattern":
			c.processLeak(child)
		case "computed_property_name":
			c.processLeak(child)
		default:
			// Object rest and computed keys are the only other process destructuring forms.
		}
	}
}

func (c *tsContext) patternNames(pattern *sitter.Node) []string {
	var out []string
	if pattern == nil {
		return out
	}
	switch pattern.Type() {
	case "identifier", "shorthand_property_identifier_pattern":
		out = append(out, tsText(pattern, c.source))
	case "formal_parameters":
		for _, child := range tsSkipComments(tsNamed(pattern)) {
			out = append(out, c.patternNames(child)...)
		}
	case "required_parameter", "optional_parameter":
		param := tsField(pattern, "pattern")
		if param == nil {
			names := tsSkipComments(tsNamed(pattern))
			if len(names) > 0 {
				param = names[0]
			}
		}
		out = append(out, c.patternNames(param)...)
	case "object_pattern":
		for _, child := range tsSkipComments(tsNamed(pattern)) {
			switch child.Type() {
			case "shorthand_property_identifier_pattern":
				out = append(out, tsText(child, c.source))
			case "pair_pattern":
				_, value := tsPairKeyValue(child)
				out = append(out, c.patternNames(value)...)
			case "object_assignment_pattern":
				names := tsSkipComments(tsNamed(child))
				if len(names) > 0 {
					out = append(out, c.patternNames(names[0])...)
				}
			case "rest_pattern":
				names := tsSkipComments(tsNamed(child))
				for _, name := range names {
					out = append(out, c.patternNames(name)...)
				}
			}
		}
	case "array_pattern":
		for _, child := range tsSkipComments(tsNamed(pattern)) {
			out = append(out, c.patternNames(child)...)
		}
	case "assignment_pattern", "object_assignment_pattern":
		names := tsSkipComments(tsNamed(pattern))
		if len(names) > 0 {
			out = append(out, c.patternNames(names[0])...)
		}
	}
	return out
}

func (c *tsContext) addImport(local, pkg, imported string) {
	if local == "" {
		return
	}
	c.imports[local] = tsImport{packageName: pkg, imported: imported}
	c.bindCounts[local]++
	if pkg == "process" {
		switch imported {
		case "":
			c.processNames[local] = true
		case "env":
			c.envAliases[local] = true
		case "argv":
			c.argvNames[local] = true
		}
	}
}

func (c *tsContext) requireLocals(pattern *sitter.Node, pkg string) {
	pattern = tsUnwrap(pattern)
	if pattern == nil {
		return
	}
	switch pattern.Type() {
	case "identifier":
		c.addImport(tsText(pattern, c.source), pkg, "")
	case "object_pattern":
		for _, child := range tsSkipComments(tsNamed(pattern)) {
			switch child.Type() {
			case "shorthand_property_identifier_pattern":
				name := tsText(child, c.source)
				c.addImport(name, pkg, name)
			case "pair_pattern":
				key, value := tsPairKeyValue(child)
				if key == nil || key.Type() == "computed_property_name" || value == nil || value.Type() != "identifier" {
					continue
				}
				c.addImport(tsText(value, c.source), pkg, tsText(key, c.source))
			}
		}
	}
}

func (c *tsContext) readImportsAndBindings(root *sitter.Node) {
	var visit func(*sitter.Node)
	visit = func(n *sitter.Node) {
		if n == nil {
			return
		}
		switch n.Type() {
		case "import_statement":
			c.readImportDeclaration(n)
		case "call_expression":
			// Runtime packages must be known before routes are seeded, including direct
			// require("express")() and require("http").createServer(...) outside declarations.
			if pkg := c.requirePackage(n); pkg != "" {
				c.runtimePkgs[pkg] = true
				if tsCommanderPackage(pkg) {
					c.tsNoteCommander(pkg)
				}
				c.tsNoteYargs(pkg)
			}
			if pkg := c.importCallPackage(n); pkg != "" {
				c.runtimePkgs[pkg] = true
				if tsCommanderPackage(pkg) {
					c.tsNoteCommander(pkg)
				}
				c.tsNoteYargs(pkg)
			}
			// A require that is not the initializer of a declarator, and every literal
			// dynamic import, loads its package for its effect.
			if spec, ok := c.tsRequireSpec(n); ok && !c.handledRequires[n.StartByte()] {
				c.notePackageUse(spec, tsLine(n), true)
			}
			if spec, ok := c.tsDynamicImportSpec(n); ok {
				c.notePackageUse(spec, tsLine(n), true)
			}
		case "export_statement":
			c.readTSExportValue(n)
		case "variable_declarator":
			name := tsField(n, "name")
			value := tsField(n, "value")
			if call, spec, ok := c.tsRequiredCall(value); ok {
				c.handledRequires[call.StartByte()] = true
				c.notePackageUse(spec, tsLine(call), false)
			}
			for _, local := range c.patternNames(name) {
				c.bindCounts[local]++
			}
			if pkg := c.requirePackage(value); pkg != "" {
				if pkg == "util" {
					c.utilRuntime = true
				}
				c.noteParserImport(pkg, tsLine(n))
				c.requireLocals(name, pkg)
				c.bindCountsForRequire(name)
			}
		case "function_declaration", "function_expression", "arrow_function", "method_definition", "generator_function_declaration":
			params := tsField(n, "parameters")
			if params == nil {
				params = tsField(n, "parameter")
			}
			if params != nil {
				for _, local := range c.patternNames(params) {
					c.bindCounts[local]++
				}
			}
		case "catch_clause":
			if param := tsField(n, "parameter"); param != nil {
				for _, local := range c.patternNames(param) {
					c.bindCounts[local]++
				}
			}
		}
		for _, child := range tsNamed(n) {
			visit(child)
		}
	}
	visit(root)
}

// bindCountsForRequire removes the duplicate count added for the declaration name after the
// require locals were recorded: both describe the same binding.
func (c *tsContext) bindCountsForRequire(name *sitter.Node) {
	for _, local := range c.patternNames(name) {
		if c.bindCounts[local] > 0 {
			c.bindCounts[local]--
		}
	}
}

// tsImportClause returns the import clause of a static import, if it has one.
func tsImportClause(n *sitter.Node) *sitter.Node {
	clause := tsField(n, "import_clause")
	if clause != nil {
		return clause
	}
	for _, child := range tsSkipComments(tsNamed(n)) {
		if child.Type() == "import_clause" {
			return child
		}
	}
	return nil
}

// tsImportBare reports an import that binds no name: `import "x"` or `import {} from "x"`.
func tsImportBare(n *sitter.Node) bool {
	clause := tsImportClause(n)
	if clause == nil {
		return true
	}
	if clause.Type() != "named_imports" {
		return false
	}
	for _, spec := range tsSkipComments(tsNamed(clause)) {
		if spec.Type() == "import_specifier" {
			return false
		}
	}
	return true
}

// readTSExportValue records a runtime `export … from "x"`. Type-only re-exports are erased.
func (c *tsContext) readTSExportValue(n *sitter.Node) {
	sourceNode := tsField(n, "source")
	if sourceNode == nil {
		for _, child := range tsSkipComments(tsNamed(n)) {
			if child.Type() == "string" {
				sourceNode = child
			}
		}
	}
	spec, ok := tsStringValue(sourceNode, c.source)
	if !ok {
		return
	}
	text := strings.TrimSpace(tsText(n, c.source))
	if strings.HasPrefix(text, "export type") {
		return
	}
	clause := tsField(n, "export_clause")
	if clause == nil {
		for _, child := range tsSkipComments(tsNamed(n)) {
			if child.Type() == "export_clause" {
				clause = child
				break
			}
		}
	}
	if clause != nil {
		specifiers := 0
		value := false
		for _, child := range tsSkipComments(tsNamed(clause)) {
			if child.Type() != "export_specifier" {
				continue
			}
			specifiers++
			fields := strings.Fields(tsText(child, c.source))
			if len(fields) == 0 || fields[0] != "type" {
				value = true
			}
		}
		if specifiers > 0 && !value {
			return
		}
	}
	c.notePackageUse(spec, tsLine(n), false)
}

func (c *tsContext) readImportDeclaration(n *sitter.Node) {
	sourceNode := tsField(n, "source")
	if sourceNode == nil {
		for _, child := range tsSkipComments(tsNamed(n)) {
			if child.Type() == "string" {
				sourceNode = child
			}
		}
	}
	spec, ok := tsStringValue(sourceNode, c.source)
	if !ok {
		return
	}
	pkg := tsModuleHead(spec)
	if tsImportRuntime(n, c.source) {
		c.notePackageUse(spec, tsLine(n), tsImportBare(n))
		if pkg == "util" {
			c.utilRuntime = true
		}
		if tsCommanderPackage(pkg) {
			c.tsNoteCommander(pkg)
		}
		c.tsNoteYargs(pkg)
		c.noteParserImport(pkg, tsLine(n))
	}
	clause := tsField(n, "import_clause")
	if clause == nil {
		for _, child := range tsSkipComments(tsNamed(n)) {
			if child.Type() == "import_clause" {
				clause = child
				break
			}
		}
	}
	if clause == nil {
		return
	}
	c.readImportClause(clause, pkg)
}

func (c *tsContext) readImportClause(clause *sitter.Node, pkg string) {
	if clause.Type() == "identifier" {
		c.addImport(tsText(clause, c.source), pkg, "")
		return
	}
	for _, part := range tsSkipComments(tsNamed(clause)) {
		switch part.Type() {
		case "identifier":
			c.addImport(tsText(part, c.source), pkg, "")
		case "namespace_import":
			names := tsSkipComments(tsNamed(part))
			if len(names) > 0 {
				c.addImport(tsText(names[len(names)-1], c.source), pkg, "")
			}
		case "named_imports":
			for _, spec := range tsSkipComments(tsNamed(part)) {
				if spec.Type() != "import_specifier" {
					continue
				}
				names := tsSkipComments(tsNamed(spec))
				if len(names) == 0 {
					continue
				}
				imported := tsText(names[0], c.source)
				local := imported
				if len(names) > 1 {
					local = tsText(names[len(names)-1], c.source)
				}
				c.addImport(local, pkg, imported)
			}
		}
	}
}

func (c *tsContext) seedAliases(root *sitter.Node) {
	for pass := 0; pass < 4; pass++ {
		before := len(c.processNames) + len(c.envAliases) + len(c.viteAliases)
		var visit func(*sitter.Node)
		visit = func(n *sitter.Node) {
			if n == nil {
				return
			}
			if n.Type() == "variable_declarator" {
				name := tsField(n, "name")
				value := tsField(n, "value")
				if name != nil && value != nil {
					if c.isProcess(value, 0) {
						name = tsUnwrap(name)
						if name != nil && name.Type() == "identifier" {
							c.processNames[tsText(name, c.source)] = true
						}
						if name != nil && name.Type() == "object_pattern" {
							for _, child := range tsSkipComments(tsNamed(name)) {
								switch child.Type() {
								case "shorthand_property_identifier_pattern":
									nameText := tsText(child, c.source)
									if nameText == "env" {
										c.envAliases[nameText] = true
									}
								case "pair_pattern":
									key, val := tsPairKeyValue(child)
									if key == nil || val == nil || key.Type() == "computed_property_name" {
										continue
									}
									if tsText(key, c.source) == "env" {
										val = tsUnwrap(val)
										if val != nil && val.Type() == "identifier" {
											local := tsText(val, c.source)
											c.envAliases[local] = true
										}
									}
								}
							}
						}
					} else if c.isEnvObject(value) {
						name = tsUnwrap(name)
						if name != nil && name.Type() == "identifier" {
							local := tsText(name, c.source)
							c.envAliases[local] = true
							if c.isViteEnv(value) {
								c.viteAliases[local] = true
							}
						}
					}
				}
			}
			if n.Type() == "assignment_expression" {
				left := tsUnwrap(tsField(n, "left"))
				right := tsField(n, "right")
				if left != nil && right != nil {
					if c.isProcess(right, 0) && left.Type() == "identifier" {
						c.processNames[tsText(left, c.source)] = true
					} else if c.isEnvObject(right) && left.Type() == "identifier" {
						local := tsText(left, c.source)
						c.envAliases[local] = true
						if c.isViteEnv(right) {
							c.viteAliases[local] = true
						}
					}
				}
			}
			for _, child := range tsNamed(n) {
				visit(child)
			}
		}
		visit(root)
		if len(c.processNames)+len(c.envAliases)+len(c.viteAliases) == before {
			break
		}
	}
}

func (c *tsContext) declarator(n *sitter.Node) bool {
	name := tsField(n, "name")
	value := tsField(n, "value")
	if name == nil || value == nil {
		return false
	}
	if c.isEnvObject(value) {
		pattern := tsUnwrap(name)
		if pattern != nil && pattern.Type() == "object_pattern" {
			c.destructureEnv(value, pattern)
		}
		// A binding identifier is only an alias declaration; its uses are read elsewhere.
		return true
	}
	if c.isProcess(value, 0) {
		pattern := tsUnwrap(name)
		if pattern != nil && pattern.Type() == "object_pattern" {
			c.argvDestructure(value, pattern)
			c.processDestructure(pattern)
		}
		return true
	}
	pattern := tsUnwrap(name)
	if pattern != nil && pattern.Type() == "object_pattern" {
		c.argvDestructure(value, pattern)
	}
	return false
}

func (c *tsContext) assignment(n *sitter.Node) bool {
	left := tsUnwrap(tsField(n, "left"))
	right := tsField(n, "right")
	if left == nil || right == nil {
		return false
	}
	leftIsEnv := c.isEnvObject(left)
	// Process.env.NAME = ..., process.env["NAME"] = ... and delete process.env.NAME are writes.
	if leftIsEnv || (left.Type() == "member_expression" && c.isEnvObject(tsField(left, "object"))) ||
		(left.Type() == "subscript_expression" && c.isEnvObject(tsField(left, "object"))) {
		return true
	}
	if c.isEnvObject(right) {
		switch left.Type() {
		case "identifier":
			// Alias declaration; prepass already recorded it.
		case "object_pattern":
			c.destructureEnv(right, left)
		default:
			c.wholeEnv(left, right)
		}
		return true
	}
	if c.isProcess(right, 0) && left.Type() == "object_pattern" {
		c.processDestructure(left)
		return true
	}
	return false
}

func (c *tsContext) member(n *sitter.Node) bool {
	if c.forwarded[n.StartByte()] {
		return true
	}
	obj := tsField(n, "object")
	prop := c.memberProp(n)
	if obj == nil {
		return false
	}
	if c.isEnvObject(obj) {
		if prop == "" {
			c.wholeEnv(n, obj)
		} else {
			c.envRead(obj, prop, n, nil)
		}
		return true
	}
	if prop == "env" && (c.hasEnvProperty(obj) || c.isDenoEnv(n)) {
		// Deno.env (outside .get/.has), Bun.env or import.meta.env read as a whole object.
		c.wholeEnv(n, n)
		return true
	}
	if c.tsCommanderArgRead(n) {
		return true
	}
	if reason, owner, ok := c.argvMemberReason(n); ok {
		if !c.argvAllowed(n, owner) {
			c.rawArgv(tsLine(n), reason)
		}
		return true
	}
	if c.isProcess(obj, 0) {
		// process.platform, process.cwd and other non-environment properties are not surface.
		return true
	}
	return false
}

func (c *tsContext) subscript(n *sitter.Node) bool {
	obj := tsField(n, "object")
	idx := tsField(n, "index")
	if obj == nil {
		return false
	}
	if c.isEnvObject(obj) {
		if idx != nil {
			if name, ok := tsStringValue(idx, c.source); ok {
				c.envRead(obj, name, n, nil)
			} else {
				c.unresolved(FamilyEnv, tsLine(n), tsComputedEnvName)
			}
		} else {
			c.unresolved(FamilyEnv, tsLine(n), tsComputedEnvName)
		}
		return true
	}
	return false
}

func (c *tsContext) isLauncher(callee *sitter.Node) bool {
	callee = tsUnwrap(callee)
	if callee == nil {
		return false
	}
	if callee.Type() == "identifier" {
		name := tsText(callee, c.source)
		local, ok := c.imports[name]
		if !ok {
			return false
		}
		if local.packageName == "child_process" {
			return tsChildProcessLaunchers[local.imported]
		}
		return local.packageName == "execa" || local.packageName == "cross-spawn"
	}
	if callee.Type() == "member_expression" {
		prop := c.memberProp(callee)
		obj := tsUnwrap(tsField(callee, "object"))
		pkg := ""
		if obj != nil && obj.Type() == "identifier" {
			if local, ok := c.imports[tsText(obj, c.source)]; ok && local.imported == "" {
				pkg = local.packageName
			}
		}
		if pkg == "" {
			pkg = c.requirePackage(obj)
		}
		if pkg == "child_process" {
			return tsChildProcessLaunchers[prop]
		}
		return pkg == "execa" || pkg == "cross-spawn"
	}
	return false
}

func (c *tsContext) markForwarded(expr *sitter.Node) {
	expr = tsUnwrap(expr)
	if expr == nil {
		return
	}
	if c.isEnvObject(expr) {
		c.forwarded[expr.StartByte()] = true
	}
	if expr.Type() == "object" {
		for _, child := range tsSkipComments(tsNamed(expr)) {
			if child.Type() == "spread_element" {
				names := tsSkipComments(tsNamed(child))
				if len(names) > 0 {
					c.markForwarded(names[0])
				}
			}
		}
	}
}

func (c *tsContext) markEnvOptions(call *sitter.Node) {
	for _, arg := range tsCallArgs(call) {
		arg = tsUnwrap(arg)
		if arg == nil || arg.Type() != "object" {
			continue
		}
		for _, child := range tsSkipComments(tsNamed(arg)) {
			if child.Type() != "pair" {
				continue
			}
			key := tsField(child, "key")
			value := tsField(child, "value")
			if key == nil || value == nil {
				names := tsSkipComments(tsNamed(child))
				if len(names) >= 2 {
					key, value = names[0], names[1]
				}
			}
			if key != nil && value != nil {
				if s, ok := tsStringValue(key, c.source); ok && s == "env" {
					c.markForwarded(value)
				} else if tsText(key, c.source) == "env" {
					c.markForwarded(value)
				}
			}
		}
	}
}

func (c *tsContext) denoCall(call *sitter.Node) bool {
	callee := tsUnwrap(tsField(call, "function"))
	if callee == nil || callee.Type() != "member_expression" {
		return false
	}
	obj := tsUnwrap(tsField(callee, "object"))
	if !c.isDenoEnv(obj) {
		return false
	}
	method := c.memberProp(callee)
	at := obj
	switch method {
	case "get", "has":
		args := tsCallArgs(call)
		if len(args) == 0 {
			c.unresolved(FamilyEnv, tsLine(at), tsComputedEnvName)
		} else if name, ok := tsStringValue(args[0], c.source); ok {
			c.found(name, tsLine(at), nil)
		} else {
			c.unresolved(FamilyEnv, tsLine(at), tsComputedEnvName)
		}
	case "set", "delete":
		// Writes are not obligations.
	default:
		c.unresolved(FamilyEnv, tsLine(at), tsWholeEnv)
	}
	for _, arg := range tsCallArgs(call) {
		c.walk(arg)
	}
	return true
}

func (c *tsContext) envLibraryUse(n *sitter.Node) bool {
	pkg := ""
	localName := ""
	if n.Type() == "identifier" || n.Type() == "type_identifier" {
		name := tsText(n, c.source)
		if local, ok := c.imports[name]; ok {
			pkg = local.packageName
			localName = name
		}
	}
	if pkg == "" {
		pkg = c.requirePackage(n)
	}
	if pkg == "" || (!tsIsEnvLibrary(pkg) && !tsIsUnsupportedServerPackage(pkg)) {
		return false
	}
	if localName != "" {
		// Skip the import declaration itself: an unused import reads nothing.
		for p := n.Parent(); p != nil; p = p.Parent() {
			if p.Type() == "import_statement" {
				return true
			}
		}
	}
	if pkg == c.requirePackage(n) && n.Type() == "call_expression" {
		parent := n.Parent()
		if parent != nil && parent.Type() == "variable_declarator" && tsField(parent, "value") != nil &&
			tsField(parent, "value").StartByte() == n.StartByte() {
			return true
		}
		if parent != nil && parent.Type() == "expression_statement" {
			return true
		}
	}
	c.reportLibrary(pkg, tsLine(n))
	return true
}

// reportLibrary records the first use of a known library without a detector. Environment
// libraries may read variables for the app; unsupported servers may declare routes.
func (c *tsContext) reportLibrary(pkg string, line uint32) {
	if c.reportedLibs[pkg] {
		return
	}
	if tsIsEnvLibrary(pkg) {
		c.reportedLibs[pkg] = true
		c.unresolved(FamilyEnv, line, "environment is read through "+pkg+", which has no detector")
		return
	}
	if tsIsUnsupportedServerPackage(pkg) {
		c.reportedLibs[pkg] = true
		c.unresolved(FamilyRoute, line, "routes are declared by "+pkg+", which has no detector")
	}
}

// reportPackageEffects covers a library loaded for its side effect with no bound local name:
// `import "x/register"`, `require("x")` and `import("x")`. TypeScript never erases those.
func (c *tsContext) reportPackageEffects() {
	for _, use := range c.out.PackageUses {
		if use.Bare {
			c.reportLibrary(use.PackageName, use.Line)
		}
	}
}

func (c *tsContext) walk(n *sitter.Node) {
	if n == nil {
		return
	}
	switch n.Type() {
	case "import_statement":
		return
	case "variable_declarator":
		c.tsCommanderDeclarator(n)
		c.tsYargsDeclarator(n)
		c.manualDeclarator(n)
		if c.declarator(n) {
			return
		}
	case "assignment_expression":
		if c.assignment(n) {
			return
		}
	case "augmented_assignment_expression":
		// `process.env.X ||= ...` reads X before it writes it; the member branch records that.
	case "unary_expression":
		op := tsField(n, "operator")
		if op != nil && tsText(op, c.source) == "delete" {
			names := tsSkipComments(tsNamed(n))
			if len(names) > 0 {
				arg := names[len(names)-1]
				if arg.Type() == "member_expression" && c.isEnvObject(tsField(arg, "object")) {
					return
				}
				if arg.Type() == "subscript_expression" && c.isEnvObject(tsField(arg, "object")) {
					return
				}
			}
		}
	case "binary_expression":
		c.manualBinary(n)
		left := tsField(n, "left")
		right := tsField(n, "right")
		op := tsField(n, "operator")
		if left != nil && right != nil && op != nil && tsText(op, c.source) == "in" && c.isEnvObject(right) {
			if name, ok := tsStringValue(left, c.source); ok {
				c.envRead(right, name, n, nil)
			} else {
				c.unresolved(FamilyEnv, tsLine(n), tsComputedEnvName)
			}
			return
		}
	case "call_expression":
		c.manualCall(n)
		c.tsCommanderCall(n)
		c.tsYargsCall(n)
		c.tsRouteCall(n)
		if c.isParseArgsCall(n) {
			c.parseArgsCall(n)
		}
		if pkg := c.requirePackage(n); pkg != "" {
			c.noteParserImport(pkg, tsLine(n))
		}
		if pkg := c.importCallPackage(n); pkg != "" {
			c.noteParserImport(pkg, tsLine(n))
		}
		if c.denoCall(n) {
			return
		}
		if c.isLauncher(tsField(n, "function")) {
			c.markEnvOptions(n)
		}
		if c.envLibraryUse(n) {
			// Still visit arguments: an environment read in them is a separate obligation.
		}
	case "switch_statement":
		c.manualSwitch(n)
	case "member_expression":
		if c.member(n) {
			return
		}
	case "subscript_expression":
		if c.subscript(n) {
			return
		}
	case "type_identifier":
		c.envLibraryUse(n)
		return
	case "identifier":
		text := tsText(n, c.source)
		if c.envLibraryUse(n) {
			return
		}
		if parent := n.Parent(); parent != nil {
			switch parent.Type() {
			case "formal_parameters", "required_parameter", "optional_parameter", "catch_clause",
				"rest_pattern", "shorthand_property_identifier_pattern", "export_specifier":
				// Parameter and pattern names are bindings, not uses of an environment alias.
				// Export specifiers are read by the leak pass after this visit.
				return
			}
		}
		if c.argvNames[text] && !c.isAmbiguous(n) {
			if !c.allowedArgv[int(n.StartByte())] {
				c.rawArgv(tsLine(n), "process.argv is read directly")
			}
			return
		}
		if c.envAliases[text] {
			c.wholeEnv(n, n)
			return
		}
		// A bare process object is read by the leak pass after this visit.
	default:
		if c.isEnvObject(n) {
			if !c.forwarded[n.StartByte()] {
				c.wholeEnv(n, n)
			}
			return
		}
	}
	for _, child := range tsNamed(n) {
		c.walk(child)
	}
}
