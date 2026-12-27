//go:build cgo

package obligations

import (
	"strconv"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
)

const (
	pyPositional          = "positional"
	pyPositionalRemainder = "positional remainder"
	pyOptionRemainder     = "takes the rest of the line"
)

// call is the dispatch for every ordinary call. Decorator-only syntax has already been consumed by
// decoratedDefinition and is not visited as a call.
func (c *pythonContext) call(n *sitter.Node, scope uintptr, inMain bool) {
	fn := pyField(n, "function")
	q := c.callQualified(fn, scope)
	c.dynamicImport(n)

	if q == "argparse.ArgumentParser" {
		c.recognised(FamilyCommand, "argparse")
		c.recognised(FamilyFlag, "argparse")
		c.out.HasCLI = true
	}
	if q == "click.command" || q == "click.group" || q == "typer.Typer" {
		c.recognised(FamilyCommand, strings.Split(q, ".")[0])
		c.recognised(FamilyFlag, strings.Split(q, ".")[0])
	}
	// Environment reads can contain nested calls; walking continues below so those are visited too.
	c.envFromCall(n, scope)
	c.expansionCall(n)
	c.configCall(n)
	if q == "os.environ.copy" {
		c.recognised(FamilyEnv, "os")
		c.unresolved(FamilyEnv, pyLine(n), "the whole environment is read, not named variables")
	}
	c.typerCallSite(n, scope, inMain)
	c.qualifiedRouteCall(n, scope)
	c.handCall(n)
	c.libraryCall(n)
	// A supported web object's registration methods are either enumerated or filed as an
	// unenumerated route. Decorators are the common form; these calls cover add_url_rule,
	// add_api_route, include_router and mount.
	if fn != nil && fn.Type() == "attribute" {
		obj := pyField(fn, "object")
		methodNode := pyField(fn, "attribute")
		if obj != nil && methodNode != nil {
			if v, ok := c.value(obj, scope); ok && v.kind == pyWeb {
				c.webMethod(n, v, pyText(methodNode, c.source), scope)
			}
			if v, ok := c.value(obj, scope); ok && v.kind == pyTyper {
				if method := pyText(methodNode, c.source); method == "add_typer" {
					if key, ok := c.typerReceiver(obj, scope); ok {
						c.typerLink(n, key, scope)
					}
				}
			}
			if v, ok := c.value(obj, scope); ok && (v.kind == pyParser || v.kind == pySubparsers) {
				c.argparseMethod(n, v, pyText(methodNode, c.source), scope)
			}
			if methodNode != nil && pyText(methodNode, c.source) == "main" {
				if name := c.pyIdentifier(obj); name != "" {
					if _, ok := c.clickDefs[name]; ok {
						c.out.HasCLI = true
					}
				}
			}
		}
	}
	if fn != nil && fn.Type() == "identifier" {
		if _, ok := c.clickDefs[pyText(fn, c.source)]; ok && (inMain || scope == c.root.ID()) {
			c.out.HasCLI = true
		}
	}
}

func (c *pythonContext) pyIdentifier(n *sitter.Node) string {
	if n != nil && n.Type() == "identifier" {
		return pyText(n, c.source)
	}
	return ""
}

func (c *pythonContext) argparseMethod(call *sitter.Node, receiver pythonVar, method string, scope uintptr) {
	line := pyLine(call)
	switch method {
	case "add_argument":
		c.argparseArgument(call, receiver.command)
	case "add_parser":
		c.argparseSubparser(call, receiver)
	case "add_subparsers":
		c.recognised(FamilyCommand, "argparse")
		c.recognised(FamilyFlag, "argparse")
	case "parse_args":
		c.out.HasCLI = true
	case "parse_known_args":
		c.out.HasCLI = true
		c.unresolved(FamilyFlag, line, "parse_known_args leaves arguments it does not declare to the program")
	case "add_argument_group", "add_mutually_exclusive_group", "set_defaults", "print_help", "print_usage", "format_help", "format_usage", "error", "exit", "register":
		c.recognised(FamilyFlag, "argparse")
	default:
		// A parser method this bounded reader does not follow can change accepted options. It is
		// an unresolved site, never silently treated as inert.
		if strings.HasPrefix(method, "add_") || strings.HasPrefix(method, "_add") {
			reason := "argparse method " + method + "() is not followed by this bounded detector"
			c.unresolved(FamilyFlag, line, reason)
			if receiver.kind == pySubparsers {
				c.unresolved(FamilyCommand, line, reason)
			}
		}
	}
}

