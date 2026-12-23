//go:build cgo

package obligations

import (
	"strconv"
	"strings"
	"unicode/utf8"

	sitter "github.com/smacker/go-tree-sitter"
)

// This file ports the bounded framework-configuration reader of upstream
// src/obligations/python/config.rs: Flask's from_envvar/from_prefixed_env and Starlette's
// Config(...)(key), Config.get and config.get forms. It also reports a tracked Config that is
// passed on before a scan can name what is read through it. General variable escapes (parsers and
// commands passed to other functions) belong to the separate upstream leak.rs reader and are not
// part of this file.

const pythonConfigNotLiteral = "environment variable name is not a string literal"

type pyConfigPrefix struct {
	literal bool
	value   string
}

type pythonConfigState struct {
	starlette map[string]pyConfigPrefix // var_key -> prefix or computed expression
	escaped   map[string]bool
}

func newPythonConfigState() *pythonConfigState {
	return &pythonConfigState{
		starlette: map[string]pyConfigPrefix{},
		escaped:   map[string]bool{},
	}
}

func pyHead(qualified string) string {
	if dot := strings.IndexByte(qualified, '.'); dot >= 0 {
		return qualified[:dot]
	}
	return qualified
}

func pyLast(qualified string) string {
	if dot := strings.LastIndexByte(qualified, '.'); dot >= 0 {
		return qualified[dot+1:]
	}
	return qualified
}

func pyClip(text string) string {
	flat := strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(flat) > 40 {
		return string([]rune(flat)[:40]) + "..."
	}
	return flat
}

func (c *pythonContext) importsModule(name string) bool {
	if _, ok := c.imports[name]; ok {
		return true
	}
	for _, qualified := range c.imports {
		if pyHead(qualified) == name {
			return true
		}
	}
	return false
}

// pyCallMethod returns the receiver and attribute of a call written `receiver.method(...)`.
func pyCallMethod(call *sitter.Node, source []byte) (*sitter.Node, string, bool) {
	fn := pyField(call, "function")
	if fn == nil || fn.Type() != "attribute" {
		return nil, "", false
	}
	receiver := pyField(fn, "object")
	attribute := pyField(fn, "attribute")
	if receiver == nil || attribute == nil {
		return nil, "", false
	}
	return receiver, pyText(attribute, source), true
}

// pyArgAt returns the positional argument at index, or the keyword argument when that position is
// absent, matching upstream Args::get.
func pyArgAt(args pyArgs, index int, name string) *sitter.Node {
	if node := args.positionalAt(index); node != nil {
		return node
	}
	return args.keyword(name)
}

// pyKey is the dotted name of an identifier or attribute chain, the key under which upstream
// follows parser, web and configuration objects.
func pyKey(node *sitter.Node, source []byte) (string, bool) {
	if node == nil {
		return "", false
	}
	switch node.Type() {
	case "identifier":
		return pyText(node, source), true
	case "attribute":
		object := pyField(node, "object")
		attribute := pyField(node, "attribute")
		if object == nil || attribute == nil {
			return "", false
		}
		base, ok := pyKey(object, source)
		if !ok {
			return "", false
		}
		return base + "." + pyText(attribute, source), true
	}
	return "", false
}

func pyBaseIdentifier(node *sitter.Node) *sitter.Node {
	current := node
	for i := 0; i < 256 && current != nil; i++ {
		switch current.Type() {
		case "identifier":
			return current
		case "attribute":
			current = pyField(current, "object")
		default:
			return nil
		}
	}
	return nil
}

// configVarKey is upstream var_key for configuration variables: a plain name carries the id of
// the non-module scope that binds it, while self.x and module names stay at file level.
func (c *pythonContext) configVarKey(node *sitter.Node) (string, bool) {
	plain, ok := pyKey(node, c.source)
	if !ok {
		return "", false
	}
	base := pyBaseIdentifier(node)
	if base == nil {
		return plain, true
	}
	if name := pyText(base, c.source); name == "self" || name == "cls" {
		return plain, true
	}
	if scope, ok := c.scopes.binding(base, c.source); ok {
		return plain + "@" + strconv.FormatUint(uint64(scope), 10), true
	}
	return plain, true
}

