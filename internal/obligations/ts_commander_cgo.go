//go:build cgo

package obligations

// This file is the bounded commander surface chunk: literal commands, scoped options,
// positionals, versions, aliases and option environment variables declared through the
// commander package. Chains that cannot be resolved to a command are reported rather than
// guessed. The other parsers in tsUnsupportedParsers stay unresolved; yargs is read by its
// own bounded detector in ts_yargs_cgo.go.

import (
	"fmt"
	"sort"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
)

const (
	tsCommanderNotLiteralFlag       = "option flags are not a string literal"
	tsCommanderNotLiteralPositional = "positional argument is not a string literal"
	tsCommanderNotLiteralCommand    = "command name is not a string literal"
	tsCommanderReceived             = "the parser object comes from a parameter or another module, so the command its declarations belong to is decided elsewhere"
	tsCommanderUndeclared           = "the parser accepts arguments it does not declare, so they are read by hand"
	tsCommanderScopeUnknown         = "flag belongs to a command whose name is not a string literal"
)

type tsCommanderAlias struct {
	name    string
	aliases []string
	line    uint32
}

type tsCommanderState struct {
	parserVars     map[string]bool
	commands       map[string]string
	options        map[string]string
	rootUsed       map[string]bool
	candidates     map[string]bool
	candidateLines map[string]uint32
	attached       map[string]bool
	pendingAliases []tsCommanderAlias
	receivedLines  map[uint32]bool
	recognised     map[string]bool
}

func (s *tsCommanderState) ensure() {
	if s.parserVars == nil {
		s.parserVars = map[string]bool{}
		s.commands = map[string]string{}
		s.options = map[string]string{}
		s.rootUsed = map[string]bool{}
		s.candidates = map[string]bool{}
		s.candidateLines = map[string]uint32{}
		s.attached = map[string]bool{}
		s.receivedLines = map[uint32]bool{}
		s.recognised = map[string]bool{}
	}
}

func tsCommanderPackage(pkg string) bool {
	return pkg == "commander" || pkg == "@commander-js/extra-typings"
}

// tsNoteCommander records a runtime commander import or require for the rest of the scan.
func (c *tsContext) tsNoteCommander(pkg string) {
	if !tsCommanderPackage(pkg) {
		return
	}
	c.cmds.ensure()
	c.commanderLib = true
	c.out.HasCLI = true
}

func (c *tsContext) tsCommanderActive() bool {
	return c.commanderLib
}

func (c *tsContext) tsCommanderRecognise() {
	c.cmds.ensure()
	c.out.HasCLI = true
	if !c.cmds.recognised["command"] {
		c.cmds.recognised["command"] = true
		c.recognise(FamilyCommand, "commander")
	}
	if !c.cmds.recognised["flag"] {
		c.cmds.recognised["flag"] = true
		c.recognise(FamilyFlag, "commander")
	}
}

// tsSeedCommander reads, before the visit, which `new Command(...)` values are attached by
// addCommand and which are roots of parse or command chains. The distinction decides whether
// a name passed to `new Command("x")` scopes its options or stays the root program.
func (c *tsContext) tsSeedCommander(root *sitter.Node) {
	if !c.tsCommanderActive() || root == nil {
		return
	}
	c.cmds.ensure()
	var visit func(*sitter.Node)
	visit = func(n *sitter.Node) {
		if n == nil {
			return
		}
		if n.Type() == "call_expression" {
			callee := tsUnwrap(tsField(n, "function"))
			if callee != nil && callee.Type() == "member_expression" {
				method := c.memberProp(callee)
				receiver := tsField(callee, "object")
				switch method {
				case "parse", "parseAsync", "command", "addCommand":
					if foot := c.tsCommanderFootVar(receiver); foot != "" {
						c.cmds.rootUsed[foot] = true
					}
				}
				if method == "addCommand" {
					args := tsCallArgs(n)
					if arg := firstArg(args); arg != nil {
						if a := tsUnwrap(arg); a != nil && a.Type() == "identifier" {
							c.cmds.attached[tsText(a, c.source)] = true
						}
					}
				}
			}
		}
		for _, child := range tsNamed(n) {
			visit(child)
		}
	}
	visit(root)
}

