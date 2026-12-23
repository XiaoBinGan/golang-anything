//go:build cgo

package obligations

// This file is the bounded port of upstream src/obligations/ts/leaks.rs. The rule is
// inverted: the forms that consume a tracked object (member access, an alias declaration, a
// test, addCommand...) are enumerated, and any other reference is a leak. The pass runs after
// the main visit because it needs the imports and the variables that hold a parser object.
//
// It reports:
//   - `process` (and its aliases, globalThis.process, require("process"), import("process"))
//     leaving the file: an Env, Command and Flag site;
//   - the commander or yargs parser object leaving the file: a Command and Flag site;
//   - an exported alias of the environment (`export const env = process.env`,
//     `export { e }`, `export { env } from "process"`): an Env site;
//   - exported `argv` names and re-exports from the process module.
//
// String and comment text cannot reach here because the pass reads syntax nodes only.

import sitter "github.com/smacker/go-tree-sitter"

const (
	tsParserLeak   = "the parser object leaves this file (exported, passed on, stored or returned), so where its commands and flags attach is decided elsewhere"
	tsEnvExported  = "the environment object is exported, so the variables read through it elsewhere cannot be listed"
	tsArgvExported = "process.argv is exported"
)

// tsParserBuilders are the commander and yargs methods upstream treats as returning the
// parser object (itself, or the subcommand for `.command`): a chain ending with one of them
// is still the parser.
var tsParserBuilders = map[string]bool{
	// commander
	"command": true, "addCommand": true, "option": true, "requiredOption": true,
	"addOption": true, "argument": true, "arguments": true, "addArgument": true,
	"description": true, "summary": true, "usage": true, "name": true, "alias": true,
	"aliases": true, "version": true, "action": true, "hook": true, "helpOption": true,
	"helpCommand": true, "addHelpCommand": true, "addHelpText": true,
	"showHelpAfterError": true, "showSuggestionAfterError": true, "allowUnknownOption": true,
	"allowExcessArguments": true, "passThroughOptions": true, "enablePositionalOptions": true,
	"combineFlagAndOptionalValue": true, "configureOutput": true, "configureHelp": true,
	"exitOverride": true, "storeOptionsAsProperties": true, "copyInheritedSettings": true,
	"executableDir": true,
	// yargs
	"options": true, "positional": true, "boolean": true, "string": true, "number": true,
	"array": true, "count": true, "demandOption": true, "demandCommand": true,
	"epilog": true, "epilogue": true, "scriptName": true, "middleware": true, "check": true,
	"commandDir": true, "parserConfiguration": true, "wrap": true, "recommendCommands": true,
	"completion": true, "fail": true, "locale": true, "showHelpOnFail": true,
	"default": true, "describe": true, "choices": true, "coerce": true, "conflicts": true,
	"implies": true, "group": true, "hide": true, "nargs": true, "normalize": true,
	"requiresArg": true, "global": true, "require": true, "required": true, "config": true,
	"pkgConf": true, "exitProcess": true, "help": true, "strict": true, "strictOptions": true,
	"strictCommands": true, "env": true, "example": true, "deprecateOption": true,
	"skipValidation": true, "defaults": true, "demand": true,
}

// findTSLeaks reads the leaks of process and the parser objects after the main visit.
func (c *tsContext) findTSLeaks(root *sitter.Node) {
	if root == nil {
		return
	}
	parsers := c.tsSeedParserValues(root)
	var visit func(*sitter.Node)
	visit = func(n *sitter.Node) {
		if n == nil {
			return
		}
		switch n.Type() {
		case "import_statement", "type_annotation", "type_alias_declaration",
			"interface_declaration", "type_arguments", "type_parameters":
			// Imports bind names, and type positions hold no value.
			return
		case "identifier", "shorthand_property_identifier":
			c.tsLeakIdentifier(n, parsers)
		case "member_expression":
			c.tsLeakGlobalProcessMember(n)
		case "subscript_expression":
			c.tsLeakGlobalProcessSubscript(n)
		case "call_expression":
			c.tsLeakCall(n, parsers)
		case "new_expression":
			if c.tsLeakParserNew(n) {
				c.tsParserUse(n, parsers)
			}
		case "variable_declarator":
			c.tsLeakExportedEnvDeclarator(n)
		case "export_statement":
			c.tsLeakExportStatement(n)
		}
		for _, child := range tsNamed(n) {
			visit(child)
		}
	}
	visit(root)
}

