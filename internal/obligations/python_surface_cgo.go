//go:build cgo

package obligations

import (
	"context"
	"fmt"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
	"github.com/smacker/go-tree-sitter/python"
)

// scanPythonSurface parses source and runs the bounded surface reader. ok is false when no parser
// is available, in which case Build leaves the surface families unknown.
func scanPythonSurface(path, source string) (pythonScan, bool) {
	p := sitter.NewParser()
	p.SetLanguage(python.GetLanguage())
	tree, err := p.ParseCtx(context.Background(), nil, []byte(source))
	if err != nil || tree == nil {
		return pythonScan{}, false
	}
	defer tree.Close()
	root := tree.RootNode()
	if root.HasError() {
		line := pyFirstErrorLine(root)
		out := pythonScan{}
		for _, family := range []Family{FamilyCommand, FamilyFlag, FamilyRoute, FamilyEnv} {
			out.Unresolved = append(out.Unresolved, pythonUnresolved{
				Family: family,
				Line:   line,
				Reason: "the file has a syntax error; its command, flag, route and environment surface is not enumerated",
			})
		}
		return out, true
	}
	ctx := newPythonContext(path, []byte(source), root)
	ctx.readImports()
	ctx.readConfigs()
	ctx.readPythonMounts()
	ctx.readDjangoRoutes()
	ctx.walk(ctx.root, ctx.root.ID(), false)
	ctx.finish()
	return ctx.out, true
}

// pythonContext is the state of one file's scan. Scope ids are the node ids of the function or
// class that opened a scope; lookup climbs the parent chain, so a parser created at module level is
// visible from main(). A name bound by a parameter is deliberately not tracked: calls on it are
// outside what this bounded reader proves.
type pythonContext struct {
	path   string
	source []byte
	root   *sitter.Node
	out    pythonScan

	// imports maps a local name to the qualified name it denotes: `os as o` gives o -> os,
	// `from os import getenv as ge` gives ge -> os.getenv.
	imports map[string]string
	// vars holds values the reader follows, keyed by scope id and the plain local name.
	vars map[uintptr]map[string]pythonVar
	// parents records the lexical parent of each scope, for module-level lookup from a function.
	parents map[uintptr]uintptr
	// scopes is the binding table used to resolve configuration variables and to notice local
	// names that hide imports. Other readers still use vars/parents for their bounded lookups.
	scopes *pythonScopes
	// config holds the tracked Flask/Starlette environment readers and escaped Config variables.
	config *pythonConfigState
	// clickDefs remembers locally declared click commands/groups by function name.
	clickDefs map[string]pythonClickDef
	// typer holds the bounded Typer application state, resolved at the end of the file.
	typer *pyTyperState
	// functions maps locally defined function names to their definitions for typer.run.
	functions map[string]*sitter.Node
	// mounts holds the composed Blueprint/APIRouter prefixes read once before the walk.
	mounts *pyMountState
	// hand tracks variables that hold the request path and files hand-matched routes.
	hand *pythonHandState
	// leaks tracks argparse/Typer objects passed on without being read, and the functions that
	// can hand a parameter on to code outside this file.
	leaks *pyLeakState
	// seenUnresolvedOnePerFunction prevents one dynamic call from being reported at every nested
	// traversal. It is keyed by scope and family/reason, not by a count.
	reported map[string]bool
	// libraryReported holds the environment helpers and other servers already filed as sites.
	libraryReported map[string]bool
	// environs holds variables assigned `environs.Env()` (or attribute chains), as libs.rs does.
	environs map[string]bool
}

type pythonVarKind uint8

const (
	pyParser pythonVarKind = iota + 1
	pySubparsers
	pyEnv
	pyGetenv
	pyWeb
	pyClickGroup
	pyTyper
)

type pythonVar struct {
	kind    pythonVarKind
	command string // argparse command path that owns flags; empty is the root parser
	web     string // flask, fastapi, starlette, aiohttp, typer
	prefix  string // Blueprint/APIRouter constructor prefix, when literal
	click   string // click group path for a locally declared command
	name    string // key of a tracked web container or Typer application
}