type tsCommanderChain struct {
	scope    string
	hasScope bool
	known    bool
	received bool
	dynamic  bool
}

func (c *tsContext) tsCommanderLocalImport(name, imported string) bool {
	imp, ok := c.imports[name]
	return ok && tsCommanderPackage(imp.packageName) && imp.imported == imported
}

func (c *tsContext) tsCommanderModule(n *sitter.Node) bool {
	n = tsUnwrap(n)
	if n == nil {
		return false
	}
	switch n.Type() {
	case "identifier":
		imp, ok := c.imports[tsText(n, c.source)]
		return ok && tsCommanderPackage(imp.packageName) && imp.imported == ""
	case "call_expression":
		return tsCommanderPackage(c.requirePackage(n)) || tsCommanderPackage(c.importCallPackage(n))
	}
	return false
}

func (c *tsContext) tsCommandSpec(n *sitter.Node) (name, rest string, ok bool) {
	spec, ok := tsStringValue(n, c.source)
	if !ok {
		return "", "", false
	}
	fields := strings.Fields(spec)
	if len(fields) == 0 {
		return "", "", true
	}
	return fields[0], strings.Join(fields[1:], " "), true
}

func (c *tsContext) tsFunctionLike(n *sitter.Node) bool {
	n = tsUnwrap(n)
	if n == nil {
		return false
	}
	switch n.Type() {
	case "arrow_function", "function_expression", "function_declaration",
		"generator_function_declaration", "generator_function":
		return true
	}
	return false
}

// tsCommanderExecutable reports commander's `.command("x", "description")`, which runs another
// executable and returns the parent program.
func (c *tsContext) tsCommanderExecutable(call *sitter.Node) bool {
	args := tsCallArgs(call)
	if len(args) < 2 {
		return false
	}
	second := tsUnwrap(args[1])
	if second == nil {
		return false
	}
	if second.Type() == "object" || c.tsFunctionLike(second) {
		return false
	}
	return true
}

func (c *tsContext) tsCommanderBuilder(name string) bool {
	switch name {
	case "command", "addCommand", "option", "requiredOption", "addOption", "argument", "arguments",
		"addArgument", "description", "summary", "usage", "name", "alias", "aliases", "version",
		"action", "hook", "helpOption", "helpCommand", "addHelpCommand", "addHelpText",
		"showHelpAfterError", "showSuggestionAfterError", "allowUnknownOption", "allowExcessArguments",
		"passThroughOptions", "enablePositionalOptions", "combineFlagAndOptionalValue",
		"configureOutput", "configureHelp", "exitOverride", "storeOptionsAsProperties",
		"copyInheritedSettings", "executableDir", "helpInformation", "outputHelp":
		return true
	}
	return false
}

// tsCommanderChainOf resolves the parser or command an expression stands for. A chain that
// starts at `new Command()`, `createCommand()` or an imported `program` is known; a chain whose
// command name or parent is computed is not.
func (c *tsContext) tsCommanderChainOf(n *sitter.Node) tsCommanderChain {
	return c.tsCommanderChainAt(n, 0)
}