// tsSeedParserValues finds the variables that hold the parser object itself (not the parsed
// result), like upstream parser_values. Declarations and assignments are read to a fixpoint so
// order does not matter.
func (c *tsContext) tsSeedParserValues(root *sitter.Node) map[string]bool {
	names := map[string]bool{}
	if !c.commanderLib && !c.tsYargsActive() {
		return names
	}
	for pass := 0; pass < 8; pass++ {
		before := len(names)
		var visit func(*sitter.Node)
		visit = func(n *sitter.Node) {
			if n == nil {
				return
			}
			switch n.Type() {
			case "variable_declarator":
				name := tsUnwrap(tsField(n, "name"))
				value := tsField(n, "value")
				if name != nil && name.Type() == "identifier" && value != nil {
					local := tsText(name, c.source)
					if c.bindCounts[local] <= 1 && c.tsLeakParserValue(value, names, 0) {
						names[local] = true
					}
				}
			case "assignment_expression":
				op := tsField(n, "operator")
				if op == nil || tsText(op, c.source) == "=" {
					left := tsUnwrap(tsField(n, "left"))
					right := tsField(n, "right")
					if left != nil && left.Type() == "identifier" && right != nil {
						local := tsText(left, c.source)
						if c.bindCounts[local] <= 1 && c.tsLeakParserValue(right, names, 0) {
							names[local] = true
						}
					}
				}
			}
			for _, child := range tsNamed(n) {
				visit(child)
			}
		}
		visit(root)
		if len(names) == before {
			break
		}
	}
	return names
}

func tsLeakSameNode(a, b *sitter.Node) bool {
	if a == nil || b == nil {
		return false
	}
	return a.StartByte() == b.StartByte() && a.EndByte() == b.EndByte() && a.Type() == b.Type()
}

// tsLeakDeclaratorExported reports whether the declarator is part of `export const|let|var`.
func tsLeakDeclaratorExported(decl *sitter.Node) bool {
	declaration := decl.Parent()
	if declaration == nil {
		return false
	}
	if declaration.Type() != "lexical_declaration" && declaration.Type() != "variable_declaration" {
		return false
	}
	return declaration.Parent() != nil && declaration.Parent().Type() == "export_statement"
}

// tsLeakBinding reports whether the identifier is a binding name rather than a reference.
// Binding identifiers are not visited by upstream's leak finder.
func tsLeakBinding(n *sitter.Node) bool {
	parent := n.Parent()
	if parent == nil {
		return false
	}
	switch parent.Type() {
	case "import_clause", "import_specifier", "namespace_import", "formal_parameters",
		"rest_pattern", "array_pattern", "object_pattern", "labeled_statement":
		return true
	case "variable_declarator":
		return tsLeakSameNode(tsField(parent, "name"), n)
	case "required_parameter", "optional_parameter":
		if tsLeakSameNode(tsField(parent, "pattern"), n) {
			return true
		}
		// A default value in the parameter is a reference.
		return !tsLeakSameNode(tsField(parent, "value"), n)
	case "assignment_pattern":
		return tsLeakSameNode(tsField(parent, "left"), n)
	case "pair_pattern":
		return tsLeakSameNode(tsField(parent, "value"), n)
	case "pair":
		// `{ key: value }`: the key is a property name, the value is an expression.
		return tsLeakSameNode(tsField(parent, "key"), n)
	case "function_declaration", "function_expression", "generator_function_declaration",
		"generator_function", "method_definition", "class_declaration", "class":
		return tsLeakSameNode(tsField(parent, "name"), n)
	case "catch_clause":
		return tsLeakSameNode(tsField(parent, "parameter"), n)
	}
	return false
}

