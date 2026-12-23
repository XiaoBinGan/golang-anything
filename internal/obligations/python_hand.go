//go:build cgo

package obligations

// This file is the bounded port of upstream src/obligations/python/hand.rs and of the raw
// handler recognition in python/routes.rs that it depends on. A handler that compares the request
// path to literals by hand cannot have its routes enumerated safely; it leaves one route site per
// function. Classes that answer requests directly (http.server, socketserver, xmlrpc, wsgiref) and
// WSGI/ASGI callables in files without a followed framework are route sites in their own right.
// The reason strings match upstream so the registry's unresolved entries line up.

import (
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
)

const (
	pyHandByHand  = "the path is matched by hand"
	pyRawServer   = "requests are handled by a raw http server; routes cannot be enumerated"
	pyRawCallable = "requests are handled by a raw WSGI or ASGI callable; routes cannot be enumerated"
)

// pyHandLook bounds the expression tree searched for a request path: a path comparison is short,
// and a chain of thousands of levels must not cost quadratic time.
const pyHandLook = 400

// The keys of the WSGI environment or the ASGI scope that hold the path.
var pyHandPathKeys = map[string]bool{
	"PATH_INFO": true, "REQUEST_URI": true, "RAW_URI": true, "REQUEST_PATH": true,
	"path": true, "raw_path": true,
}

// The parameters that hold the WSGI environment or the ASGI scope.
var pyHandRequestParams = map[string]bool{"environ": true, "env": true, "scope": true}

// The string and regular expression methods that compare a path to a pattern.
var pyHandMatchers = map[string]bool{
	"startswith": true, "endswith": true, "match": true, "fullmatch": true,
	"search": true, "removeprefix": true,
}

// The web frameworks whose routes a detector in this port can read. A WSGI or ASGI callable in a
// file that imports one of them is framework middleware, not evidence of a second service.
var pyHandFrameworkModules = map[string]bool{
	"flask": true, "quart": true, "fastapi": true, "starlette": true, "aiohttp": true, "django": true,
}

type pythonHandState struct {
	// paths holds variables assigned an expression that carries the request path.
	paths map[string]bool
}

func newPythonHandState() *pythonHandState {
	return &pythonHandState{paths: map[string]bool{}}
}

// handAssign records `path = self.path` or `path = urlparse(self.path).path`: the variable holds
// the request path.
func (c *pythonContext) handAssign(assignment *sitter.Node) {
	left := pyField(assignment, "left")
	right := pyField(assignment, "right")
	if left == nil || right == nil || left.Type() != "identifier" {
		return
	}
	if c.handCarriesPath(right) {
		c.hand.paths[pyText(left, c.source)] = true
	}
}

// handCompare files a site when a comparison tests the request path against a literal such as
// `/health` (==, !=, in), or when a match statement switches on the path.
func (c *pythonContext) handCompare(node *sitter.Node) {
	operands := pyNamed(node)
	path, literal := false, false
	for _, operand := range operands {
		if c.handCarriesPath(operand) {
			path = true
		}
		if c.handLiteralIn(operand) {
			literal = true
		}
	}
	if path && literal {
		c.handSite(node)
	}
}

// handCall files a site for `path.startswith('/api')`, `re.match('/x/(\\d+)', path)` and the other
// matchers: the path is compared with a pattern the framework detector cannot see.
func (c *pythonContext) handCall(call *sitter.Node) {
	fn := pyField(call, "function")
	if fn == nil || fn.Type() != "attribute" {
		return
	}
	attr := pyField(fn, "attribute")
	receiver := pyField(fn, "object")
	if attr == nil || receiver == nil {
		return
	}
	if !pyHandMatchers[pyText(attr, c.source)] {
		return
	}
	path := c.handCarriesPath(receiver)
	if !path {
		if arguments := pyField(call, "arguments"); arguments != nil {
			for _, arg := range pyNamed(arguments) {
				if c.handCarriesPath(arg) {
					path = true
					break
				}
			}
		}
	}
	if path {
		c.handSite(call)
	}
}

// handMatch files a site for `match self.path:`; the literal cases are the hand-written routes.
func (c *pythonContext) handMatch(node *sitter.Node) {
	if subject := pyField(node, "subject"); subject != nil && c.handCarriesPath(subject) {
		c.handSite(node)
	}
}

func (c *pythonContext) handSite(node *sitter.Node) {
	scope := c.root.ID()
	parent := node
	for i := 0; parent != nil && i < 256; i++ {
		parent = parent.Parent()
		if parent != nil && parent.Type() == "function_definition" {
			scope = parent.ID()
			break
		}
	}
	if c.once(scope, FamilyRoute, pyHandByHand) {
		c.unresolved(FamilyRoute, pyLine(node), pyHandByHand)
	}
}

// handCarriesPath reports whether the expression contains the request path, or a variable that
// holds it. The traversal is iterative and bounded so a deep expression cannot overflow the stack.
func (c *pythonContext) handCarriesPath(node *sitter.Node) bool {
	if node == nil {
		return false
	}
	stack := []*sitter.Node{node}
	seen := 0
	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		seen++
		if seen > pyHandLook {
			return false
		}
		if c.handIsPathSource(current) {
			return true
		}
		stack = append(stack, pyNamed(current)...)
	}
	return false
}