func (c *tsContext) tsCommanderChainAt(n *sitter.Node, depth int) tsCommanderChain {
	c.cmds.ensure()
	if depth > 48 {
		return tsCommanderChain{}
	}
	n = tsUnwrap(n)
	if n == nil || !c.tsCommanderActive() {
		return tsCommanderChain{}
	}
	switch n.Type() {
	case "identifier":
		name := tsText(n, c.source)
		if c.bindCounts[name] > 1 {
			return tsCommanderChain{}
		}
		if scope, ok := c.cmds.commands[name]; ok {
			return tsCommanderChain{scope: scope, hasScope: true, known: true}
		}
		if c.cmds.parserVars[name] || c.tsCommanderLocalImport(name, "program") {
			return tsCommanderChain{known: true}
		}
		if _, ok := c.imports[name]; ok {
			return tsCommanderChain{received: true}
		}
		if c.bindCounts[name] > 0 {
			return tsCommanderChain{received: true}
		}
		return tsCommanderChain{}
	case "new_expression":
		ctor := tsUnwrap(tsField(n, "constructor"))
		if ctor != nil && ctor.Type() == "identifier" && tsText(ctor, c.source) == "Command" {
			args := tsSkipComments(tsNamed(tsField(n, "arguments")))
			if len(args) == 0 {
				return tsCommanderChain{known: true}
			}
			name, _, ok := c.tsCommandSpec(args[0])
			if !ok || name == "" {
				return tsCommanderChain{}
			}
			return tsCommanderChain{scope: name, hasScope: true, known: true}
		}
		return tsCommanderChain{}
	case "member_expression":
		if c.memberProp(n) == "program" && c.tsCommanderModule(tsField(n, "object")) {
			return tsCommanderChain{known: true}
		}
		return tsCommanderChain{}
	case "call_expression":
		callee := tsUnwrap(tsField(n, "function"))
		if callee == nil {
			return tsCommanderChain{}
		}
		args := tsCallArgs(n)
		if callee.Type() == "identifier" {
			name := tsText(callee, c.source)
			if c.tsCommanderLocalImport(name, "createCommand") {
				if len(args) == 0 {
					return tsCommanderChain{known: true}
				}
				scope, _, ok := c.tsCommandSpec(args[0])
				if !ok {
					return tsCommanderChain{}
				}
				if scope == "" {
					return tsCommanderChain{known: true}
				}
				return tsCommanderChain{scope: scope, hasScope: true, known: true}
			}
			return tsCommanderChain{}
		}
		if callee.Type() != "member_expression" {
			return tsCommanderChain{}
		}
		method := c.memberProp(callee)
		parent := c.tsCommanderChainAt(tsField(callee, "object"), depth+1)
		if method == "program" && c.tsCommanderModule(tsField(callee, "object")) {
			return tsCommanderChain{known: true}
		}
		if !parent.known {
			if parent.received && (method == "command" || method == "option" || method == "requiredOption" || method == "addOption" || method == "argument" || method == "arguments" || method == "addCommand" || method == "parse" || method == "parseAsync") {
				return parent
			}
			if parent.dynamic {
				return parent
			}
			return tsCommanderChain{}
		}
		if method == "command" {
			name, _, ok := c.tsCommandSpec(firstArg(args))
			if !ok {
				return tsCommanderChain{dynamic: true}
			}
			if name == "" {
				return tsCommanderChain{dynamic: true}
			}
			if c.tsCommanderExecutable(n) {
				return parent
			}
			scope := name
			if parent.hasScope {
				scope = parent.scope + " " + name
			}
			return tsCommanderChain{scope: scope, hasScope: true, known: true}
		}
		if method == "createCommand" {
			scope, _, ok := c.tsCommandSpec(firstArg(args))
			if !ok || scope == "" {
				return tsCommanderChain{}
			}
			return tsCommanderChain{scope: scope, hasScope: true, known: true}
		}
		if c.tsCommanderBuilder(method) {
			return parent
		}
		if method == "parse" || method == "parseAsync" {
			return parent
		}
		return tsCommanderChain{}
	}
	return tsCommanderChain{}
}

func firstArg(args []*sitter.Node) *sitter.Node {
	if len(args) == 0 {
		return nil
	}
	return args[0]
}

// tsCommanderFootVar returns the variable at the foot of a call chain, if there is one.
func (c *tsContext) tsCommanderFootVar(n *sitter.Node) string {
	for i := 0; i < 64; i++ {
		n = tsUnwrap(n)
		if n == nil {
			return ""
		}
		if n.Type() == "identifier" {
			return tsText(n, c.source)
		}
		if n.Type() == "call_expression" {
			callee := tsUnwrap(tsField(n, "function"))
			if callee != nil && callee.Type() == "member_expression" {
				n = tsField(callee, "object")
				continue
			}
		}
		if n.Type() == "member_expression" {
			n = tsField(n, "object")
			continue
		}
		return ""
	}
	return ""
}