// tsLeakConsumed walks up through parentheses, type wrappers, await and optional chaining to
// the first parent that decides whether the value is consumed. It mirrors upstream
// Collector::consumed: an unrecognised parent (argument, return, property, export, spread...)
// is a leak.
func (c *tsContext) tsLeakConsumed(n *sitter.Node, parser bool) bool {
	child := n
	for parent, steps := n.Parent(), 0; parent != nil && steps < 64; parent, steps = parent.Parent(), steps+1 {
		switch parent.Type() {
		case "parenthesized_expression", "as_expression", "satisfies_expression",
			"non_null_expression", "type_assertion", "instantiation_expression",
			"await_expression":
			child = parent
		case "arguments":
			// Tree-sitter wraps call arguments in a node; oxc does not. Continue to the call,
			// where addCommand consumes the parser and every other callee is a leak.
			child = parent
		case "member_expression":
			return tsLeakSameNode(tsField(parent, "object"), child)
		case "subscript_expression":
			// `process[name]` can read `env` or `argv`; `process["env"]` is a static read.
			if !tsLeakSameNode(tsField(parent, "object"), child) {
				return false
			}
			if parser {
				return true
			}
			index := tsUnwrap(tsField(parent, "index"))
			if index == nil {
				return false
			}
			_, ok := tsStringValue(index, c.source)
			return ok
		case "call_expression":
			callee := tsUnwrap(tsField(parent, "function"))
			if tsLeakSameNode(callee, child) {
				return true
			}
			if parser {
				if callee != nil && callee.Type() == "member_expression" && c.memberProp(callee) == "addCommand" {
					return true
				}
			}
			return false
		case "variable_declarator":
			if !tsLeakSameNode(tsField(parent, "value"), child) {
				return true
			}
			name := tsUnwrap(tsField(parent, "name"))
			if name == nil || (name.Type() != "identifier" && name.Type() != "object_pattern") {
				return false
			}
			return !tsLeakDeclaratorExported(parent)
		case "assignment_expression":
			if !tsLeakSameNode(tsField(parent, "right"), child) {
				return true
			}
			left := tsUnwrap(tsField(parent, "left"))
			return left != nil && left.Type() == "identifier"
		case "binary_expression":
			op := ""
			if operator := tsField(parent, "operator"); operator != nil {
				op = tsText(operator, c.source)
			}
			if op == "&&" || op == "||" || op == "??" {
				// Tests and comparisons consume the value; `process || {}` does not.
				return op == "&&" && tsLeakSameNode(tsField(parent, "left"), child)
			}
			return true
		case "unary_expression", "if_statement", "while_statement", "do_statement":
			return true
		case "ternary_expression":
			return tsLeakSameNode(tsField(parent, "condition"), child)
		case "sequence_expression":
			names := tsSkipComments(tsNamed(parent))
			return len(names) > 0 && !tsLeakSameNode(names[len(names)-1], child)
		case "expression_statement":
			return true
		default:
			return false
		}
	}
	return false
}

// tsLeakProcessIdent reports whether the identifier is the global process object or an alias
// of the process module. A local binding named `process` is not the global.
func (c *tsContext) tsLeakProcessIdent(n *sitter.Node) bool {
	if n == nil || n.Type() != "identifier" && n.Type() != "shorthand_property_identifier" {
		return false
	}
	name := tsText(n, c.source)
	return c.processNames[name] || (name == "process" && c.bindCounts[name] == 0)
}

func (c *tsContext) tsProcessUse(n *sitter.Node) {
	if c.tsLeakConsumed(n, false) {
		return
	}
	c.processLeak(n)
}

func (c *tsContext) tsParserIdent(name string, parsers map[string]bool) bool {
	if c.bindCounts[name] > 1 {
		return false
	}
	if parsers[name] {
		return true
	}
	if !c.commanderLib {
		return false
	}
	imp, ok := c.imports[name]
	return ok && tsCommanderPackage(imp.packageName) && imp.imported == "program"
}