// starletteConfig reads Config(env_file, environ=..., env_prefix=...). An explicit environment or
// a computed prefix makes the eventual environment names unnameable; the text travels with the
// result so the call site can report why.
func (c *pythonContext) starletteConfig(call *sitter.Node) (pyConfigPrefix, bool) {
	if call == nil || call.Type() != "call" {
		return pyConfigPrefix{}, false
	}
	fn := pyField(call, "function")
	qualified := c.qualify(fn)
	if pyHead(qualified) != "starlette" || pyLast(qualified) != "Config" {
		return pyConfigPrefix{}, false
	}
	args := c.args(call)
	if environ := pyArgAt(args, 1, "environ"); environ != nil {
		return pyConfigPrefix{literal: false, value: "environ=" + pyClip(pyText(environ, c.source))}, true
	}
	if args.splat && pyArgAt(args, 2, "env_prefix") == nil {
		return pyConfigPrefix{literal: false, value: "*args or **kwargs"}, true
	}
	prefix := pyArgAt(args, 2, "env_prefix")
	if prefix == nil {
		return pyConfigPrefix{literal: true, value: ""}, true
	}
	if literal, ok := c.literalString(prefix); ok {
		return pyConfigPrefix{literal: true, value: literal}, true
	}
	return pyConfigPrefix{literal: false, value: "env_prefix=" + pyClip(pyText(prefix, c.source))}, true
}

// readConfigs records every variable assigned a Starlette Config before the walk, so a reference
// in a function declared before the assignment is still resolved.
func (c *pythonContext) readConfigs() {
	if !c.importsModule("starlette") {
		return
	}
	stack := []*sitter.Node{c.root}
	for len(stack) > 0 {
		node := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if node.Type() == "assignment" {
			left := pyField(node, "left")
			right := pyField(node, "right")
			if left != nil && right != nil {
				if prefix, ok := c.starletteConfig(right); ok {
					if key, ok := c.configVarKey(left); ok {
						c.config.starlette[key] = prefix
					}
				}
			}
		}
		children := pyNamed(node)
		for i := len(children) - 1; i >= 0; i-- {
			stack = append(stack, children[i])
		}
	}
}

// configCall handles the configuration reads of a call.
func (c *pythonContext) configCall(call *sitter.Node) {
	c.flaskConfigCall(call)
	c.starletteConfigCall(call)
}

func (c *pythonContext) flaskConfigCall(call *sitter.Node) {
	receiver, method, ok := pyCallMethod(call, c.source)
	if !ok || (method != "from_envvar" && method != "from_prefixed_env") {
		return
	}
	configReceiver := receiver.Type() == "attribute" &&
		pyField(receiver, "attribute") != nil &&
		pyText(pyField(receiver, "attribute"), c.source) == "config"
	if !configReceiver && !c.importsModule("flask") && !c.importsModule("quart") {
		return
	}
	c.recognised(FamilyEnv, "flask")
	args := c.args(call)
	at := pyLine(call)
	if method == "from_envvar" {
		node := pyArgAt(args, 0, "variable_name")
		name, ok := c.literalString(node)
		if !ok {
			c.unresolved(FamilyEnv, at, pythonConfigNotLiteral)
			return
		}
		detail := "path of a Flask config file (from_envvar)"
		c.found(FamilyEnv, name, at, nil, &detail)
		return
	}
	reason := "FLASK_"
	if node := pyArgAt(args, 0, "prefix"); node != nil {
		if prefix, ok := c.literalString(node); ok {
			reason = prefix + "_"
		} else {
			c.unresolved(FamilyEnv, at, "Flask reads every environment variable under a prefix that is not a literal ("+
				pyClip(pyText(node, c.source))+") (from_prefixed_env); they are not enumerated")
			return
		}
	}
	if strings.HasSuffix(reason, "_") {
		reason = "Flask reads every environment variable that starts with " + reason
	} else {
		reason = "Flask reads every environment variable under " + reason
	}
	c.unresolved(FamilyEnv, at, reason+" (from_prefixed_env); they are not enumerated")
}

