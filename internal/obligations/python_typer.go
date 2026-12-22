//go:build cgo

package obligations

import (
	"fmt"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
)

// The Typer detector is a bounded port of upstream python/typer.rs. It follows applications
// constructed in this file, @app.command/@app.callback decorators, function parameters with
// typer.Option/typer.Argument (including Annotated), typer.run(main), app()/app.add_typer()
// and resolves command paths at the end of the file. Applications imported from elsewhere are
// filed as unresolved sites: their contents and mount position are not visible here.

type pyTyperState struct {
	apps  map[string]*pyTyperApp
	order []string
	links []pyTyperLink
	run   map[string]bool
}

type pyTyperApp struct {
	key         string
	name        string
	line        uint32
	external    bool
	hasCallback bool
	commands    []pyTyperCommand
	callbacks   []pyTyperFlag
}

type pyTyperCommand struct {
	name  string
	line  uint32
	flags []pyTyperFlag
}

type pyTyperFlag struct {
	name   string
	line   uint32
	detail *string
}

type pyTyperLink struct {
	parent  string
	sub     string
	name    string
	hasName bool
	line    uint32
}

func newPyTyperState() *pyTyperState {
	return &pyTyperState{apps: map[string]*pyTyperApp{}, run: map[string]bool{}}
}

func (c *pythonContext) typerAppFor(key string, line uint32, external bool) *pyTyperApp {
	if key == "" {
		return nil
	}
	if app, ok := c.typer.apps[key]; ok {
		return app
	}
	app := &pyTyperApp{key: key, line: line, external: external}
	c.typer.apps[key] = app
	c.typer.order = append(c.typer.order, key)
	return app
}

func (c *pythonContext) typerAppConstructor(call *sitter.Node, key string) {
	line := pyLine(call)
	app := c.typerAppFor(key, line, false)
	if app == nil {
		return
	}
	if lit := c.keywordLiteral(call, "name"); lit != nil {
		app.name = *lit
	}
	args := c.args(call)
	if args.keyword("name") != nil && app.name == "" {
		c.unresolved(FamilyCommand, line, "typer application name is not a string literal")
	}
	if args.keyword("context_settings") != nil || args.keyword("cls") != nil {
		c.unresolved(FamilyFlag, line, "Typer context_settings/cls may add or rename options; they are not enumerated")
	}
}

func (c *pythonContext) typerReceiver(obj *sitter.Node, scope uintptr) (string, bool) {
	if obj == nil {
		return "", false
	}
	if v, ok := c.value(obj, scope); ok && v.kind == pyTyper {
		if v.name != "" {
			return v.name, true
		}
	}
	if obj.Type() == "identifier" && c.typerImported() && c.pythonModuleImported("click") == false {
		name := pyText(obj, c.source)
		c.typerAppFor(name, pyLine(obj), true)
		return name, true
	}
	return "", false
}