func (c *tsContext) tsParserUse(n *sitter.Node, parsers map[string]bool) {
	if c.tsLeakConsumed(n, true) {
		return
	}
	c.unresolvedCLI(tsLine(n), tsParserLeak)
}

// tsLeakParserNew reports `new Command(...)` in a file that imports commander.
func (c *tsContext) tsLeakParserNew(n *sitter.Node) bool {
	if n == nil || !c.commanderLib {
		return false
	}
	ctor := tsUnwrap(tsField(n, "constructor"))
	return ctor != nil && ctor.Type() == "identifier" && tsText(ctor, c.source) == "Command"
}

// tsLeakParserCall reports `createCommand(...)`, `yargs(...)`, or a builder method called on
// the parser object itself.
func (c *tsContext) tsLeakParserCall(n *sitter.Node, parsers map[string]bool, depth int) bool {
	if n == nil || depth > 48 {
		return false
	}
	callee := tsUnwrap(tsField(n, "function"))
	if callee == nil {
		return false
	}
	switch callee.Type() {
	case "member_expression":
		method := c.memberProp(callee)
		if !tsParserBuilders[method] {
			return false
		}
		return c.tsLeakParserValue(tsField(callee, "object"), parsers, depth+1)
	case "identifier":
		name := tsText(callee, c.source)
		imp, ok := c.imports[name]
		if !ok {
			return false
		}
		if c.commanderLib && tsCommanderPackage(imp.packageName) {
			return imp.imported == "createCommand"
		}
		if c.tsYargsActive() && imp.packageName == "yargs" {
			return imp.imported == ""
		}
		return false
	case "call_expression":
		return c.tsYargsActive() && c.requirePackage(callee) == "yargs"
	}
	return false
}

// tsLeakParserValue reports whether the expression returns the commander or yargs parser
// object (not its parse result).
func (c *tsContext) tsLeakParserValue(n *sitter.Node, parsers map[string]bool, depth int) bool {
	if depth > 48 {
		return false
	}
	n = tsUnwrap(n)
	if n == nil {
		return false
	}
	switch n.Type() {
	case "identifier":
		return c.tsParserIdent(tsText(n, c.source), parsers)
	case "new_expression":
		return c.tsLeakParserNew(n)
	case "call_expression":
		return c.tsLeakParserCall(n, parsers, depth+1)
	case "member_expression":
		return c.memberProp(n) == "program" && c.tsCommanderModule(tsField(n, "object"))
	}
	return false
}

func (c *tsContext) tsLeakIdentifier(n *sitter.Node, parsers map[string]bool) {
	if tsLeakBinding(n) {
		return
	}
	if c.tsLeakProcessIdent(n) {
		c.tsProcessUse(n)
	} else if n.Type() == "identifier" || n.Type() == "shorthand_property_identifier" {
		name := tsText(n, c.source)
		if c.tsParserIdent(name, parsers) {
			c.tsParserUse(n, parsers)
		}
	}
	parent := n.Parent()
	if parent == nil || parent.Type() != "export_specifier" {
		return
	}
	// Only the local name of a specifier is exported; the alias is not a reference.
	if !tsLeakSameNode(tsField(parent, "name"), n) {
		return
	}
	if c.tsExportFromProcess(parent) {
		return
	}
	name := tsText(n, c.source)
	if c.envAliases[name] {
		c.unresolved(FamilyEnv, tsLine(n), tsEnvExported)
	}
	if c.argvNames[name] {
		c.rawArgv(tsLine(n), tsArgvExported)
	}
}

// tsExportFromProcess reports whether the specifier belongs to `export {...} from "process"`.
func (c *tsContext) tsExportFromProcess(specifier *sitter.Node) bool {
	clause := specifier.Parent()
	if clause == nil || clause.Type() != "export_clause" {
		return false
	}
	statement := clause.Parent()
	if statement == nil || statement.Type() != "export_statement" {
		return false
	}
	source := tsField(statement, "source")
	if source == nil {
		return false
	}
	spec, ok := tsStringValue(source, c.source)
	return ok && tsModuleHead(spec) == "process"
}