func (c *tsContext) tsCommanderMarkRoot(n *sitter.Node) {
	if name := c.tsCommanderFootVar(n); name != "" {
		c.cmds.rootUsed[name] = true
	}
}

// tsCommanderDeclarator records parser, command and Option values before their uses are read.
func (c *tsContext) tsCommanderDeclarator(decl *sitter.Node) {
	if !c.tsCommanderActive() {
		return
	}
	c.cmds.ensure()
	nameNode := tsUnwrap(tsField(decl, "name"))
	value := tsField(decl, "value")
	if nameNode == nil || nameNode.Type() != "identifier" || value == nil {
		return
	}
	if c.bindCounts[tsText(nameNode, c.source)] > 1 {
		return
	}
	name := tsText(nameNode, c.source)
	value = tsUnwrap(value)
	if value == nil {
		return
	}
	if value.Type() == "new_expression" {
		ctor := tsUnwrap(tsField(value, "constructor"))
		ctorName := ""
		if ctor != nil {
			ctorName = tsText(ctor, c.source)
		}
		args := tsSkipComments(tsNamed(tsField(value, "arguments")))
		if ctorName == "Option" {
			if len(args) > 0 {
				if spec, ok := tsStringValue(args[0], c.source); ok {
					c.cmds.options[name] = spec
				}
			}
			return
		}
		if ctorName == "Argument" {
			return
		}
		if ctorName == "Command" {
			c.cmds.parserVars[name] = true
			c.cmds.candidates[name] = true
			c.cmds.candidateLines[name] = tsLine(decl)
			if len(args) > 0 && !c.cmds.rootUsed[name] {
				if spec, _, ok := c.tsCommandSpec(args[0]); ok && spec != "" {
					c.cmds.commands[name] = spec
				}
			}
			return
		}
	}
	chain := c.tsCommanderChainOf(value)
	if chain.known {
		c.cmds.parserVars[name] = true
		if chain.hasScope {
			c.cmds.commands[name] = chain.scope
		}
	}
}

func (c *tsContext) tsCommanderFlag(spec string, line uint32, scope *string) {
	name, detail, ok := tsParseFlagSpec(spec)
	if !ok {
		c.unresolved(FamilyFlag, line, "option flags contain no flag name")
		return
	}
	var d *string
	if detail != "" {
		dd := detail
		d = &dd
	}
	c.foundIn(FamilyFlag, name, line, d, scope)
	c.tsCommanderRecognise()
}

// tsParseFlagSpec reads `-p, --port <n>` as --port with detail `-p <n>`.
func tsParseFlagSpec(spec string) (string, string, bool) {
	cut := len(spec)
	if i := strings.IndexAny(spec, "<["); i >= 0 {
		cut = i
	}
	flags := spec[:cut]
	value := strings.TrimSpace(spec[cut:])
	tokens := strings.FieldsFunc(flags, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == ',' || r == '|'
	})
	var names []string
	for _, token := range tokens {
		if strings.HasPrefix(token, "-") && len(token) > 1 {
			names = append(names, token)
		}
	}
	if len(names) == 0 {
		return "", "", false
	}
	name := names[0]
	for _, token := range names {
		if strings.HasPrefix(token, "--") {
			name = token
			break
		}
	}
	var detail []string
	for _, token := range names {
		if token != name {
			detail = append(detail, token)
		}
	}
	if value != "" {
		detail = append(detail, value)
	}
	return name, strings.Join(detail, " "), true
}

func (c *tsContext) tsCommanderScope(receiver *sitter.Node, line uint32) (*string, bool) {
	chain := c.tsCommanderChainOf(receiver)
	if chain.received {
		c.tsCommanderReceivedSite(line)
		return nil, false
	}
	if chain.dynamic {
		c.unresolved(FamilyFlag, line, tsCommanderScopeUnknown)
		return nil, false
	}
	if !chain.known {
		return nil, false
	}
	if chain.hasScope {
		s := chain.scope
		return &s, true
	}
	return nil, true
}

func (c *tsContext) tsCommanderReceivedSite(line uint32) {
	c.cmds.ensure()
	if c.cmds.receivedLines[line] {
		return
	}
	c.cmds.receivedLines[line] = true
	c.unresolvedCLI(line, tsCommanderReceived)
}