func (c *pythonContext) argparseSubparser(call *sitter.Node, receiver pythonVar) {
	line := pyLine(call)
	c.recognised(FamilyCommand, "argparse")
	args := c.args(call)
	nameNode := args.positionalAt(0)
	if nameNode == nil {
		nameNode = args.keyword("name")
	}
	name, ok := c.literalString(nameNode)
	if !ok || name == "" {
		c.unresolved(FamilyCommand, line, "command name is not a string literal")
		return
	}
	var detail *string
	if aliasesNode := args.keyword("aliases"); aliasesNode != nil {
		aliases, ok := c.literalStrings(aliasesNode)
		if !ok {
			c.unresolved(FamilyFlag, line, "command aliases are not string literals")
		} else if len(aliases) > 0 {
			value := "aliases: " + strings.Join(aliases, ", ")
			detail = &value
		}
	}
	path := joinCommand(receiver.command, name)
	c.found(FamilyCommand, path, line, nil, detail)
}

func (c *pythonContext) argparseArgument(call *sitter.Node, command string) {
	line := pyLine(call)
	args := c.args(call)
	c.recognised(FamilyFlag, "argparse")
	if len(args.positional) == 0 {
		if args.splat {
			c.unresolved(FamilyFlag, line, "option arguments are unpacked from a value; their names are not known")
		}
		return
	}
	first, ok := c.literalString(args.positional[0])
	if !ok || first == "" {
		c.unresolved(FamilyFlag, line, "option names are not string literals")
		return
	}
	if args.splat {
		c.unresolved(FamilyFlag, line, "option arguments are unpacked from a value; their names are not known")
	}
	isOption := strings.HasPrefix(first, "-")
	var scope *string
	if command != "" {
		scope = &command
	}
	if isOption {
		var spellings []string
		for _, p := range args.positional {
			s, ok := c.literalString(p)
			if !ok {
				c.unresolved(FamilyFlag, line, "option names are not string literals")
				continue
			}
			spellings = append(spellings, s)
		}
		primary, detail := pyFlagNames(spellings)
		if primary == "" {
			return
		}
		if c.isBooleanOptional(args.keyword("action")) {
			negated := "--no-" + strings.TrimLeft(primary, "-")
			if detail != "" {
				detail += ", " + negated
			} else {
				detail = negated
			}
		}
		if _, _, remainder := c.positionalArity(args); remainder {
			if detail != "" {
				detail += "; " + pyOptionRemainder
			} else {
				detail = pyOptionRemainder
			}
		}
		c.found(FamilyFlag, primary, line, scope, pyStringPtr(detail))
		return
	}
	optional, variadic, remainder := c.positionalArity(args)
	name := pyPositionalName(first, optional, variadic)
	kind := pyPositional
	if remainder {
		kind = pyPositionalRemainder
	}
	c.found(FamilyFlag, name, line, scope, &kind)
}

func pyStringPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// pyFlagNames chooses the first long spelling, otherwise the first spelling. The remaining names
// stay in the detail, matching upstream flag_names.
func pyFlagNames(spellings []string) (string, string) {
	primary := ""
	for _, s := range spellings {
		if strings.HasPrefix(s, "--") {
			primary = s
			break
		}
	}
	if primary == "" && len(spellings) > 0 {
		primary = spellings[0]
	}
	var rest []string
	for _, s := range spellings {
		if s != primary {
			rest = append(rest, s)
		}
	}
	return primary, strings.Join(rest, ", ")
}

func pyPositionalName(name string, optional, variadic bool) string {
	dots := ""
	if variadic {
		dots = "..."
	}
	if optional {
		return "[" + name + dots + "]"
	}
	return "<" + name + dots + ">"
}