func (c *tsContext) tsLeakGlobalProcessMember(n *sitter.Node) {
	obj := tsUnwrap(tsField(n, "object"))
	if obj == nil || obj.Type() != "identifier" {
		return
	}
	name := tsText(obj, c.source)
	if (name == "globalThis" || name == "global") && c.memberProp(n) == "process" {
		c.tsProcessUse(n)
	}
}

func (c *tsContext) tsLeakGlobalProcessSubscript(n *sitter.Node) {
	obj := tsUnwrap(tsField(n, "object"))
	if obj == nil || obj.Type() != "identifier" {
		return
	}
	name := tsText(obj, c.source)
	if name != "globalThis" && name != "global" {
		return
	}
	index := tsUnwrap(tsField(n, "index"))
	if index == nil {
		return
	}
	if prop, ok := tsStringValue(index, c.source); ok && prop == "process" {
		c.tsProcessUse(n)
	}
}

func tsLeakAwaited(n *sitter.Node) bool {
	parent := n.Parent()
	for parent != nil && parent.Type() == "parenthesized_expression" {
		parent = parent.Parent()
	}
	return parent != nil && parent.Type() == "await_expression"
}

func (c *tsContext) tsLeakCall(n *sitter.Node, parsers map[string]bool) {
	if pkg := c.requirePackage(n); pkg == "process" {
		c.tsProcessUse(n)
		return
	}
	if pkg := c.importCallPackage(n); pkg == "process" {
		if tsLeakAwaited(n) {
			c.tsProcessUse(n)
		} else {
			// The promise leaves without seeing what is read from it.
			c.processLeak(n)
		}
		return
	}
	if c.tsLeakParserCall(n, parsers, 0) {
		c.tsParserUse(n, parsers)
	}
}

// tsLeakExportedEnvDeclarator reports `export const env = process.env` (and the other whole
// environment objects) as an exported environment alias.
func (c *tsContext) tsLeakExportedEnvDeclarator(n *sitter.Node) {
	if !tsLeakDeclaratorExported(n) {
		return
	}
	name := tsUnwrap(tsField(n, "name"))
	value := tsField(n, "value")
	if name == nil || name.Type() != "identifier" || value == nil {
		return
	}
	if c.isEnvObject(value) {
		c.unresolved(FamilyEnv, tsLine(n), tsEnvExported)
	}
}

// tsLeakExportStatement reads `export {...} from "process"` and `export * from "process"`.
func (c *tsContext) tsLeakExportStatement(n *sitter.Node) {
	source := tsField(n, "source")
	if source == nil {
		return
	}
	spec, ok := tsStringValue(source, c.source)
	if !ok || tsModuleHead(spec) != "process" {
		return
	}
	var clause *sitter.Node
	for _, child := range tsSkipComments(tsNamed(n)) {
		if child.Type() == "export_clause" {
			clause = child
			break
		}
	}
	if clause == nil {
		c.processLeak(n)
		return
	}
	for _, specifier := range tsSkipComments(tsNamed(clause)) {
		if specifier.Type() != "export_specifier" {
			continue
		}
		nameNode := specifier.ChildByFieldName("name")
		if nameNode == nil {
			names := tsSkipComments(tsNamed(specifier))
			if len(names) == 0 {
				continue
			}
			nameNode = names[0]
		}
		local, ok := tsStringValue(nameNode, c.source)
		if !ok {
			local = tsText(nameNode, c.source)
		}
		switch local {
		case "env":
			c.unresolved(FamilyEnv, tsLine(specifier), tsEnvExported)
		case "argv":
			c.rawArgv(tsLine(specifier), tsArgvExported)
		case "default":
			c.processLeak(specifier)
		}
	}
}