func (c *tsContext) tsCommanderAddCommandFound(name string, line uint32, detail *string) {
	if name == "" {
		return
	}
	for _, f := range c.out.Found {
		if f.Family == FamilyCommand && f.Name == name {
			return
		}
	}
	c.foundIn(FamilyCommand, name, line, detail, nil)
	c.tsCommanderRecognise()
}

func (c *tsContext) tsCommanderPositional(token string, line uint32, scope *string) {
	token = strings.TrimSpace(token)
	if token == "" {
		return
	}
	d := "positional"
	for _, f := range c.out.Found {
		if f.Family == FamilyFlag && f.Name == token && f.Detail != nil && *f.Detail == d &&
			((f.Scope == nil && scope == nil) || (f.Scope != nil && scope != nil && *f.Scope == *scope)) {
			return
		}
	}
	c.foundIn(FamilyFlag, token, line, &d, scope)
	c.tsCommanderRecognise()
}

func (c *tsContext) tsCommanderPositionals(spec string, line uint32, scope *string) {
	for _, token := range strings.Fields(spec) {
		if strings.HasPrefix(token, "<") || strings.HasPrefix(token, "[") {
			c.tsCommanderPositional(token, line, scope)
		}
	}
}

func (c *tsContext) tsCommanderCommandCall(call *sitter.Node) {
	line := tsLine(call)
	args := tsCallArgs(call)
	if len(args) == 0 {
		return
	}
	name, rest, ok := c.tsCommandSpec(args[0])
	if !ok {
		c.unresolved(FamilyCommand, line, tsCommanderNotLiteralCommand)
		return
	}
	if name == "" {
		c.unresolved(FamilyCommand, line, "command name is empty")
		return
	}
	parent := c.tsCommanderChainOf(tsField(tsUnwrap(tsField(call, "function")), "object"))
	if parent.received {
		c.tsCommanderReceivedSite(line)
		return
	}
	if !parent.known {
		// A computed parent hides the command path.
		c.unresolved(FamilyCommand, line, "command is nested under a command whose name is not a string literal")
		return
	}
	path := name
	if parent.hasScope {
		path = parent.scope + " " + name
	}
	if c.tsCommanderExecutable(call) {
		c.unresolved(FamilyFlag, line, fmt.Sprintf("flags of executable subcommand %s are read by another executable", path))
	}
	var detail *string
	if rest != "" {
		detail = &rest
	}
	c.tsCommanderAddCommandFound(path, line, detail)
	c.tsCommanderPositionals(rest, line, &path)
}

func (c *tsContext) tsCommanderOptionSpec(n *sitter.Node) (string, bool) {
	for i := 0; i < 64; i++ {
		n = tsUnwrap(n)
		if n == nil {
			return "", false
		}
		if n.Type() == "identifier" {
			name := tsText(n, c.source)
			if c.bindCounts[name] > 1 {
				return "", false
			}
			spec, ok := c.cmds.options[name]
			return spec, ok
		}
		if n.Type() == "new_expression" {
			ctor := tsUnwrap(tsField(n, "constructor"))
			if ctor == nil || tsText(ctor, c.source) != "Option" {
				return "", false
			}
			args := tsSkipComments(tsNamed(tsField(n, "arguments")))
			if len(args) == 0 {
				return "", false
			}
			return tsStringValue(args[0], c.source)
		}
		if n.Type() == "call_expression" {
			callee := tsUnwrap(tsField(n, "function"))
			if callee == nil || callee.Type() != "member_expression" {
				return "", false
			}
			n = tsField(callee, "object")
			continue
		}
		return "", false
	}
	return "", false
}

func (c *tsContext) tsCommanderOptionArg(receiver *sitter.Node, arg *sitter.Node, line uint32) {
	scope, ok := c.tsCommanderScope(receiver, line)
	if !ok {
		return
	}
	spec, ok := c.tsCommanderOptionSpec(arg)
	if !ok {
		c.unresolved(FamilyFlag, line, "option is not built inline with `new Option(\"...\")`")
		return
	}
	c.tsCommanderFlag(spec, line, scope)
}

