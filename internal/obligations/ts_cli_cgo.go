//go:build cgo

package obligations

// This file is the bounded TypeScript/JavaScript CLI surface chunk: node:util parseArgs flags,
// hand-read process/Bun/Deno arguments, and parsers without a detector. It follows upstream
// src/obligations/ts/cli.rs for those forms only. Every parser left in tsUnsupportedParsers
// stays unresolved at its runtime import; commander and yargs are read by the bounded
// detectors in ts_commander_cgo.go and ts_yargs_cgo.go. A file with no parser and no argv read
// is enumerated as having no command or flag surface.

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
)

const (
	tsNotLiteralName       = "option name is not a string literal"
	tsUndeclaredArgs       = "the parser accepts arguments it does not declare, so they are read by hand"
	tsParseArgsPositionals = "positionals of parseArgs are read by hand"
)

// tsImportRuntime reports whether an import declaration loads its package at runtime. A
// type-only import or a clause made only of `type` specifiers is erased by TypeScript.
func tsImportRuntime(n *sitter.Node, source []byte) bool {
	if n == nil {
		return false
	}
	text := strings.TrimSpace(tsText(n, source))
	if strings.HasPrefix(text, "import type") || strings.HasPrefix(text, "import typeof") {
		return false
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
	if clause == nil || clause.Type() == "identifier" {
		return true
	}
	sawValue := false
	sawNamed := false
	sawSpec := false
	for _, part := range tsSkipComments(tsNamed(clause)) {
		switch part.Type() {
		case "namespace_import", "identifier":
			sawValue = true
		case "named_imports":
			sawNamed = true
			for _, spec := range tsSkipComments(tsNamed(part)) {
				if spec.Type() != "import_specifier" {
					continue
				}
				sawSpec = true
				fields := strings.Fields(tsText(spec, source))
				if len(fields) == 0 || fields[0] != "type" {
					sawValue = true
				}
			}
		}
	}
	// A bare side-effect import has no clause and runs; an empty `{}` clause also runs. A
	// named clause whose every specifier is `type` is erased.
	return sawValue || !sawNamed || !sawSpec
}

func (c *tsContext) noteParserImport(pkg string, line uint32) {
	// Every path reaching here is a runtime import (static, require or dynamic import).
	// Type-only imports are filtered before this call and must not activate a framework.
	c.runtimePkgs[pkg] = true
	if !tsIsUnsupportedParser(pkg) {
		return
	}
	if previous, ok := c.parserImports[pkg]; !ok || line < previous {
		c.parserImports[pkg] = line
	}
	c.out.HasCLI = true
}

// reportParserImports reports each unread parser once, at the first import or require.
func (c *tsContext) reportParserImports() {
	type entry struct {
		pkg  string
		line uint32
	}
	entries := make([]entry, 0, len(c.parserImports))
	for pkg, line := range c.parserImports {
		entries = append(entries, entry{pkg: pkg, line: line})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].line != entries[j].line {
			return entries[i].line < entries[j].line
		}
		return entries[i].pkg < entries[j].pkg
	})
	for _, e := range entries {
		c.unresolvedCLI(e.line, fmt.Sprintf("arguments are parsed by %s, which has no detector", e.pkg))
	}
}

// unresolvedCLI marks a site that hides both flags and subcommands.
func (c *tsContext) unresolvedCLI(line uint32, reason string) {
	c.out.HasCLI = true
	c.unresolved(FamilyFlag, line, reason)
	c.unresolved(FamilyCommand, line, reason)
}

func (c *tsContext) rawArgv(line uint32, reason string) {
	c.unresolvedCLI(line, reason)
}

func tsArgvReason(owner, property string) string {
	switch owner + "." + property {
	case "process.argv":
		return "process.argv is read directly"
	case "Bun.argv":
		return "Bun.argv is read directly"
	case "Deno.args":
		return "Deno.args is read directly"
	}
	return ""
}

// argvOwner returns process (including aliases), Bun or Deno when the expression is that
// global object. A locally bound Bun or Deno is not the global.
func (c *tsContext) argvOwner(n *sitter.Node) (string, bool) {
	n = tsUnwrap(n)
	if n == nil {
		return "", false
	}
	if c.isProcess(n, 0) {
		return "process", true
	}
	if n.Type() == "identifier" {
		name := tsText(n, c.source)
		if (name == "Bun" || name == "Deno") && c.bindCounts[name] == 0 {
			return name, true
		}
	}
	return "", false
}