type pythonClickDef struct {
	path    string
	scope   string // the scope written in flag ids: function name, or the command path
	isGroup bool
}

func newPythonContext(path string, source []byte, root *sitter.Node) *pythonContext {
	return &pythonContext{
		path:            path,
		source:          source,
		root:            root,
		imports:         map[string]string{},
		vars:            map[uintptr]map[string]pythonVar{},
		parents:         map[uintptr]uintptr{},
		scopes:          readPythonScopes(root, source),
		config:          newPythonConfigState(),
		clickDefs:       map[string]pythonClickDef{},
		functions:       map[string]*sitter.Node{},
		typer:           newPyTyperState(),
		hand:            newPythonHandState(),
		leaks:           newPythonLeakState(root, source),
		reported:        map[string]bool{},
		libraryReported: map[string]bool{},
		environs:        map[string]bool{},
	}
}

func pyText(n *sitter.Node, source []byte) string {
	if n == nil {
		return ""
	}
	return n.Content(source)
}

func pyLine(n *sitter.Node) uint32 {
	if n == nil {
		return 0
	}
	return n.StartPoint().Row + 1
}

func pyNamed(n *sitter.Node) []*sitter.Node {
	if n == nil {
		return nil
	}
	out := make([]*sitter.Node, 0, n.NamedChildCount())
	for i := uint32(0); i < n.NamedChildCount(); i++ {
		out = append(out, n.NamedChild(int(i)))
	}
	return out
}

func pyField(n *sitter.Node, field string) *sitter.Node {
	if n == nil {
		return nil
	}
	child := n.ChildByFieldName(field)
	if child == nil || child.IsNull() {
		return nil
	}
	return child
}

// readImports fills imports from the file's import statements. Imports are module-wide, matching
// Python: a function that imports a name makes it visible at the module's lookup table here.
func (c *pythonContext) readImports() {
	var walk func(*sitter.Node)
	walk = func(n *sitter.Node) {
		if n == nil {
			return
		}
		switch n.Type() {
		case "import_statement":
			for _, child := range pyNamed(n) {
				c.readPlainImport(child)
			}
		case "import_from_statement":
			c.readFromImport(n)
		}
		for _, child := range pyNamed(n) {
			walk(child)
		}
	}
	walk(c.root)
}

func (c *pythonContext) readPlainImport(n *sitter.Node) {
	module := pyText(n, c.source)
	local := module
	aliased := n.Type() == "aliased_import"
	if aliased {
		if name := pyField(n, "name"); name != nil {
			module = pyText(name, c.source)
		}
		if alias := pyField(n, "alias"); alias != nil {
			local = pyText(alias, c.source)
		}
	} else if dot := strings.IndexByte(module, '.'); dot >= 0 {
		// `import os.path` binds os, while `import os.path as p` binds p to the whole module.
		local = module[:dot]
	}
	c.imports[local] = local
	if aliased {
		c.imports[local] = module
	}
	c.notePackageImport(module, pyLine(n))
	c.noteUnsupportedImport(module, pyLine(n))
}

func (c *pythonContext) readFromImport(n *sitter.Node) {
	module := ""
	for _, child := range pyNamed(n) {
		if child.Type() == "dotted_name" || child.Type() == "relative_import" {
			module = pyText(child, c.source)
			break
		}
	}
	c.notePackageImport(module, pyLine(n))
	c.noteUnsupportedImport(module, pyLine(n))
	for _, child := range pyNamed(n) {
		if child.Type() == "dotted_name" && pyText(child, c.source) == module {
			continue
		}
		switch child.Type() {
		case "aliased_import":
			name := pyField(child, "name")
			alias := pyField(child, "alias")
			if name != nil && alias != nil {
				c.imports[pyText(alias, c.source)] = module + "." + pyText(name, c.source)
			}
		case "dotted_name":
			name := pyText(child, c.source)
			c.imports[name] = module + "." + name
		case "wildcard_import":
			c.unresolved(FamilyCommand, pyLine(n), "names are imported with *; commands and flags are not followed")
			c.unresolved(FamilyFlag, pyLine(n), "names are imported with *; commands and flags are not followed")
			c.unresolved(FamilyRoute, pyLine(n), "names are imported with *; routes are not followed")
			c.unresolved(FamilyEnv, pyLine(n), "names are imported with *; environment reads are not followed")
		}
	}
}