// positionalArity reads nargs as upstream argparse.rs does: optional, variadic, and whether it can
// swallow options that follow it. An unreadable nargs is conservatively a remainder.
func (c *pythonContext) positionalArity(args pyArgs) (optional, variadic, remainder bool) {
	n := args.keyword("nargs")
	if n == nil {
		return false, false, false
	}
	if q := c.callQualified(n, 0); q != "" {
		switch lastQualified(q) {
		case "REMAINDER":
			return true, true, true
		case "PARSER":
			return false, true, true
		case "OPTIONAL":
			return true, false, false
		case "ZERO_OR_MORE":
			return true, true, false
		case "ONE_OR_MORE":
			return false, true, false
		}
	}
	if s, ok := c.literalString(n); ok {
		switch s {
		case "?":
			return true, false, false
		case "*":
			return true, true, false
		case "+":
			return false, true, false
		case "...":
			return true, true, true
		case "A...":
			return false, true, true
		default:
			return false, false, false
		}
	}
	switch pyText(n, c.source) {
	case "None":
		return false, false, false
	case "?": // unreachable for a string; guarded by literalString above
		return true, false, false
	}
	if n.Type() == "integer" {
		if s, err := strconv.Atoi(pyText(n, c.source)); err == nil {
			return false, s > 1, false
		}
	}
	return false, false, true
}

func lastQualified(q string) string {
	if i := strings.LastIndexByte(q, '.'); i >= 0 {
		return q[i+1:]
	}
	return q
}

func (c *pythonContext) isBooleanOptional(action *sitter.Node) bool {
	if action == nil {
		return false
	}
	return c.callQualified(action, 0) == "argparse.BooleanOptionalAction"
}

// ---- click ------------------------------------------------------------------------------------

type pyClickDecorators struct {
	command *pyClickCommand
	options []*sitter.Node
	args    []*sitter.Node
	other   []string
}

type pyClickCommand struct {
	kind   string // "command" or "group"
	name   string
	parent string
	line   uint32
	call   *sitter.Node
}

// clickDecorators reads @click.command/group, @group.command/group and @click.option/argument.
// Click applies decorators bottom-up, but command identity and parent membership do not depend on
// parameter order: names come from literals and the decorated function. Options are emitted after
// the command scope is known.
func (c *pythonContext) clickDecorators(decorators []*sitter.Node, fnName string, scope uintptr) {
	var info pyClickDecorators
	for _, dec := range decorators {
		expr := dec.NamedChild(0)
		if expr == nil {
			continue
		}
		if expr.Type() != "call" {
			continue
		}
		fn := pyField(expr, "function")
		if fn == nil || fn.Type() != "attribute" {
			continue
		}
		obj := pyField(fn, "object")
		attr := pyField(fn, "attribute")
		if obj == nil || attr == nil {
			continue
		}
		method := pyText(attr, c.source)
		q := c.callQualified(fn, scope)
		switch {
		case q == "click.command" || q == "click.group":
			info.command = &pyClickCommand{kind: method, name: fnName, line: pyLine(expr), call: expr}
		case method == "command" || method == "group":
			if v, ok := c.value(obj, scope); ok && v.kind == pyTyper {
				continue
			}
			if name := c.pyIdentifier(obj); name != "" {
				if def, ok := c.clickDefs[name]; ok && def.isGroup {
					info.command = &pyClickCommand{kind: method, name: fnName, parent: name, line: pyLine(expr), call: expr}
				} else if name != "" {
					// An attached command whose group is not declared in this file. Its flags have
					// a known owner only relative to an unknown prefix: file both sites.
					info.command = &pyClickCommand{kind: method, name: fnName, line: pyLine(expr), parent: "\x00unknown:" + name, call: expr}
				}
			}
		case q == "click.option":
			info.options = append(info.options, expr)
		case q == "click.argument":
			info.args = append(info.args, expr)
		case q == "click.version_option" || q == "click.help_option":
			// Help/version remove tokens from a command line; they add no surface name here.
		}
	}
	if info.command == nil {
		return
	}
	cmd := info.command
	c.recognised(FamilyCommand, "click")
	c.recognised(FamilyFlag, "click")
	displayName := strings.ReplaceAll(fnName, "_", "-")
	if nameNode := c.args(cmd.call).positionalAt(0); nameNode != nil {
		if s, ok := c.literalString(nameNode); ok && s != "" {
			displayName = s
		} else {
			c.unresolved(FamilyCommand, cmd.line, "click command name is not a string literal")
			c.unresolved(FamilyFlag, cmd.line, "click command name is not a string literal; option scopes are not known")
			displayName = ""
		}
	}
	var path, flagScope string
	unknownParent := strings.HasPrefix(cmd.parent, "\x00unknown:")
	switch {
	case cmd.parent == "":
		// Top-level command: not listed as a command. A command's own flags keep the function's
		// name as their scope; a top-level group's flags are global and its children sit at the
		// root, because the group is the program's root, matching upstream's evidence.
		path = displayName
		flagScope = displayName
		if cmd.kind == "group" {
			flagScope = ""
			path = ""
		}
	case unknownParent:
		path = displayName
		flagScope = displayName
		parent := strings.TrimPrefix(cmd.parent, "\x00unknown:")
		reason := "command is attached to click group " + parent + ", which is not declared in this file"
		c.unresolved(FamilyCommand, cmd.line, reason)
		c.unresolved(FamilyFlag, cmd.line, reason)
	default:
		parentDef, ok := c.clickDefs[cmd.parent]
		if !ok {
			c.unresolved(FamilyCommand, cmd.line, "command is attached to a click group that is not followed")
			path = displayName
			flagScope = displayName
		} else {
			path = joinCommand(parentDef.path, displayName)
			flagScope = path
			if displayName != "" {
				c.found(FamilyCommand, path, cmd.line, nil, nil)
			}
		}
	}
	if flagScope != "" && cmd.parent == "" && cmd.kind != "group" {
		// A standalone command not called in the file keeps its name as a flag scope. This is
		// the conservative side when no entry-point relation is proven.
		c.clickDefs[fnName] = pythonClickDef{path: path, scope: flagScope, isGroup: cmd.kind == "group"}
	} else {
		c.clickDefs[fnName] = pythonClickDef{path: path, scope: flagScope, isGroup: cmd.kind == "group"}
	}
	for _, opt := range info.options {
		c.clickOption(opt, flagScope)
	}
	for _, arg := range info.args {
		c.clickArgument(arg, flagScope)
	}
}

