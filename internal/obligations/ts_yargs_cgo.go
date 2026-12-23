//go:build cgo

package obligations

// This file is the bounded yargs surface chunk: literal commands (including the default
// command), command aliases, inline object and function builders, options and the key methods
// that declare an option without .option(). It follows the yargs part of upstream
// src/obligations/ts/cli.rs for those forms. A function builder is read while the file is
// walked, with the command scope attached to the function node, so flags declared inside the
// builder belong to that command. Commands loaded from a module or directory, a builder that
// is not inline, parser configuration switches, prefix environment reads and non-literal
// names are reported rather than guessed.

import (
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
)

const (
	tsYargsNotLiteralPositional = "positional argument is not a string literal"
	tsYargsNotLiteralCommand    = "command name is not a string literal"
	tsYargsModuleCommand        = "command is defined by a module, so its name and flags are not visible here"
	tsYargsStrictCommands       = "the parser accepts commands it does not declare, so they are read by hand"
	tsYargsParserConfiguration  = "the parser configuration changes how arguments are read, so the declared flags may not be all"
	tsYargsCommandDir           = "commands are loaded from a directory, so their names and flags cannot be listed"
	tsYargsBuilderNotInline     = "command builder is not defined inline, so its options cannot be listed"
	tsYargsEnvPrefix            = "options are read from environment variables with a prefix, so their names cannot be listed"
	tsYargsKeyNotLiteral        = "option name is not a string literal"
	tsYargsOptionsObjectSpread  = "options object contains a spread, so its flags cannot be listed"
	tsYargsCommandEmpty         = "command name is empty"
	tsYargsConflictsNotLiteral  = "option name is not a string literal"
)

// tsYargsKeyMethods are the yargs methods that make a key an option without going through
// .option(). It mirrors KEY_METHODS of upstream cli.rs. config is handled by the method
// itself because .config({...}) carries values, not option names.
var tsYargsKeyMethods = map[string]bool{
	"alias": true, "array": true, "boolean": true, "choices": true, "coerce": true,
	"config": true, "conflicts": true, "count": true, "default": true, "defaults": true,
	"demand": true, "demandOption": true, "describe": true, "global": true,
	"deprecateOption": true, "group": true, "hide": true, "implies": true, "nargs": true,
	"normalize": true, "number": true, "require": true, "required": true,
	"requiresArg": true, "skipValidation": true, "string": true,
}

// tsYargsBuilders are the yargs methods upstream treats as returning the parser object, so a
// call chain through them is still rooted at the yargs factory.
var tsYargsBuilders = map[string]bool{
	"command": true, "options": true, "option": true, "positional": true, "boolean": true,
	// The methods shared with commander in upstream BUILDERS also return this parser.
	"alias": true, "aliases": true, "description": true, "summary": true, "usage": true,
	"name": true, "version": true, "action": true, "hook": true, "helpOption": true,
	"allowUnknownOption": true, "allowExcessArguments": true, "passThroughOptions": true,
	"string": true, "number": true, "array": true, "count": true, "demandOption": true,
	"demandCommand": true, "epilog": true, "epilogue": true, "scriptName": true,
	"middleware": true, "check": true, "commandDir": true, "parserConfiguration": true,
	"wrap": true, "recommendCommands": true, "completion": true, "fail": true, "locale": true,
	"showHelpOnFail": true, "default": true, "describe": true, "choices": true, "coerce": true,
	"conflicts": true, "implies": true, "group": true, "hide": true, "nargs": true,
	"normalize": true, "requiresArg": true, "global": true, "require": true, "required": true,
	"config": true, "pkgConf": true, "exitProcess": true, "help": true, "strict": true,
	"strictOptions": true, "strictCommands": true, "env": true, "example": true,
	"deprecateOption": true, "skipValidation": true, "defaults": true, "demand": true,
}

type tsYargsBuilder struct {
	scope *string
	param string
}

type tsYargsState struct {
	parserVars map[string]bool
	builders   map[int]tsYargsBuilder
	recognised map[string]bool
}

func (s *tsYargsState) ensure() {
	if s.parserVars == nil {
		s.parserVars = map[string]bool{}
		s.builders = map[int]tsYargsBuilder{}
		s.recognised = map[string]bool{}
	}
}