func (c *tsContext) argvMemberReason(n *sitter.Node) (string, string, bool) {
	n = tsUnwrap(n)
	if n == nil || n.Type() != "member_expression" {
		return "", "", false
	}
	owner, ok := c.argvOwner(tsField(n, "object"))
	if !ok {
		return "", "", false
	}
	reason := tsArgvReason(owner, c.memberProp(n))
	if reason == "" {
		return "", "", false
	}
	return reason, owner, true
}

// argvAllowed reports the executable/script slots process.argv[0] and process.argv[1], and an
// argument expression already given to parseArgs.
func (c *tsContext) argvAllowed(n *sitter.Node, owner string) bool {
	if c.allowedArgv[int(n.StartByte())] {
		return true
	}
	if owner != "process" && owner != "Bun" {
		return false
	}
	parent := n.Parent()
	if parent == nil || parent.Type() != "subscript_expression" {
		return false
	}
	object := tsField(parent, "object")
	if object == nil || object.StartByte() != n.StartByte() {
		return false
	}
	index := tsUnwrap(tsField(parent, "index"))
	if index == nil || index.Type() != "number" {
		return false
	}
	value, err := strconv.ParseFloat(strings.TrimSpace(tsText(index, c.source)), 64)
	return err == nil && (value == 0 || value == 1)
}

// argvStart returns the start byte of the argument expression: process.argv, Bun.argv,
// Deno.args, or a name imported from process as argv.
func (c *tsContext) argvStart(n *sitter.Node) (int, bool) {
	n = tsUnwrap(n)
	if n == nil {
		return 0, false
	}
	if n.Type() == "identifier" {
		if c.argvNames[tsText(n, c.source)] && !c.isAmbiguous(n) {
			return int(n.StartByte()), true
		}
		return 0, false
	}
	if _, _, ok := c.argvMemberReason(n); ok {
		return int(n.StartByte()), true
	}
	return 0, false
}

// argvPassed is the arguments as they are: argv, argv.slice(...) or hideBin(argv).
func (c *tsContext) argvPassed(n *sitter.Node) (int, bool) {
	for depth := 0; depth < 64; depth++ {
		n = tsUnwrap(n)
		if n == nil {
			return 0, false
		}
		if start, ok := c.argvStart(n); ok {
			return start, true
		}
		if n.Type() != "call_expression" {
			return 0, false
		}
		callee := tsUnwrap(tsField(n, "function"))
		if callee == nil {
			return 0, false
		}
		if callee.Type() == "member_expression" && c.memberProp(callee) == "slice" {
			n = tsField(callee, "object")
			continue
		}
		if callee.Type() == "identifier" && tsText(callee, c.source) == "hideBin" {
			args := tsCallArgs(n)
			if len(args) == 0 {
				return 0, false
			}
			n = args[0]
			continue
		}
		return 0, false
	}
	return 0, false
}

// argvDestructure marks `const { argv } = process` (and Bun.argv/Deno.args) as a raw read.
func (c *tsContext) argvDestructure(init, pattern *sitter.Node) bool {
	owner, ok := c.argvOwner(init)
	if !ok {
		return false
	}
	pattern = tsUnwrap(pattern)
	if pattern == nil || pattern.Type() != "object_pattern" {
		return false
	}
	marked := false
	for _, child := range tsSkipComments(tsNamed(pattern)) {
		switch child.Type() {
		case "shorthand_property_identifier_pattern", "shorthand_property_identifier":
			if reason := tsArgvReason(owner, tsText(child, c.source)); reason != "" {
				c.rawArgv(tsLine(child), reason)
				marked = true
			}
		case "pair_pattern", "object_assignment_pattern":
			key := tsField(child, "key")
			if key == nil {
				names := tsSkipComments(tsNamed(child))
				if len(names) == 0 {
					continue
				}
				key = names[0]
			}
			prop, ok := c.tsKeyName(key)
			if !ok {
				continue
			}
			if reason := tsArgvReason(owner, prop); reason != "" {
				c.rawArgv(tsLine(child), reason)
				marked = true
			}
		}
	}
	return marked
}

func (c *tsContext) tsKeyName(key *sitter.Node) (string, bool) {
	key = tsUnwrap(key)
	if key == nil {
		return "", false
	}
	switch key.Type() {
	case "string", "template_string":
		return tsStringValue(key, c.source)
	case "property_identifier", "identifier", "shorthand_property_identifier",
		"shorthand_property_identifier_pattern":
		return tsText(key, c.source), true
	}
	return "", false
}

func (c *tsContext) tsObject(n *sitter.Node) *sitter.Node {
	n = tsUnwrap(n)
	if n == nil || n.Type() != "object" {
		return nil
	}
	return n
}