func (c *pythonContext) clickOption(call *sitter.Node, flagScope string) {
	line := pyLine(call)
	args := c.args(call)
	if args.splat {
		c.unresolved(FamilyFlag, line, "click option names are unpacked from a value")
	}
	var spellings []string
	var pairs []string
	for _, p := range args.positional {
		s, ok := c.literalString(p)
		if !ok {
			c.unresolved(FamilyFlag, line, "click option names are not string literals")
			continue
		}
		// `--shout/--no-shout` declares two spellings; the second is a detail of the first.
		if strings.Contains(s, "/") {
			parts := strings.SplitN(s, "/", 2)
			if parts[0] != "" {
				spellings = append(spellings, parts[0])
			}
			if parts[1] != "" {
				pairs = append(pairs, parts[1])
			}
		} else {
			spellings = append(spellings, s)
		}
	}
	primary, detail := pyFlagNames(spellings)
	if primary == "" {
		return
	}
	if len(pairs) > 0 {
		joined := strings.Join(pairs, ", ")
		if detail != "" {
			detail += ", " + joined
		} else {
			detail = joined
		}
	}
	var scope *string
	if flagScope != "" {
		scope = &flagScope
	}
	if env := args.keyword("envvar"); env != nil {
		if name, ok := c.literalString(env); ok && name != "" {
			c.recognised(FamilyEnv, "click")
			c.found(FamilyEnv, name, line, nil, nil)
		} else {
			c.unresolved(FamilyEnv, line, "click option envvar is not a string literal")
		}
	}
	c.found(FamilyFlag, primary, line, scope, pyStringPtr(detail))
}

func (c *pythonContext) clickArgument(call *sitter.Node, flagScope string) {
	line := pyLine(call)
	args := c.args(call)
	name, ok := c.literalString(args.positionalAt(0))
	if !ok || name == "" {
		c.unresolved(FamilyFlag, line, "click argument name is not a string literal")
		return
	}
	var scope *string
	if flagScope != "" {
		scope = &flagScope
	}
	detail := pyPositional
	if nargs := args.keyword("nargs"); nargs != nil {
		// Click uses nargs=-1 for variadic arguments; the name is bracketed in the same way as
		// argparse's variadic positional.
		if pyText(nargs, c.source) == "-1" {
			c.found(FamilyFlag, "["+name+"...]", line, scope, &detail)
			return
		}
	}
	c.found(FamilyFlag, "<"+name+">", line, scope, &detail)
}