func (c *pythonContext) starletteConfigCall(call *sitter.Node) {
	fn := pyField(call, "function")
	if fn == nil {
		return
	}
	var prefix pyConfigPrefix
	var ok bool
	if receiver, method, isMethod := pyCallMethod(call, c.source); isMethod {
		if method == "get" {
			prefix, ok = c.configOf(receiver)
		}
	} else {
		prefix, ok = c.configOf(fn)
	}
	if !ok {
		return
	}
	c.recognised(FamilyEnv, "starlette")
	at := pyLine(call)
	if !prefix.literal {
		c.unresolved(FamilyEnv, at, "starlette Config reads its variables under a prefix that is not known ("+
			prefix.value+"); they are not enumerated")
		return
	}
	args := c.args(call)
	name, literal := c.literalString(pyArgAt(args, 0, "key"))
	if !literal {
		c.unresolved(FamilyEnv, at, pythonConfigNotLiteral)
		return
	}
	var detail *string
	if def := pyArgAt(args, 2, "default"); def != nil {
		value := "default " + pyClip(pyText(def, c.source))
		detail = &value
	}
	c.found(FamilyEnv, prefix.value+name, at, nil, detail)
}

// configOf resolves the Config an expression stands for: a tracked variable or a direct
// constructor call.
func (c *pythonContext) configOf(node *sitter.Node) (pyConfigPrefix, bool) {
	if node == nil {
		return pyConfigPrefix{}, false
	}
	if node.Type() == "call" {
		return c.starletteConfig(node)
	}
	if len(c.config.starlette) == 0 {
		return pyConfigPrefix{}, false
	}
	key, ok := c.configVarKey(node)
	if !ok {
		return pyConfigPrefix{}, false
	}
	prefix, ok := c.config.starlette[key]
	return prefix, ok
}

// configFinish reports each tracked Config that is used somewhere other than a direct call,
// config.get, its binding site, or an import/definition name. What is read through that alias
// cannot be enumerated.
func (c *pythonContext) configFinish() {
	if len(c.config.starlette) == 0 {
		return
	}
	stack := []*sitter.Node{c.root}
	for len(stack) > 0 {
		node := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if node.Type() == "identifier" {
			if key, ok := c.configVarKey(node); ok {
				if _, tracked := c.config.starlette[key]; tracked && !c.configReadHere(node) {
					if !c.config.escaped[key] {
						c.config.escaped[key] = true
						shown := key
						if at := strings.IndexByte(shown, '@'); at >= 0 {
							shown = shown[:at]
						}
						c.unresolved(FamilyEnv, pyLine(node), "starlette Config "+shown+
							" is passed on; the variables read through it are not enumerated")
					}
				}
			}
		}
		children := pyNamed(node)
		for i := len(children) - 1; i >= 0; i-- {
			stack = append(stack, children[i])
		}
	}
}

// configReadHere is true when the identifier is itself called, read through .get, or is the
// target/name of the small set of surrounding forms upstream treats as consumed.
func (c *pythonContext) configReadHere(node *sitter.Node) bool {
	parent := node.Parent()
	if parent == nil {
		return true
	}
	is := func(field string) bool {
		child := pyField(parent, field)
		return child != nil && child.ID() == node.ID()
	}
	switch parent.Type() {
	case "call":
		return is("function")
	case "attribute":
		if is("object") {
			attribute := pyField(parent, "attribute")
			call := parent.Parent()
			return attribute != nil && pyText(attribute, c.source) == "get" &&
				call != nil && call.Type() == "call" &&
				pyField(call, "function") != nil && pyField(call, "function").ID() == parent.ID()
		}
		return true
	case "keyword_argument", "function_definition", "class_definition":
		return is("name")
	case "assignment":
		return is("left")
	case "import_from_statement", "dotted_name", "aliased_import":
		return true
	}
	return false
}