func (c *tsContext) tsCommanderAliasCall(call *sitter.Node) {
	line := tsLine(call)
	args := tsCallArgs(call)
	if len(args) == 0 {
		return
	}
	stringsList, ok := c.tsTexts(args[0])
	if !ok {
		c.unresolved(FamilyCommand, line, "command alias is not a string literal")
		return
	}
	receiver := tsField(tsUnwrap(tsField(call, "function")), "object")
	chain := c.tsCommanderChainOf(receiver)
	if chain.received {
		c.tsCommanderReceivedSite(line)
		return
	}
	if !chain.known {
		return
	}
	if !chain.hasScope {
		// The alias of the program itself is not used on the command line.
		return
	}
	c.cmds.pendingAliases = append(c.cmds.pendingAliases, tsCommanderAlias{name: chain.scope, aliases: stringsList, line: line})
}

func (c *tsContext) tsCommanderHelpCommand(call *sitter.Node) {
	line := tsLine(call)
	args := tsCallArgs(call)
	if len(args) == 0 {
		return
	}
	arg := tsUnwrap(args[0])
	if arg == nil || arg.Type() == "true" || arg.Type() == "false" {
		return
	}
	var spec string
	var ok bool
	if arg.Type() == "new_expression" {
		ctor := tsUnwrap(tsField(arg, "constructor"))
		if ctor != nil && tsText(ctor, c.source) == "Command" {
			sub := tsSkipComments(tsNamed(tsField(arg, "arguments")))
			if len(sub) > 0 {
				spec, ok = tsStringValue(sub[0], c.source)
			}
		}
	} else {
		spec, ok = tsStringValue(arg, c.source)
	}
	if !ok {
		c.unresolved(FamilyCommand, line, tsCommanderNotLiteralCommand)
		return
	}
	fields := strings.Fields(spec)
	if len(fields) == 0 {
		c.unresolved(FamilyCommand, line, tsCommanderNotLiteralCommand)
		return
	}
	receiver := tsField(tsUnwrap(tsField(call, "function")), "object")
	chain := c.tsCommanderChainOf(receiver)
	path := fields[0]
	if chain.hasScope {
		path = chain.scope + " " + path
	}
	help := "help command"
	c.tsCommanderAddCommandFound(path, line, &help)
}

func (c *tsContext) tsCommanderLiteralFalse(call *sitter.Node) bool {
	args := tsCallArgs(call)
	if len(args) == 0 {
		return false
	}
	arg := tsUnwrap(args[0])
	return arg != nil && arg.Type() == "false"
}

func (c *tsContext) tsCommanderArgRead(n *sitter.Node) bool {
	if !c.tsCommanderActive() {
		return false
	}
	prop := c.memberProp(n)
	if prop != "args" && prop != "rawArgs" {
		return false
	}
	receiver := tsField(n, "object")
	chain := c.tsCommanderChainOf(receiver)
	if !chain.known && !chain.received {
		return false
	}
	c.unresolvedCLI(tsLine(n), fmt.Sprintf("arguments the parser does not declare are read from .%s by hand", prop))
	return true
}