// qualify returns the import-qualified name of an expression: an identifier, or an attribute
// chain rooted at an identifier. Local variables the reader follows are resolved too, so an
// imported `getenv as ge` and `env = os.environ` both reach the canonical os name.
func (c *pythonContext) qualify(n *sitter.Node) string {
	if n == nil {
		return ""
	}
	if base := pyBaseIdentifier(n); base != nil && c.scopes.shadowsImport(base, c.source) {
		return ""
	}
	switch n.Type() {
	case "identifier":
		name := pyText(n, c.source)
		if q, ok := c.imports[name]; ok {
			return q
		}
		return ""
	case "attribute":
		obj := pyField(n, "object")
		if obj == nil {
			return ""
		}
		base := c.qualify(obj)
		if base == "" {
			return ""
		}
		attr := pyField(n, "attribute")
		if attr == nil {
			return ""
		}
		return base + "." + pyText(attr, c.source)
	}
	return ""
}

func (c *pythonContext) label(n *sitter.Node) string {
	if n == nil {
		return ""
	}
	return pyText(n, c.source)
}

func (c *pythonContext) found(family Family, name string, line uint32, scope, detail *string) {
	c.out.Found = append(c.out.Found, Found{Family: family, Name: name, Line: line, Scope: cloneString(scope), Detail: cloneString(detail)})
}

func (c *pythonContext) unresolved(family Family, line uint32, reason string) {
	c.out.Unresolved = append(c.out.Unresolved, pythonUnresolved{Family: family, Line: line, Reason: reason})
}

func (c *pythonContext) recognised(family Family, name string) {
	c.out.Recognised = append(c.out.Recognised, Recognition{Family: family, Name: name})
}

func (c *pythonContext) setVar(scope uintptr, name string, v pythonVar) {
	if name == "" {
		return
	}
	bindings := c.vars[scope]
	if bindings == nil {
		bindings = map[string]pythonVar{}
		c.vars[scope] = bindings
	}
	bindings[name] = v
}

func (c *pythonContext) lookupVar(scope uintptr, name string) (pythonVar, bool) {
	for {
		if bindings := c.vars[scope]; bindings != nil {
			if v, ok := bindings[name]; ok {
				return v, true
			}
		}
		parent, ok := c.parents[scope]
		if !ok || parent == scope {
			return pythonVar{}, false
		}
		scope = parent
	}
}

func (c *pythonContext) once(scope uintptr, family Family, reason string) bool {
	key := fmt.Sprintf("%d:%s:%s", scope, family, reason)
	if c.reported[key] {
		return false
	}
	c.reported[key] = true
	return true
}

// walk visits nodes in source order. Assignments are read before their children so a parser is
// known to the calls on the right and to later statements; decorators are handled as a group and
// are not visited as ordinary calls.
func (c *pythonContext) walk(n *sitter.Node, scope uintptr, inMain bool) {
	if n == nil {
		return
	}
	switch n.Type() {
	case "decorated_definition":
		c.decoratedDefinition(n, scope, inMain)
		return
	case "function_definition":
		c.rawCallable(n)
		if name := pyField(n, "name"); name != nil {
			c.setPlainBinding(scope, pyText(name, c.source))
			c.functions[pyText(name, c.source)] = n
		}
		body := pyField(n, "body")
		if body != nil {
			c.walkFunctionBody(n, body, scope, inMain)
		}
		return
	case "class_definition":
		c.rawServerClass(n)
		if name := pyField(n, "name"); name != nil {
			c.setPlainBinding(scope, pyText(name, c.source))
		}
		body := pyField(n, "body")
		if body != nil {
			c.walkClassBody(n, body, scope, inMain)
		}
		return
	case "lambda":
		// A lambda is deferred; walking it with its own scope keeps its locals out of the module.
		body := pyField(n, "body")
		if body != nil {
			c.walk(body, n.ID(), inMain)
		}
		return
	case "if_statement":
		if c.isMainGuard(n) {
			if branch := pyField(n, "consequence"); branch != nil {
				c.walk(branch, scope, true)
			}
			return
		}
	case "assignment":
		c.handAssign(n)
		c.libraryAssign(n)
		c.assignment(n, scope)
	case "comparison_operator":
		c.handCompare(n)
	case "match_statement":
		c.handMatch(n)
	case "subscript":
		c.envFromSubscript(n, scope)
	case "call":
		c.call(n, scope, inMain)
	case "attribute", "identifier":
		q := c.qualify(n)
		if q == "sys.argv" {
			c.argvUse(n, scope)
		}
		if q == "os.environ" || q == "os.environb" {
			c.environObjectUse(n, scope)
		}
		c.trackedReference(n, scope)
		c.libraryReference(n)
	}
	for _, child := range pyNamed(n) {
		c.walk(child, scope, inMain)
	}
}