// typerDecorated registers @app.command/@app.callback on a function. The decorator must be a
// call on an application that this file builds or that is known to come from Typer.
func (c *pythonContext) typerDecorated(def *sitter.Node, decorators []*sitter.Node, scope uintptr) {
	for _, dec := range decorators {
		expr := dec.NamedChild(0)
		if expr == nil || expr.Type() != "call" {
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
		if method != "command" && method != "callback" {
			continue
		}
		key, ok := c.typerReceiver(obj, scope)
		if !ok {
			// An application constructed elsewhere: note it if the call is visibly Typer-shaped.
			if obj.Type() != "identifier" || !c.typerImported() {
				continue
			}
			key = pyText(obj, c.source)
			c.typerAppFor(key, pyLine(expr), true)
		}
		c.typerRegister(expr, method, key, def)
	}
}

func (c *pythonContext) typerRegister(call *sitter.Node, method, key string, def *sitter.Node) {
	line := pyLine(call)
	args := c.args(call)
	app := c.typerAppFor(key, line, false)
	if app == nil {
		return
	}
	c.recognised(FamilyCommand, "typer")
	c.recognised(FamilyFlag, "typer")
	if args.keyword("context_settings") != nil || args.keyword("cls") != nil {
		c.unresolved(FamilyFlag, line, "Typer command context_settings/cls may add or rename options; they are not enumerated")
	}
	flags := c.typerFlags(def)
	if method == "callback" {
		app.hasCallback = true
		app.callbacks = append(app.callbacks, flags...)
		return
	}
	nameNode := args.positionalAt(0)
	if nameNode == nil {
		nameNode = args.keyword("name")
	}
	name := ""
	if nameNode != nil {
		s, ok := c.literalString(nameNode)
		if !ok || s == "" {
			c.unresolved(FamilyCommand, line, "command name is not a string literal")
			return
		}
		name = s
	} else {
		fnName := ""
		if n := pyField(def, "name"); n != nil {
			fnName = pyText(n, c.source)
		}
		name = strings.ReplaceAll(strings.ToLower(fnName), "_", "-")
	}
	app.commands = append(app.commands, pyTyperCommand{name: name, line: line, flags: flags})
}

func (c *pythonContext) typerImported() bool {
	for _, q := range c.imports {
		if pythonModuleHead(q) == "typer" {
			return true
		}
	}
	return false
}

func (c *pythonContext) pythonModuleImported(module string) bool {
	for _, q := range c.imports {
		if pythonModuleHead(q) == module {
			return true
		}
	}
	return false
}

// typerRun handles typer.run(main).
func (c *pythonContext) typerRun(call *sitter.Node, scope uintptr, inMain bool) {
	line := pyLine(call)
	c.recognised(FamilyFlag, "typer")
	args := c.args(call)
	fn := args.positionalAt(0)
	if fn == nil {
		fn = args.keyword("function")
	}
	if fn == nil || fn.Type() != "identifier" {
		c.unresolved(FamilyCommand, line, "typer.run is given a function that is not defined in this file")
		return
	}
	def, ok := c.functions[pyText(fn, c.source)]
	if !ok {
		c.unresolved(FamilyCommand, line, "typer.run is given a function that is not defined in this file")
		return
	}
	c.recognised(FamilyCommand, "typer")
	for _, flag := range c.typerFlags(def) {
		c.found(FamilyFlag, flag.name, flag.line, nil, flag.detail)
	}
	if inMain || scope == c.root.ID() {
		c.out.HasCLI = true
	}
}

func (c *pythonContext) typerFlags(function *sitter.Node) []pyTyperFlag {
	params := pyField(function, "parameters")
	if params == nil {
		return nil
	}
	var flags []pyTyperFlag
	for _, parameter := range pyNamed(params) {
		nameNode := pyField(parameter, "name")
		typeNode := pyField(parameter, "type")
		defaultNode := pyField(parameter, "value")
		switch parameter.Type() {
		case "identifier":
			nameNode = parameter
			typeNode = nil
			defaultNode = nil
		case "typed_parameter":
			for _, child := range pyNamed(parameter) {
				if child.Type() == "identifier" {
					nameNode = child
					break
				}
			}
			if typeNode == nil {
				for _, child := range pyNamed(parameter) {
					if child.ID() != nameNode.ID() && child.Type() != "comment" {
						typeNode = child
					}
				}
			}
		case "default_parameter":
			typeNode = nil
		case "typed_default_parameter":
			// fields are read above
		default:
			continue
		}
		if nameNode == nil || nameNode.Type() != "identifier" {
			continue
		}
		name := pyText(nameNode, c.source)
		if name == "self" || name == "cls" {
			continue
		}
		line := pyLine(parameter)
		spec, specCall := c.typerParameterSpec(typeNode, defaultNode)
		switch spec {
		case "option":
			if flag, ok := c.typerOptionFlag(name, typeNode, defaultNode, specCall, line); ok {
				flags = append(flags, flag)
			}
		case "argument":
			if typeNode != nil && c.typerContextAnnotation(typeNode) {
				continue
			}
			if specCall != nil {
				c.typerEnvvar(specCall, line)
			}
			optional := c.typerArgumentOptional(defaultNode, specCall)
			variadic := typeNode != nil && c.typerCollection(typeNode)
			detail := pyPositional
			flags = append(flags, pyTyperFlag{name: pyPositionalName(name, optional, variadic), line: line, detail: &detail})
		}
	}
	return flags
}

// typerParameterSpec returns "option", "argument" or "" and the typer.Option/Argument call when
// one was found. Defaults follow Typer: a default (other than ...) makes an option; without a
// default the parameter is an argument.
func (c *pythonContext) typerParameterSpec(annotation, def *sitter.Node) (string, *sitter.Node) {
	var calls []*sitter.Node
	if annotation != nil {
		collectPyCalls(annotation, &calls)
	}
	if def != nil {
		calls = append([]*sitter.Node{def}, calls...)
	}
	for _, node := range calls {
		if node.Type() != "call" {
			continue
		}
		q := c.callQualified(pyField(node, "function"), 0)
		if pythonModuleHead(q) != "typer" {
			continue
		}
		switch lastQualified(q) {
		case "Option":
			return "option", node
		case "Argument":
			return "argument", node
		}
	}
	if def != nil {
		return "option", nil
	}
	return "argument", nil
}

func collectPyCalls(n *sitter.Node, out *[]*sitter.Node) {
	if n == nil {
		return
	}
	if n.Type() == "call" {
		*out = append(*out, n)
	}
	for _, child := range pyNamed(n) {
		collectPyCalls(child, out)
	}
}

func (c *pythonContext) typerOptionFlag(name string, annotation, def, call *sitter.Node, line uint32) (pyTyperFlag, bool) {
	args := pyArgs{keywords: map[string]*sitter.Node{}}
	if call != nil {
		args = c.args(call)
		c.typerEnvvar(call, line)
	}
	var spellings []string
	for _, p := range args.positional {
		s, ok := c.literalString(p)
		if !ok {
			continue
		}
		for _, part := range strings.Split(s, "/") {
			part = strings.TrimSpace(part)
			if strings.HasPrefix(part, "-") {
				spellings = append(spellings, part)
			}
		}
	}
	if primary, detail := pyFlagNames(spellings); primary != "" {
		return pyTyperFlag{name: primary, line: line, detail: pyStringPtr(detail)}, true
	}
	long := "--" + strings.ReplaceAll(name, "_", "-")
	var detail *string
	if c.typerBoolean(annotation, def, args) {
		d := "--no-" + strings.ReplaceAll(name, "_", "-")
		detail = &d
	}
	return pyTyperFlag{name: long, line: line, detail: detail}, true
}

func (c *pythonContext) typerEnvvar(call *sitter.Node, line uint32) {
	env := c.args(call).keyword("envvar")
	if env == nil {
		return
	}
	names, ok := c.literalStrings(env)
	if !ok {
		c.unresolved(FamilyEnv, line, "environment variable name is not a string literal")
		return
	}
	detail := "option envvar"
	for _, name := range names {
		if name != "" {
			c.found(FamilyEnv, name, line, nil, &detail)
		}
	}
}

func (c *pythonContext) typerBoolean(annotation, def *sitter.Node, args pyArgs) bool {
	isBoolLiteral := func(n *sitter.Node) bool {
		return n != nil && (n.Type() == "true" || n.Type() == "false")
	}
	if isBoolLiteral(def) {
		return true
	}
	if len(args.positional) > 0 && isBoolLiteral(args.positional[0]) {
		return true
	}
	if annotation != nil && c.typerMentionsBool(annotation, 0) {
		return true
	}
	return false
}

func (c *pythonContext) typerMentionsBool(n *sitter.Node, depth int) bool {
	if n == nil || depth > 20 {
		return false
	}
	switch n.Type() {
	case "identifier":
		return pyText(n, c.source) == "bool"
	case "call", "string", "comment":
		return false
	}
	for _, child := range pyNamed(n) {
		if c.typerMentionsBool(child, depth+1) {
			return true
		}
	}
	return false
}

func (c *pythonContext) typerCollection(annotation *sitter.Node) bool {
	found := false
	var walk func(*sitter.Node)
	walk = func(n *sitter.Node) {
		if n == nil || found {
			return
		}
		if n.Type() == "identifier" {
			switch pyText(n, c.source) {
			case "List", "list", "Sequence", "Set", "set", "Tuple", "tuple", "Iterable":
				found = true
			}
		}
		for _, child := range pyNamed(n) {
			walk(child)
		}
	}
	walk(annotation)
	return found
}

func (c *pythonContext) typerContextAnnotation(annotation *sitter.Node) bool {
	found := false
	var walk func(*sitter.Node)
	walk = func(n *sitter.Node) {
		if n == nil || found {
			return
		}
		if n.Type() == "identifier" || n.Type() == "attribute" {
			q := c.qualify(n)
			if q != "" && (pythonModuleHead(q) == "typer" || pythonModuleHead(q) == "click") && lastQualified(q) == "Context" {
				found = true
			}
		}
		for _, child := range pyNamed(n) {
			walk(child)
		}
	}
	walk(annotation)
	return found
}

// typerArgumentOptional implements typer.Argument's optionality and the parameter's own default.
func (c *pythonContext) typerArgumentOptional(def, call *sitter.Node) bool {
	hasDefault := func(n *sitter.Node) bool {
		args := c.args(n)
		if first := args.positionalAt(0); first != nil {
			if first.Type() != "ellipsis" {
				return true
			}
		} else if first == nil && args.keyword("default") == nil && args.keyword("default_factory") == nil {
			return false
		}
		if v := args.keyword("default"); v != nil && v.Type() != "ellipsis" {
			return true
		}
		return args.keyword("default_factory") != nil
	}
	switch {
	case def != nil && call != nil && def.ID() == call.ID():
		return hasDefault(call)
	case def != nil:
		return def.Type() != "ellipsis"
	case call != nil:
		return hasDefault(call)
	}
	return false
}

func (c *pythonContext) typerLink(call *sitter.Node, parent string, scope uintptr) {
	args := c.args(call)
	subNode := args.positionalAt(0)
	if subNode == nil {
		subNode = args.keyword("typer_instance")
	}
	sub := ""
	if subNode != nil && subNode.Type() == "identifier" {
		sub = pyText(subNode, c.source)
	}
	link := pyTyperLink{parent: parent, sub: sub, line: pyLine(call)}
	if nameNode := args.keyword("name"); nameNode != nil {
		if s, ok := c.literalString(nameNode); ok {
			link.name = s
			link.hasName = true
		}
	}
	c.typer.links = append(c.typer.links, link)
}

func (c *pythonContext) typerCalled(call *sitter.Node, scope uintptr, inMain bool) {
	fn := pyField(call, "function")
	if fn == nil {
		return
	}
	if v, ok := c.value(fn, scope); ok && v.kind == pyTyper && v.name != "" {
		if inMain || scope == c.root.ID() {
			c.typer.run[v.name] = true
			c.out.HasCLI = true
		}
	}
}

func (c *pythonContext) typerApplied(call *sitter.Node, scope uintptr) {
	// `app.command("name")(function)`: the decorator applied by hand to a function in this file.
	decorator := pyField(call, "function")
	if decorator == nil || decorator.Type() != "call" {
		return
	}
	fn := pyField(decorator, "function")
	if fn == nil || fn.Type() != "attribute" {
		return
	}
	attr := pyField(fn, "attribute")
	obj := pyField(fn, "object")
	if attr == nil || obj == nil {
		return
	}
	method := pyText(attr, c.source)
	if method != "command" && method != "callback" {
		return
	}
	key, ok := c.typerReceiver(obj, scope)
	if !ok {
		return
	}
	target := c.args(call).positionalAt(0)
	if target == nil || target.Type() != "identifier" {
		c.unresolved(FamilyCommand, pyLine(call), "command is registered with a function that is not defined in this file")
		return
	}
	def, ok := c.functions[pyText(target, c.source)]
	if !ok {
		c.unresolved(FamilyCommand, pyLine(call), "command is registered with a function that is not defined in this file")
		return
	}
	c.typerRegister(decorator, method, key, def)
}

// typerFinish resolves application paths and emits commands/options. Unrun, unmounted
// applications stay relative and produce sites, matching the upstream rule.
func (c *pythonContext) typerFinish() {
	if c.typer == nil {
		return
	}
	state := c.typer
	for _, link := range state.links {
		sub, exists := state.apps[link.sub]
		name := ""
		if link.hasName {
			name = link.name
		} else if exists && sub.name != "" {
			name = sub.name
		}
		if name == "" {
			c.unresolved(FamilyCommand, link.line, "sub-application is added without a name that is a string literal")
			continue
		}
		full := append(c.typerPath(link.parent, 0), name)
		c.found(FamilyCommand, strings.Join(full, " "), link.line, nil, nil)
		if !exists || sub.external {
			reason := fmt.Sprintf("sub-application %q commands are nested; listed commands under it are relative", name)
			c.unresolved(FamilyCommand, link.line, reason)
		}
	}
	for _, key := range state.order {
		app := state.apps[key]
		path := c.typerPath(key, 0)
		mounted := false
		for _, l := range state.links {
			if l.sub == key {
				mounted = true
			}
		}
		run := state.run[key]
		if !mounted && !run {
			reason := fmt.Sprintf("typer app %s is declared here but run or mounted elsewhere", pyShown(key))
			if app.external {
				reason = fmt.Sprintf("typer app %s is not created in this file; the place of its commands is not known here", pyShown(key))
			}
			c.unresolved(FamilyCommand, app.line, reason)
			c.unresolved(FamilyFlag, app.line, reason)
		}
		linked := false
		for _, l := range state.links {
			if l.parent == key {
				linked = true
			}
		}
		single := len(path) == 0 && !app.external && !linked && len(app.commands) == 1 && !app.hasCallback
		var scope *string
		if len(path) > 0 {
			s := strings.Join(path, " ")
			scope = &s
		}
		for _, flag := range app.callbacks {
			c.found(FamilyFlag, flag.name, flag.line, scope, flag.detail)
		}
		for _, command := range app.commands {
			fullParts := append(append([]string{}, path...), command.name)
			full := strings.Join(fullParts, " ")
			cmdScope := scope
			if single {
				if run {
					cmdScope = nil
				} else {
					s := full
					cmdScope = &s
				}
			} else {
				c.found(FamilyCommand, full, command.line, nil, nil)
				s := full
				cmdScope = &s
			}
			for _, flag := range command.flags {
				c.found(FamilyFlag, flag.name, flag.line, cmdScope, flag.detail)
			}
		}
	}
}

func (c *pythonContext) typerPath(key string, depth int) []string {
	if depth > 32 {
		return nil
	}
	for _, l := range c.typer.links {
		if l.sub != key {
			continue
		}
		name := l.name
		if !l.hasName {
			if app, ok := c.typer.apps[key]; ok {
				name = app.name
			}
		}
		if name == "" {
			name = key
		}
		return append(c.typerPath(l.parent, depth+1), name)
	}
	return nil
}

func pyShown(s string) string {
	if s == "" {
		return "<anonymous>"
	}
	return s
}