func (c *pythonContext) handIsPathSource(node *sitter.Node) bool {
	switch node.Type() {
	case "identifier":
		return c.hand.paths[pyText(node, c.source)]
	case "attribute":
		// `self.path` of a hand-written HTTP handler.
		if pyText(node, c.source) != "self.path" {
			return false
		}
		class := node.Parent()
		for i := 0; class != nil && i < 256; i++ {
			class = class.Parent()
			if class != nil && class.Type() == "class_definition" {
				return c.isRawHandler(class)
			}
		}
		return false
	case "subscript":
		// `environ["PATH_INFO"]`, `scope["path"]`.
		receiver := pyField(node, "value")
		index := pyField(node, "subscript")
		if receiver == nil || index == nil || !pyHandRequestParams[pyText(receiver, c.source)] {
			return false
		}
		key, ok := c.literalString(index)
		return ok && pyHandPathKeys[key]
	case "call":
		// `environ.get("PATH_INFO", "")`.
		fn := pyField(node, "function")
		if fn == nil || fn.Type() != "attribute" {
			return false
		}
		attr := pyField(fn, "attribute")
		receiver := pyField(fn, "object")
		if attr == nil || receiver == nil || pyText(attr, c.source) != "get" ||
			!pyHandRequestParams[pyText(receiver, c.source)] {
			return false
		}
		arguments := pyField(node, "arguments")
		if arguments == nil {
			return false
		}
		first := pyNamed(arguments)
		if len(first) == 0 {
			return false
		}
		key, ok := c.literalString(first[0])
		return ok && pyHandPathKeys[key]
	}
	return false
}

// handLiteralIn reports a string literal, or a list, tuple or set that contains one, whose text
// starts with `/`: the literal route patterns in `path in ('/a', '/b')`.
func (c *pythonContext) handLiteralIn(node *sitter.Node) bool {
	if node == nil {
		return false
	}
	switch node.Type() {
	case "list", "tuple", "set":
		for _, child := range pyNamed(node) {
			if c.handLiteralIn(child) {
				return true
			}
		}
		return false
	}
	value, ok := c.literalString(node)
	return ok && strings.HasPrefix(value, "/")
}

// isRawHandler reports a class that answers requests by hand: http.server's
// BaseHTTPRequestHandler family, socketserver's RequestHandler family, and the extended XML-RPC or
// WSGI handlers and servers. It is the same predicate upstream uses before treating self.path as
// the request path.
func (c *pythonContext) isRawHandler(class *sitter.Node) bool {
	if class == nil {
		return false
	}
	bases := pyField(class, "superclasses")
	if bases == nil {
		return false
	}
	for _, base := range pyNamed(bases) {
		q := c.qualify(base)
		if q == "" {
			continue
		}
		head, last := pyHead(q), pyLast(q)
		switch head {
		case "http":
			if strings.HasSuffix(last, "HTTPRequestHandler") {
				return true
			}
		case "socketserver", "SocketServer":
			if strings.HasSuffix(last, "RequestHandler") {
				return true
			}
		case "xmlrpc", "wsgiref":
			if strings.HasSuffix(last, "Handler") || strings.HasSuffix(last, "Server") {
				return true
			}
		}
	}
	return false
}

// rawServerClass files the class as a route site: its methods serve requests the framework
// detector cannot enumerate.
func (c *pythonContext) rawServerClass(class *sitter.Node) {
	if c.isRawHandler(class) {
		c.out.HasServer = true
		c.unresolved(FamilyRoute, pyLine(class), pyRawServer)
	}
}

// rawCallable files a WSGI (`environ, start_response`) or ASGI (`scope, receive, send`) function in
// a file with no framework whose routes can be read.
func (c *pythonContext) rawCallable(function *sitter.Node) {
	if c.routeFrameworkImported() {
		return
	}
	has := map[string]bool{}
	for _, name := range c.pyParameterNames(function) {
		has[name] = true
	}
	if has["start_response"] || (has["scope"] && has["receive"] && has["send"]) {
		c.out.HasServer = true
		c.unresolved(FamilyRoute, pyLine(function), pyRawCallable)
	}
}

func (c *pythonContext) routeFrameworkImported() bool {
	for _, qualified := range c.imports {
		if pyHandFrameworkModules[pyHead(qualified)] {
			return true
		}
	}
	return false
}

// pyParameterNames returns the named parameters of a function definition, in source order.
func (c *pythonContext) pyParameterNames(function *sitter.Node) []string {
	parameters := pyField(function, "parameters")
	if parameters == nil {
		return nil
	}
	var out []string
	for _, parameter := range pyNamed(parameters) {
		switch parameter.Type() {
		case "identifier":
			out = append(out, pyText(parameter, c.source))
		case "typed_parameter":
			for _, child := range pyNamed(parameter) {
				if child.Type() == "identifier" {
					out = append(out, pyText(child, c.source))
					break
				}
			}
		case "default_parameter", "typed_default_parameter":
			if name := pyField(parameter, "name"); name != nil {
				out = append(out, pyText(name, c.source))
			}
		}
	}
	return out
}