func (c *tsContext) tsObjectHasSpread(object *sitter.Node) bool {
	for _, child := range tsSkipComments(tsNamed(object)) {
		if child.Type() == "spread_element" {
			return true
		}
	}
	return false
}

// tsObjectGet returns the value of the first literal-named property.
func (c *tsContext) tsObjectGet(object *sitter.Node, name string) (*sitter.Node, bool) {
	if object == nil {
		return nil, false
	}
	for _, child := range tsSkipComments(tsNamed(object)) {
		switch child.Type() {
		case "pair":
			key := tsField(child, "key")
			value := tsField(child, "value")
			if key == nil || value == nil {
				names := tsSkipComments(tsNamed(child))
				if len(names) < 2 {
					continue
				}
				key, value = names[0], names[1]
			}
			if keyName, ok := c.tsKeyName(key); ok && keyName == name {
				return value, true
			}
		case "shorthand_property_identifier":
			if tsText(child, c.source) == name {
				return child, true
			}
		case "method_definition":
			key := tsField(child, "name")
			if key == nil {
				names := tsSkipComments(tsNamed(child))
				if len(names) > 0 {
					key = names[0]
				}
			}
			if keyName, ok := c.tsKeyName(key); ok && keyName == name {
				return child, true
			}
		}
	}
	return nil, false
}