func (c *pythonContext) setPlainBinding(scope uintptr, name string) {
	// Binding a plain Python name hides an import/local object in real Python. The bounded
	// detector only needs to drop a followed value whose name is rebound.
	if bindings := c.vars[scope]; bindings != nil {
		delete(bindings, name)
	}
}

func (c *pythonContext) walkFunctionBody(def, body *sitter.Node, parentScope uintptr, inMain bool) {
	c.parents[def.ID()] = parentScope
	// Parameters are not followed values. Imports remain module-wide.
	for _, child := range pyNamed(body) {
		c.walk(child, def.ID(), inMain)
	}
}

func (c *pythonContext) walkClassBody(def, body *sitter.Node, parentScope uintptr, inMain bool) {
	c.parents[def.ID()] = parentScope
	for _, child := range pyNamed(body) {
		c.walk(child, def.ID(), inMain)
	}
}

func (c *pythonContext) assignment(n *sitter.Node, scope uintptr) {
	left := pyField(n, "left")
	right := pyField(n, "right")
	if left == nil || left.Type() != "identifier" || right == nil {
		return
	}
	name := pyText(left, c.source)
	c.setPlainBinding(scope, name)
	if v, ok := c.value(right, scope); ok {
		if (v.kind == pyWeb || v.kind == pyTyper) && v.name == "" {
			v.name = name
		}
		c.setVar(scope, name, v)
		if v.kind == pyTyper {
			c.typerAppConstructor(right, name)
		}
	}
}

// value resolves an expression to a followed object: a literal alias of os.environ/getenv, or a
// constructor/method call whose result is one of the objects above.
func (c *pythonContext) value(n *sitter.Node, scope uintptr) (pythonVar, bool) {
	if n == nil {
		return pythonVar{}, false
	}
	switch n.Type() {
	case "identifier":
		if v, ok := c.lookupVar(scope, pyText(n, c.source)); ok {
			return v, true
		}
		switch c.qualify(n) {
		case "os.environ", "os.environb":
			return pythonVar{kind: pyEnv}, true
		case "os.getenv", "os.getenvb":
			return pythonVar{kind: pyGetenv}, true
		}
	case "call":
		return c.callValue(n, scope)
	case "attribute":
		attr := pyField(n, "attribute")
		obj := pyField(n, "object")
		if attr != nil && obj != nil {
			switch pyText(attr, c.source) {
			case "router", "routes":
				if base, ok := c.value(obj, scope); ok && base.kind == pyWeb {
					return base, true
				}
			}
		}
	}
	return pythonVar{}, false
}