// tsCommanderCall reads one call expression of the commander surface.
func (c *tsContext) tsCommanderCall(call *sitter.Node) {
	if !c.tsCommanderActive() {
		return
	}
	callee := tsUnwrap(tsField(call, "function"))
	if callee == nil || callee.Type() != "member_expression" {
		return
	}
	method := c.memberProp(callee)
	receiver := tsField(callee, "object")
	line := tsLine(call)
	args := tsCallArgs(call)
	chain := c.tsCommanderChainOf(receiver)
	if !chain.known && !chain.received && !chain.dynamic {
		// The receiver is not a commander parser. Still read an Option's `.env()`.
		if method == "env" {
			if _, ok := c.tsCommanderOptionSpec(receiver); ok {
				c.tsCommanderEnv(call)
			}
		}
		return
	}
	c.tsCommanderRecognise()
	if method == "parse" || method == "parseAsync" {
		c.tsCommanderMarkRoot(receiver)
		if len(args) > 0 {
			if start, ok := c.argvPassed(args[0]); ok {
				c.allowedArgv[start] = true
			}
		}
		return
	}
	if method == "command" || method == "addCommand" {
		c.tsCommanderMarkRoot(receiver)
	}
	switch method {
	case "command":
		c.tsCommanderCommandCall(call)
	case "addCommand":
		c.tsCommanderAddCommand(call, chain)
	case "option", "requiredOption":
		scope, ok := c.tsCommanderScope(receiver, line)
		if !ok {
			return
		}
		if len(args) == 0 {
			return
		}
		spec, ok := tsStringValue(args[0], c.source)
		if !ok {
			c.unresolved(FamilyFlag, line, tsCommanderNotLiteralFlag)
			return
		}
		c.tsCommanderFlag(spec, line, scope)
	case "addOption":
		if len(args) == 0 {
			return
		}
		c.tsCommanderOptionArg(receiver, args[0], line)
	case "argument", "arguments":
		c.tsCommanderArgument(call, receiver, method == "arguments")
	case "addArgument":
		c.tsCommanderAddArgument(call, receiver)
	case "version":
		if len(args) == 0 {
			return
		}
		scope, ok := c.tsCommanderScope(receiver, line)
		if !ok {
			return
		}
		spec := "-V, --version"
		if len(args) > 1 {
			var lit bool
			spec, lit = tsStringValue(args[1], c.source)
			if !lit {
				c.unresolved(FamilyFlag, line, tsCommanderNotLiteralFlag)
				return
			}
		}
		c.tsCommanderFlag(spec, line, scope)
	case "helpOption":
		if len(args) == 0 {
			return
		}
		arg := tsUnwrap(args[0])
		if arg != nil && (arg.Type() == "true" || arg.Type() == "false") {
			return
		}
		scope, ok := c.tsCommanderScope(receiver, line)
		if !ok {
			return
		}
		spec, lit := tsStringValue(args[0], c.source)
		if !lit {
			c.unresolved(FamilyFlag, line, tsCommanderNotLiteralFlag)
			return
		}
		c.tsCommanderFlag(spec, line, scope)
	case "helpCommand", "addHelpCommand":
		c.tsCommanderHelpCommand(call)
	case "alias", "aliases":
		c.tsCommanderAliasCall(call)
	case "env":
		c.tsCommanderEnv(call)
	case "parseOptions":
		c.unresolvedCLI(line, "arguments are split by parseOptions and read by hand")
	case "allowUnknownOption", "allowExcessArguments", "passThroughOptions":
		if !c.tsCommanderLiteralFalse(call) {
			c.unresolved(FamilyFlag, line, tsCommanderUndeclared)
		}
	case "on":
		if len(args) > 0 {
			if text, ok := tsStringValue(args[0], c.source); ok && text == "command:*" {
				c.unresolved(FamilyCommand, line, "commands the parser does not declare are handled by a listener, so they are read by hand")
			}
		}
	}
}

func (c *tsContext) tsCommanderArgument(call, receiver *sitter.Node, plural bool) {
	line := tsLine(call)
	args := tsCallArgs(call)
	if len(args) == 0 {
		return
	}
	scope, ok := c.tsCommanderScope(receiver, line)
	if !ok {
		return
	}
	spec, lit := tsStringValue(args[0], c.source)
	if !lit || strings.TrimSpace(spec) == "" {
		c.unresolved(FamilyFlag, line, tsCommanderNotLiteralPositional)
		return
	}
	if plural {
		c.tsCommanderPositionals(spec, line, scope)
		return
	}
	c.tsCommanderPositional(strings.TrimSpace(spec), line, scope)
}