func tsBoolLiteral(n *sitter.Node) (bool, bool) {
	n = tsUnwrap(n)
	if n == nil {
		return false, false
	}
	switch n.Type() {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	return false, false
}

// tsStrictness is 1 for an explicit or default strict parser, 0 for strict:false, and -1 when
// the value is not a literal or a spread can change it.
func (c *tsContext) tsStrictness(config *sitter.Node) int {
	if value, ok := c.tsObjectGet(config, "strict"); ok {
		if b, ok := tsBoolLiteral(value); ok {
			if b {
				return 1
			}
			return 0
		}
		return -1
	}
	if c.tsObjectHasSpread(config) {
		return -1
	}
	return 1
}

// tsTexts reads a string or an array of strings; any other element makes the list unknown.
func (c *tsContext) tsTexts(n *sitter.Node) ([]string, bool) {
	n = tsUnwrap(n)
	if n == nil {
		return nil, false
	}
	if n.Type() == "array" {
		var out []string
		for _, child := range tsSkipComments(tsNamed(n)) {
			text, ok := tsStringValue(child, c.source)
			if !ok {
				return nil, false
			}
			out = append(out, text)
		}
		return out, true
	}
	text, ok := tsStringValue(n, c.source)
	if !ok {
		return nil, false
	}
	return []string{text}, true
}

func tsDashed(name string) string {
	if strings.HasPrefix(name, "-") {
		return name
	}
	if len([]rune(name)) == 1 {
		return "-" + name
	}
	return "--" + name
}

// tsParseArgsOption reads one entry of parseArgs's options object.
func (c *tsContext) tsParseArgsOption(name string, value *sitter.Node, line uint32) {
	options := c.tsObject(value)
	var aliases []string
	kind := ""
	if options != nil {
		for _, key := range []string{"alias", "short"} {
			if v, ok := c.tsObjectGet(options, key); ok {
				if list, ok := c.tsTexts(v); ok {
					for _, alias := range list {
						aliases = append(aliases, tsDashed(alias))
					}
				}
			}
		}
		if v, ok := c.tsObjectGet(options, "type"); ok {
			if text, ok := tsStringValue(v, c.source); ok {
				kind = "(" + text + ")"
			}
		}
	}
	parts := []string{}
	if len(aliases) > 0 {
		parts = append(parts, strings.Join(aliases, " "))
	}
	if kind != "" {
		parts = append(parts, kind)
	}
	var detail *string
	if len(parts) > 0 {
		d := strings.Join(parts, " ")
		detail = &d
	}
	c.foundIn(FamilyFlag, "--"+name, line, detail, nil)
}

func (c *tsContext) tsParseArgsOptions(object *sitter.Node) {
	for _, child := range tsSkipComments(tsNamed(object)) {
		switch child.Type() {
		case "spread_element":
			c.unresolved(FamilyFlag, tsLine(object), "options object contains a spread, so its flags cannot be listed")
		case "pair":
			key := tsField(child, "key")
			value := tsField(child, "value")
			if key == nil || value == nil {
				names := tsSkipComments(tsNamed(child))
				if len(names) < 2 {
					continue
				}
				key, value = names[0], names[1]
			}
			name, ok := c.tsKeyName(key)
			if !ok {
				c.unresolved(FamilyFlag, tsLine(child), tsNotLiteralName)
				continue
			}
			c.tsParseArgsOption(name, value, tsLine(child))
		case "shorthand_property_identifier":
			c.tsParseArgsOption(tsText(child, c.source), nil, tsLine(child))
		case "method_definition":
			key := tsField(child, "name")
			if key == nil {
				names := tsSkipComments(tsNamed(child))
				if len(names) > 0 {
					key = names[0]
				}
			}
			name, ok := c.tsKeyName(key)
			if !ok {
				c.unresolved(FamilyFlag, tsLine(child), tsNotLiteralName)
				continue
			}
			c.tsParseArgsOption(name, nil, tsLine(child))
		}
	}
}

func (c *tsContext) utilImported() bool {
	return c.utilRuntime
}

func (c *tsContext) isUtilModule(n *sitter.Node) bool {
	n = tsUnwrap(n)
	if n == nil {
		return false
	}
	switch n.Type() {
	case "identifier":
		if !c.utilRuntime {
			return false
		}
		imp, ok := c.imports[tsText(n, c.source)]
		return ok && imp.packageName == "util" && imp.imported == ""
	case "call_expression":
		return c.requirePackage(n) == "util" || c.importCallPackage(n) == "util"
	case "member_expression":
		if c.memberProp(n) == "default" {
			return c.isUtilModule(tsField(n, "object"))
		}
	case "await_expression":
		names := tsSkipComments(tsNamed(n))
		return len(names) > 0 && c.isUtilModule(names[0])
	}
	return false
}

// isParseArgsCall recognises parseArgs of node:util: a bare import under that name, a module
// object imported or required, or a named import under an alias.
func (c *tsContext) isParseArgsCall(call *sitter.Node) bool {
	callee := tsUnwrap(tsField(call, "function"))
	if callee == nil {
		return false
	}
	if callee.Type() == "identifier" {
		name := tsText(callee, c.source)
		if !c.utilRuntime {
			return false
		}
		if imp, ok := c.imports[name]; ok {
			return imp.packageName == "util" && imp.imported == "parseArgs"
		}
		return name == "parseArgs"
	}
	if callee.Type() == "member_expression" && c.memberProp(callee) == "parseArgs" {
		return c.isUtilModule(tsField(callee, "object"))
	}
	return false
}

func (c *tsContext) parseArgsCall(call *sitter.Node) {
	c.out.HasCLI = true
	c.recognise(FamilyFlag, "parseArgs")
	line := tsLine(call)
	args := tsCallArgs(call)
	var config *sitter.Node
	if len(args) > 0 {
		config = c.tsObject(args[0])
	}

	// Positionals: without allowPositionals they are a command only when strictness rules
	// them out; otherwise they are read by hand and the command surface is unresolved.
	positionals := -1
	switch {
	case len(args) == 0:
		positionals = 0
	case config == nil:
		positionals = -1
	default:
		if value, ok := c.tsObjectGet(config, "allowPositionals"); ok {
			if b, ok := tsBoolLiteral(value); ok {
				if b {
					positionals = 1
				} else {
					positionals = 0
				}
			}
		} else if !c.tsObjectHasSpread(config) {
			switch c.tsStrictness(config) {
			case 1:
				positionals = 0
			case 0:
				positionals = 1
			}
		}
	}
	if positionals == 0 {
		c.recognise(FamilyCommand, "parseArgs")
	} else {
		c.unresolved(FamilyCommand, line, tsParseArgsPositionals)
	}

	if len(args) == 0 {
		return
	}
	if config == nil {
		c.unresolved(FamilyFlag, line, "parseArgs configuration is not an object literal")
		return
	}
	if c.tsObjectHasSpread(config) {
		c.unresolved(FamilyFlag, line, "parseArgs configuration contains a spread")
	}
	if c.tsStrictness(config) != 1 {
		c.unresolved(FamilyFlag, line, tsUndeclaredArgs)
	}
	if value, ok := c.tsObjectGet(config, "tokens"); ok {
		if b, ok := tsBoolLiteral(value); !ok || b {
			c.unresolved(FamilyFlag, line, "parseArgs tokens are read by hand")
		}
	}
	if value, ok := c.tsObjectGet(config, "options"); ok {
		if options := c.tsObject(value); options != nil {
			c.tsParseArgsOptions(options)
		} else {
			c.unresolved(FamilyFlag, line, "parseArgs options is not an object literal")
		}
	}
	// process.argv passed as parseArgs's own args is not a hand read.
	if value, ok := c.tsObjectGet(config, "args"); ok {
		if start, ok := c.argvPassed(value); ok {
			c.allowedArgv[start] = true
		}
	}
}