func (c *pythonContext) callValue(call *sitter.Node, scope uintptr) (pythonVar, bool) {
	fn := pyField(call, "function")
	q := c.qualify(fn)
	switch q {
	case "argparse.ArgumentParser":
		c.out.HasCLI = true
		return pythonVar{kind: pyParser}, true
	}
	if con, ok := c.constructorOf(call); ok {
		switch con.library + "." + con.name {
		case "typer.Typer":
			c.recognised(FamilyCommand, "typer")
			c.recognised(FamilyFlag, "typer")
			return pythonVar{kind: pyTyper, web: "typer"}, true
		case "flask.Blueprint", "quart.Blueprint":
			c.recognised(FamilyRoute, "flask")
			c.out.HasServer = true
			v := pythonVar{kind: pyWeb, web: "flask"}
			if lit := c.keywordLiteral(call, "url_prefix"); lit != nil {
				v.prefix = *lit
			}
			return v, true
		case "flask.Flask", "flask.Quart", "quart.Quart", "fastapi.FastAPI", "fastapi.APIRouter",
			"starlette.Starlette", "starlette.Router", "aiohttp.Application", "aiohttp.RouteTableDef":
			c.recognised(FamilyRoute, routeLibrary(con.head+"."+con.name))
			c.out.HasServer = true
			if con.library == "fastapi" && con.name == "FastAPI" && c.args(call).keyword("root_path") != nil {
				c.unresolved(FamilyRoute, pyLine(call), "routes are mounted under a prefix (root_path); listed paths under it are relative")
			}
			v := pythonVar{kind: pyWeb, web: routeLibrary(con.head + "." + con.name)}
			if con.name == "APIRouter" {
				if lit := c.keywordLiteral(call, "prefix"); lit != nil {
					v.prefix = *lit
				}
			}
			return v, true
		}
	}
	// `argparse.ArgumentParser as AP` and `from argparse import ArgumentParser` have already been
	// qualified to argparse.ArgumentParser. Constructors are matched above.
	if fn != nil && fn.Type() == "attribute" {
		obj := pyField(fn, "object")
		attr := pyField(fn, "attribute")
		if obj == nil || attr == nil {
			return pythonVar{}, false
		}
		receiver, ok := c.value(obj, scope)
		if !ok {
			return pythonVar{}, false
		}
		method := pyText(attr, c.source)
		switch receiver.kind {
		case pyParser:
			switch method {
			case "add_subparsers":
				return pythonVar{kind: pySubparsers, command: receiver.command}, true
			case "add_argument_group", "add_mutually_exclusive_group":
				return receiver, true
			}
		case pySubparsers:
			if method == "add_parser" {
				name := c.positionalLiteral(call, 0)
				if name == nil {
					return pythonVar{}, false
				}
				path := joinCommand(receiver.command, *name)
				return pythonVar{kind: pyParser, command: path}, true
			}
		}
	}
	return pythonVar{}, false
}

func routeLibrary(q string) string {
	switch pythonModuleHead(q) {
	case "typer":
		return "typer"
	case "flask":
		return "flask"
	case "quart":
		return "flask"
	case "fastapi":
		return "fastapi"
	case "starlette":
		return "starlette"
	case "aiohttp":
		return "aiohttp"
	case "django":
		return "django"
	}
	return ""
}

func joinCommand(parent, child string) string {
	if parent == "" {
		return child
	}
	return parent + " " + child
}

// pyFirstErrorLine is the line of the first syntax error or missing node.
func pyFirstErrorLine(root *sitter.Node) uint32 {
	var found *sitter.Node
	var visit func(*sitter.Node)
	visit = func(n *sitter.Node) {
		if n == nil || found != nil {
			return
		}
		if n.IsError() || n.IsMissing() {
			found = n
			return
		}
		for i := uint32(0); i < n.ChildCount(); i++ {
			visit(n.Child(int(i)))
		}
	}
	visit(root)
	if found == nil {
		return 1
	}
	return pyLine(found)
}

// noteUnsupportedImport records import-only parser sites, as upstream OTHER_PARSERS does. An
// environment helper or other server is reported when a reference uses it (python_libs.go), not
// when it is imported: importing dotenv reads no variable by itself.
func (c *pythonContext) noteUnsupportedImport(module string, line uint32) {
	head := pythonModuleHead(module)
	for _, parser := range pythonUnsupportedParsers {
		if head != parser || parser == "argparse" || parser == "click" || parser == "typer" {
			continue
		}
		reason := "arguments are parsed by " + parser + ", which this bounded detector does not follow"
		c.unresolved(FamilyCommand, line, reason)
		c.unresolved(FamilyFlag, line, reason)
	}
}