func (c *tsContext) tsCommanderAddArgument(call, receiver *sitter.Node) {
	line := tsLine(call)
	args := tsCallArgs(call)
	scope, ok := c.tsCommanderScope(receiver, line)
	if !ok {
		return
	}
	if len(args) == 0 {
		c.unresolved(FamilyFlag, line, tsCommanderNotLiteralPositional)
		return
	}
	arg := tsUnwrap(args[0])
	spec := ""
	lit := false
	if arg != nil && arg.Type() == "new_expression" {
		ctor := tsUnwrap(tsField(arg, "constructor"))
		if ctor != nil && tsText(ctor, c.source) == "Argument" {
			sub := tsSkipComments(tsNamed(tsField(arg, "arguments")))
			if len(sub) > 0 {
				spec, lit = tsStringValue(sub[0], c.source)
			}
		}
	}
	if !lit || strings.TrimSpace(spec) == "" {
		c.unresolved(FamilyFlag, line, tsCommanderNotLiteralPositional)
		return
	}
	c.tsCommanderPositional(strings.TrimSpace(spec), line, scope)
}

func (c *tsContext) tsCommanderEnv(call *sitter.Node) {
	line := tsLine(call)
	args := tsCallArgs(call)
	if len(args) == 0 {
		c.unresolved(FamilyEnv, line, "environment variable name is not a string literal")
		return
	}
	name, ok := tsStringValue(args[0], c.source)
	if !ok {
		c.unresolved(FamilyEnv, line, "environment variable name is not a string literal")
		return
	}
	c.foundIn(FamilyEnv, name, line, nil, nil)
	c.recognise(FamilyEnv, "process.env")
}

func (c *tsContext) tsCommanderAddCommand(call *sitter.Node, parent tsCommanderChain) {
	line := tsLine(call)
	args := tsCallArgs(call)
	if parent.received {
		c.tsCommanderReceivedSite(line)
		return
	}
	if len(args) == 0 {
		c.unresolved(FamilyCommand, line, "command is added from a value or under a parent whose name is unknown")
		return
	}
	sub := tsCommanderChainOf(c, args[0])
	if !sub.known || !sub.hasScope || !parent.known {
		c.unresolved(FamilyCommand, line, "command is added from a value or under a parent whose name is unknown")
		return
	}
	leaf := sub.scope
	path := leaf
	if parent.hasScope {
		path = parent.scope + " " + leaf
	}
	if arg := tsUnwrap(args[0]); arg != nil && arg.Type() == "identifier" {
		varName := tsText(arg, c.source)
		c.cmds.attached[varName] = true
		c.cmds.commands[varName] = path
	}
	c.tsCommanderAddCommandFound(path, line, nil)
}

func tsCommanderChainOf(c *tsContext, n *sitter.Node) tsCommanderChain {
	return c.tsCommanderChainOf(n)
}

// tsFinishCommander attaches aliases and reports named commands that were built but never
// attached or used as a root program.
func (c *tsContext) tsFinishCommander() {
	if !c.tsCommanderActive() {
		return
	}
	c.cmds.ensure()
	for _, pending := range c.cmds.pendingAliases {
		found := false
		for i := len(c.out.Found) - 1; i >= 0; i-- {
			f := &c.out.Found[i]
			if f.Family != FamilyCommand {
				continue
			}
			if f.Name != pending.name && !strings.HasSuffix(f.Name, " "+pending.name) {
				continue
			}
			found = true
			for _, alias := range pending.aliases {
				part := "alias " + alias
				if f.Detail != nil && *f.Detail != "" {
					d := *f.Detail + "; " + part
					f.Detail = &d
				} else {
					d := part
					f.Detail = &d
				}
			}
			break
		}
		if !found {
			c.unresolved(FamilyCommand, pending.line, "command alias belongs to a command declared elsewhere")
		}
	}
	var names []string
	for name := range c.cmds.candidates {
		if !c.cmds.attached[name] && !c.cmds.rootUsed[name] {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		scope, ok := c.cmds.commands[name]
		if !ok || scope == "" {
			continue
		}
		leaf := strings.Fields(scope)
		if len(leaf) == 0 {
			continue
		}
		cmd := leaf[len(leaf)-1]
		line := c.cmds.candidateLines[name]
		if line == 0 {
			line = 1
		}
		c.unresolvedCLI(line, fmt.Sprintf("command %s is declared here but attached elsewhere or nowhere, so its parent command is unknown", cmd))
	}
}