func tsScopeEqual(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func tsScopeClone(s *string) *string {
	if s == nil {
		return nil
	}
	v := *s
	return &v
}

func (c *tsContext) tsNoteYargs(pkg string) {
	if pkg != "yargs" {
		return
	}
	c.yargs.ensure()
	c.yargsLib = true
	c.out.HasCLI = true
}

// tsYargsActive mirrors upstream yargs_active: yargs is read only when commander is not in
// play in the same file, because the two parsers share declaration method names.
func (c *tsContext) tsYargsActive() bool {
	return c.yargsLib && !c.commanderLib
}

func (c *tsContext) tsYargsRecognise() {
	c.tsYargsRecogniseCommand()
	c.tsYargsRecogniseFlag()
}

func (c *tsContext) tsYargsRecogniseCommand() {
	c.yargs.ensure()
	c.out.HasCLI = true
	if !c.yargs.recognised["command"] {
		c.yargs.recognised["command"] = true
		c.recognise(FamilyCommand, "yargs")
	}
}

func (c *tsContext) tsYargsRecogniseFlag() {
	c.yargs.ensure()
	c.out.HasCLI = true
	if !c.yargs.recognised["flag"] {
		c.yargs.recognised["flag"] = true
		c.recognise(FamilyFlag, "yargs")
	}
}

// tsYargsImportName reports whether name is a local binding of the yargs factory (default,
// namespace or require binding). The binding may be bound more than once only because a
// command builder parameter elsewhere has the same name; at is used to rule that out.
func (c *tsContext) tsYargsImportName(name string, at *sitter.Node) bool {
	imp, ok := c.imports[name]
	if !ok || imp.packageName != "yargs" || imp.imported != "" {
		return false
	}
	if c.bindCounts[name] <= 1 {
		return true
	}
	return !c.tsYargsEnclosedParam(at, name)
}

// tsYargsEnclosedParam reports whether name is bound by a parameter of a function enclosing
// at. The binding rules are file-wide in the rest of the scan; for yargs factory names this
// check keeps the common `import yargs ...; yargs.command(..., (yargs) => yargs...)` form
// read, while a call inside a shadowing parameter stays unrooted.
func (c *tsContext) tsYargsEnclosedParam(at *sitter.Node, name string) bool {
	if at == nil {
		return false
	}
	for p := at.Parent(); p != nil; p = p.Parent() {
		switch p.Type() {
		case "arrow_function", "function_expression", "function_declaration",
			"generator_function_declaration", "generator_function", "method_definition":
			params := tsField(p, "parameters")
			if params == nil {
				params = tsField(p, "parameter")
			}
			for _, local := range c.patternNames(params) {
				if local == name {
					return true
				}
			}
		}
	}
	return false
}

func (c *tsContext) tsYargsFactoryCall(call *sitter.Node) bool {
	call = tsUnwrap(call)
	if call == nil || call.Type() != "call_expression" {
		return false
	}
	callee := tsUnwrap(tsField(call, "function"))
	if callee == nil {
		return false
	}
	if callee.Type() == "identifier" {
		return c.tsYargsImportName(tsText(callee, c.source), call)
	}
	if callee.Type() == "call_expression" {
		return c.requirePackage(callee) == "yargs" || c.importCallPackage(callee) == "yargs"
	}
	return false
}

// tsYargsBuilderAt returns the innermost command builder function enclosing n.
func (c *tsContext) tsYargsBuilderAt(n *sitter.Node) (tsYargsBuilder, bool) {
	if n == nil {
		return tsYargsBuilder{}, false
	}
	for p := n.Parent(); p != nil; p = p.Parent() {
		switch p.Type() {
		case "arrow_function", "function_expression", "function_declaration",
			"generator_function_declaration", "generator_function", "method_definition":
			if b, ok := c.yargs.builders[int(p.StartByte())]; ok {
				return b, true
			}
		}
	}
	return tsYargsBuilder{}, false
}

// tsYargsRoot reports whether expression n returns a yargs parser object. at is the call the
// expression is part of, used to recognise the parameter of a command builder function.
func (c *tsContext) tsYargsRoot(n, at *sitter.Node, depth int) bool {
	if depth > 64 {
		return false
	}
	n = tsUnwrap(n)
	if n == nil || !c.tsYargsActive() {
		return false
	}
	switch n.Type() {
	case "identifier":
		name := tsText(n, c.source)
		if b, ok := c.tsYargsBuilderAt(at); ok && b.param == name {
			return true
		}
		isImport := c.tsYargsImportName(name, at)
		if c.bindCounts[name] > 1 && !isImport {
			return false
		}
		return c.yargs.parserVars[name] || isImport
	case "call_expression":
		if c.tsYargsFactoryCall(n) {
			return true
		}
		callee := tsUnwrap(tsField(n, "function"))
		if callee == nil || callee.Type() != "member_expression" {
			return false
		}
		if !tsYargsBuilders[c.memberProp(callee)] {
			return false
		}
		return c.tsYargsRoot(tsField(callee, "object"), at, depth+1)
	case "member_expression":
		// `yargs.option(...).argv` reads the parser as a whole; the object is the parser.
		return c.tsYargsRoot(tsField(n, "object"), at, depth+1)
	}
	return false
}

// tsYargsDeclarator tracks `const y = yargs(...)` and variables holding a parser chain.
func (c *tsContext) tsYargsDeclarator(decl *sitter.Node) {
	if !c.tsYargsActive() {
		return
	}
	c.yargs.ensure()
	nameNode := tsUnwrap(tsField(decl, "name"))
	value := tsField(decl, "value")
	if nameNode == nil || nameNode.Type() != "identifier" || value == nil {
		return
	}
	name := tsText(nameNode, c.source)
	if c.bindCounts[name] > 1 {
		return
	}
	if c.tsYargsRoot(value, decl, 0) {
		c.yargs.parserVars[name] = true
	}
}

func tsYargsFirstWord(spec string) (string, string) {
	fields := strings.Fields(spec)
	if len(fields) == 0 {
		return "", ""
	}
	return fields[0], strings.Join(fields[1:], " ")
}

func tsYargsDefaultSpec(spec string) bool {
	first, _ := tsYargsFirstWord(spec)
	return first == "$0" || first == "*"
}

func tsYargsPositionalTokens(spec string) []string {
	var out []string
	for _, token := range strings.Fields(spec) {
		if strings.HasPrefix(token, "<") || strings.HasPrefix(token, "[") {
			out = append(out, token)
		}
	}
	return out
}

func tsYargsBareName(token string) string {
	return strings.TrimRight(strings.Trim(token, "<>[]"), ".")
}

func tsYargsJoinDetail(parts []string) *string {
	var kept []string
	for _, part := range parts {
		if part != "" {
			kept = append(kept, part)
		}
	}
	if len(kept) == 0 {
		return nil
	}
	detail := strings.Join(kept, "; ")
	return &detail
}

// tsYargsFlagDetail joins aliases and the type with spaces (a command's detail joins its
// parts with semicolons instead).
func tsYargsFlagDetail(parts []string) *string {
	var kept []string
	for _, part := range parts {
		if part != "" {
			kept = append(kept, part)
		}
	}
	if len(kept) == 0 {
		return nil
	}
	detail := strings.Join(kept, " ")
	return &detail
}

func tsYargsFlagNames(f Found) []string {
	names := []string{f.Name}
	if f.Detail != nil {
		for _, token := range strings.Fields(*f.Detail) {
			if strings.HasPrefix(token, "-") {
				names = append(names, token)
			}
		}
	}
	return names
}

// tsYargsCurrentScope is the scope flags declared in at take: the command scope of the
// innermost builder function, or the program itself (nil) outside a builder.
func (c *tsContext) tsYargsCurrentScope(at *sitter.Node) *string {
	if b, ok := c.tsYargsBuilderAt(at); ok {
		return tsScopeClone(b.scope)
	}
	return nil
}

func (c *tsContext) tsYargsPositional(token string, line uint32, scope *string) {
	token = strings.TrimSpace(token)
	if token == "" {
		return
	}
	bare := tsYargsBareName(token)
	// A key named by .default("x") before the positional is known is the positional, not a
	// flag. Drop that provisional flag from the same scope.
	filtered := c.out.Found[:0]
	for _, f := range c.out.Found {
		drop := f.Family == FamilyFlag && tsScopeEqual(f.Scope, scope) &&
			(f.Detail == nil || *f.Detail != "positional") && f.Name == tsDashed(bare)
		if !drop {
			filtered = append(filtered, f)
		}
	}
	c.out.Found = filtered
	for _, f := range c.out.Found {
		if f.Family == FamilyFlag && tsScopeEqual(f.Scope, scope) &&
			f.Detail != nil && *f.Detail == "positional" && tsYargsBareName(f.Name) == bare {
			return
		}
	}
	detail := "positional"
	c.foundIn(FamilyFlag, token, line, &detail, scope)
	c.tsYargsRecogniseFlag()
}

func tsYargsDashedAliases(aliases []string) []string {
	out := make([]string, 0, len(aliases))
	for _, alias := range aliases {
		out = append(out, tsDashed(alias))
	}
	return out
}

// tsYargsFlag adds or merges an option. A positional with the same key in the same scope is
// not repeated as a flag. Merging is by any shared name in the same scope.
func (c *tsContext) tsYargsFlag(key string, aliases []string, kind string, scope *string, line uint32) {
	for _, f := range c.out.Found {
		if f.Family == FamilyFlag && tsScopeEqual(f.Scope, scope) &&
			f.Detail != nil && *f.Detail == "positional" && tsYargsBareName(f.Name) == key {
			return
		}
	}
	name := tsDashed(key)
	names := tsYargsDashedAliases(aliases)
	kept := names[:0]
	for _, alias := range names {
		if alias != name {
			kept = append(kept, alias)
		}
	}
	names = kept
	existing := -1
	for i := range c.out.Found {
		f := &c.out.Found[i]
		if f.Family != FamilyFlag || !tsScopeEqual(f.Scope, scope) {
			continue
		}
		if f.Detail != nil && *f.Detail == "positional" {
			continue
		}
		shared := false
		for _, have := range tsYargsFlagNames(*f) {
			if have == name {
				shared = true
				break
			}
			for _, want := range names {
				if have == want {
					shared = true
					break
				}
			}
			if shared {
				break
			}
		}
		if shared {
			existing = i
			break
		}
	}
	if existing < 0 {
		parts := append(append([]string{}, names...), kind)
		c.foundIn(FamilyFlag, name, line, tsYargsFlagDetail(parts), scope)
		c.tsYargsRecogniseFlag()
		return
	}
	f := &c.out.Found[existing]
	var merged, kinds []string
	if f.Detail != nil {
		for _, token := range strings.Fields(*f.Detail) {
			switch {
			case strings.HasPrefix(token, "-"):
				merged = append(merged, token)
			case strings.HasPrefix(token, "("):
				kinds = append(kinds, token)
			}
		}
	}
	for _, n := range append([]string{name}, names...) {
		if n == f.Name {
			continue
		}
		found := false
		for _, have := range merged {
			if have == n {
				found = true
				break
			}
		}
		if !found {
			merged = append(merged, n)
		}
	}
	if len(kinds) == 0 && kind != "" {
		kinds = append(kinds, kind)
	}
	detail := merged
	detail = append(detail, kinds...)
	f.Detail = tsYargsFlagDetail(detail)
}

func (c *tsContext) tsYargsOption(key string, options *sitter.Node, scope *string, line uint32) {
	var aliases []string
	kind := ""
	if object := c.tsObject(options); object != nil {
		for _, prop := range []string{"alias", "short"} {
			if value, ok := c.tsObjectGet(object, prop); ok {
				if list, ok := c.tsTexts(value); ok {
					for _, alias := range list {
						aliases = append(aliases, tsDashed(alias))
					}
				}
			}
		}
		if value, ok := c.tsObjectGet(object, "type"); ok {
			if text, ok := tsStringValue(value, c.source); ok {
				kind = "(" + text + ")"
			}
		}
	}
	// aliases already carry their dashes; tsYargsFlag applies dashed to plain names, so pass
	// them back without the prefix to preserve single-letter shorts.
	plain := make([]string, 0, len(aliases))
	for _, alias := range aliases {
		plain = append(plain, strings.TrimLeft(alias, "-"))
	}
	c.tsYargsFlag(key, plain, kind, scope, line)
}

func (c *tsContext) tsYargsOptionsObject(object *sitter.Node, scope *string) {
	for _, child := range tsSkipComments(tsNamed(object)) {
		switch child.Type() {
		case "spread_element":
			c.unresolved(FamilyFlag, tsLine(object), tsYargsOptionsObjectSpread)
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
			c.tsYargsOption(name, value, scope, tsLine(child))
		case "shorthand_property_identifier":
			c.tsYargsOption(tsText(child, c.source), nil, scope, tsLine(child))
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
			c.tsYargsOption(name, nil, scope, tsLine(child))
		}
	}
}

func (c *tsContext) tsYargsRecordBuilder(fn *sitter.Node, scope *string) {
	if fn == nil || !c.tsFunctionLike(fn) {
		return
	}
	params := tsField(fn, "parameters")
	if params == nil {
		params = tsField(fn, "parameter")
	}
	names := c.patternNames(params)
	param := ""
	if len(names) > 0 {
		param = names[0]
	}
	c.yargs.builders[int(fn.StartByte())] = tsYargsBuilder{scope: tsScopeClone(scope), param: param}
}

func (c *tsContext) tsYargsBuilder(object *sitter.Node, args []*sitter.Node, scope *string, line uint32) {
	var builder *sitter.Node
	if object != nil {
		if value, ok := c.tsObjectGet(object, "builder"); ok {
			builder = value
		}
	} else if len(args) > 2 {
		builder = args[2]
	}
	if builder == nil {
		return
	}
	builder = tsUnwrap(builder)
	if builder == nil || builder.Type() == "null" ||
		(builder.Type() == "identifier" && tsText(builder, c.source) == "undefined") {
		return
	}
	if c.tsFunctionLike(builder) {
		c.tsYargsRecordBuilder(builder, scope)
		return
	}
	if options := c.tsObject(builder); options != nil {
		c.tsYargsOptionsObject(options, scope)
		return
	}
	c.unresolved(FamilyFlag, line, tsYargsBuilderNotInline)
}

func (c *tsContext) tsYargsAddCommand(name string, line uint32, detail *string) {
	if name == "" {
		return
	}
	for _, f := range c.out.Found {
		if f.Family == FamilyCommand && f.Name == name {
			return
		}
	}
	c.foundIn(FamilyCommand, name, line, detail, nil)
	c.tsYargsRecogniseCommand()
}

// tsYargsCommand reads .command(...) and records the scope of its builder function before the
// walker descends into the function body.
func (c *tsContext) tsYargsCommand(call *sitter.Node) {
	line := tsLine(call)
	args := tsCallArgs(call)
	if len(args) == 0 {
		c.unresolvedCLI(line, tsYargsModuleCommand)
		return
	}
	first := tsUnwrap(args[0])
	object := c.tsObject(first)
	var specNode *sitter.Node
	if object != nil {
		if value, ok := c.tsObjectGet(object, "command"); ok {
			specNode = value
		}
	} else {
		specNode = first
	}
	var specs []string
	lit := false
	if specNode != nil {
		specs, lit = c.tsTexts(specNode)
	}
	if !lit || len(specs) == 0 {
		literalLike := false
		if unwrapped := tsUnwrap(specNode); unwrapped != nil {
			if unwrapped.Type() == "template_string" || unwrapped.Type() == "binary_expression" {
				literalLike = true
			}
		}
		switch {
		case object != nil || literalLike || len(args) > 1:
			c.unresolved(FamilyCommand, line, tsYargsNotLiteralCommand)
		default:
			c.unresolvedCLI(line, tsYargsModuleCommand)
		}
		return
	}
	parent := c.tsYargsCurrentScope(call)
	var aliases []string
	if object != nil {
		if value, ok := c.tsObjectGet(object, "aliases"); ok {
			if list, ok := c.tsTexts(value); ok {
				aliases = append(aliases, list...)
			}
		}
	}
	isDefault := false
	for _, spec := range specs {
		if tsYargsDefaultSpec(spec) {
			isDefault = true
		}
	}
	keptAliases := aliases[:0]
	for _, alias := range aliases {
		if tsYargsDefaultSpec(alias) {
			isDefault = true
			continue
		}
		keptAliases = append(keptAliases, alias)
	}
	aliases = keptAliases
	main := -1
	for i, spec := range specs {
		first, _ := tsYargsFirstWord(spec)
		if first != "" && !tsYargsDefaultSpec(spec) {
			main = i
			break
		}
	}
	if main < 0 {
		leaf, rest := tsYargsFirstWord(specs[0])
		if leaf == "" {
			c.unresolved(FamilyCommand, line, tsYargsCommandEmpty)
			return
		}
		c.tsYargsRecogniseCommand()
		for _, token := range tsYargsPositionalTokens(rest) {
			c.tsYargsPositional(token, line, parent)
		}
		c.tsYargsBuilder(object, args, parent, line)
		return
	}
	leaf, rest := tsYargsFirstWord(specs[main])
	if leaf == "" {
		c.unresolved(FamilyCommand, line, tsYargsCommandEmpty)
		return
	}
	path := leaf
	if parent != nil {
		path = *parent + " " + leaf
	}
	// Other literal specs are aliases of the main command; default aliases were dropped.
	var aliasNames []string
	for i, spec := range specs {
		if i == main || tsYargsDefaultSpec(spec) {
			continue
		}
		if word, _ := tsYargsFirstWord(spec); word != "" {
			aliasNames = append(aliasNames, word)
		}
	}
	aliasNames = append(aliasNames, aliases...)
	var detailParts []string
	if rest != "" {
		detailParts = append(detailParts, rest)
	}
	if len(aliasNames) > 0 {
		detailParts = append(detailParts, "alias "+strings.Join(aliasNames, ", "))
	}
	if isDefault {
		detailParts = append(detailParts, "default command")
	}
	tokens := tsYargsPositionalTokens(rest)
	c.tsYargsAddCommand(path, line, tsYargsJoinDetail(detailParts))
	scopeName := path
	for _, token := range tokens {
		c.tsYargsPositional(token, line, &scopeName)
	}
	c.tsYargsBuilder(object, args, &scopeName, line)
}

func (c *tsContext) tsYargsPositionalCall(call *sitter.Node, scope *string) {
	line := tsLine(call)
	args := tsCallArgs(call)
	if len(args) == 0 {
		c.unresolved(FamilyFlag, line, tsYargsNotLiteralPositional)
		return
	}
	key, ok := tsStringValue(args[0], c.source)
	if !ok {
		c.unresolved(FamilyFlag, line, tsYargsNotLiteralPositional)
		return
	}
	c.tsYargsPositional("<"+key+">", line, scope)
}

func (c *tsContext) tsYargsOptionCall(call *sitter.Node, scope *string) {
	line := tsLine(call)
	args := tsCallArgs(call)
	if len(args) == 0 {
		return
	}
	first := tsUnwrap(args[0])
	if object := c.tsObject(first); object != nil {
		c.tsYargsOptionsObject(object, scope)
		return
	}
	key, ok := tsStringValue(first, c.source)
	if !ok {
		c.unresolved(FamilyFlag, line, tsNotLiteralName)
		return
	}
	var options *sitter.Node
	if len(args) > 1 {
		options = args[1]
	}
	c.tsYargsOption(key, options, scope, line)
}

// tsYargsPair reads .alias(k, others), .implies(k, others) and .conflicts(k, others).
func (c *tsContext) tsYargsPair(method, key string, others []string, scope *string, line uint32) {
	if method == "alias" {
		c.tsYargsFlag(key, others, "", scope, line)
		return
	}
	c.tsYargsFlag(key, nil, "", scope, line)
	for _, other := range others {
		other = strings.TrimPrefix(other, "no-")
		c.tsYargsFlag(other, nil, "", scope, line)
	}
}

func (c *tsContext) tsYargsKeyCall(call *sitter.Node, method string, scope *string) {
	line := tsLine(call)
	args := tsCallArgs(call)
	pairs := method == "implies" || method == "conflicts"
	if len(args) == 0 {
		if method == "config" {
			c.tsYargsFlag("config", nil, "", scope, line)
		}
		return
	}
	first := tsUnwrap(args[0])
	if first == nil {
		return
	}
	if first.Type() == "number" {
		// .demand(2): a number of commands, not an option key.
		return
	}
	if object := c.tsObject(first); object != nil {
		if method == "config" {
			// .config({...}) holds values, not option names.
			return
		}
		for _, child := range tsSkipComments(tsNamed(object)) {
			if child.Type() != "pair" {
				c.unresolved(FamilyFlag, tsLine(child), tsYargsKeyNotLiteral)
				continue
			}
			keyNode := tsField(child, "key")
			if keyNode == nil {
				names := tsSkipComments(tsNamed(child))
				if len(names) > 0 {
					keyNode = names[0]
				}
			}
			key, ok := c.tsKeyName(keyNode)
			if !ok {
				c.unresolved(FamilyFlag, tsLine(child), tsNotLiteralName)
				continue
			}
			var others []string
			if method == "alias" || pairs {
				value := tsField(child, "value")
				if list, ok := c.tsTexts(value); ok {
					others = list
				} else {
					c.unresolved(FamilyFlag, tsLine(child), tsYargsConflictsNotLiteral)
				}
			}
			c.tsYargsPair(method, key, others, scope, tsLine(child))
		}
		return
	}
	keys, ok := c.tsTexts(first)
	if !ok {
		c.unresolved(FamilyFlag, line, tsNotLiteralName)
		return
	}
	var others []string
	if method == "alias" || pairs {
		if len(args) > 1 {
			second := tsUnwrap(args[1])
			if list, ok := c.tsTexts(second); ok {
				others = list
			} else if !(pairs && c.tsFunctionLike(second)) {
				c.unresolved(FamilyFlag, line, tsYargsConflictsNotLiteral)
			}
		}
	}
	for _, key := range keys {
		c.tsYargsPair(method, key, others, scope, line)
	}
}

// tsYargsCall reads one call expression on the yargs surface.
func (c *tsContext) tsYargsCall(call *sitter.Node) {
	if !c.tsYargsActive() {
		return
	}
	c.yargs.ensure()
	callee := tsUnwrap(tsField(call, "function"))
	if callee == nil {
		return
	}
	if c.tsYargsFactoryCall(call) {
		c.tsYargsRecognise()
		args := tsCallArgs(call)
		if len(args) > 0 {
			if start, ok := c.argvPassed(args[0]); ok {
				c.allowedArgv[start] = true
			}
		}
		return
	}
	if callee.Type() != "member_expression" {
		return
	}
	method := c.memberProp(callee)
	receiver := tsField(callee, "object")
	if !c.tsYargsRoot(receiver, call, 0) {
		return
	}
	c.tsYargsRecognise()
	line := tsLine(call)
	scope := c.tsYargsCurrentScope(call)
	switch method {
	case "command":
		c.tsYargsCommand(call)
	case "positional":
		c.tsYargsPositionalCall(call, scope)
	case "option", "options":
		c.tsYargsOptionCall(call, scope)
	case "parse", "parseAsync":
		args := tsCallArgs(call)
		if len(args) > 0 {
			if start, ok := c.argvPassed(args[0]); ok {
				c.allowedArgv[start] = true
			}
		}
	case "env":
		c.unresolved(FamilyEnv, line, tsYargsEnvPrefix)
	case "commandDir":
		c.unresolvedCLI(line, tsYargsCommandDir)
	case "parserConfiguration":
		c.unresolved(FamilyFlag, line, tsYargsParserConfiguration)
	case "strict", "strictOptions":
		if c.tsCommanderLiteralFalse(call) {
			c.unresolved(FamilyFlag, line, tsCommanderUndeclared)
		}
	case "strictCommands":
		if c.tsCommanderLiteralFalse(call) {
			c.unresolved(FamilyCommand, line, tsYargsStrictCommands)
		}
	default:
		if tsYargsKeyMethods[method] {
			c.tsYargsKeyCall(call, method, scope)
		}
	}
}

// tsYargsFinish is kept for symmetry with the other surfaces; aliases and commands are
// recorded during the walk, so there is no deferred yargs state to attach.
func (c *tsContext) tsYargsFinish() {}
