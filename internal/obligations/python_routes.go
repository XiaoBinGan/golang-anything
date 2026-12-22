//go:build cgo

package obligations

import (
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
)

// decoratedDefinition handles the two decorator surfaces the bounded reader follows: click
// commands/options and Flask/FastAPI routes. A decorator is not an ordinary call, so its body is
// dispatched here and never traversed as a call by walk.
func (c *pythonContext) decoratedDefinition(n *sitter.Node, scope uintptr, inMain bool) {
	def := pyField(n, "definition")
	if def == nil {
		def = pyField(n, "definition")
	}
	// tree-sitter Python's decorated_definition exposes its definition as field "definition".
	if def == nil {
		for _, child := range pyNamed(n) {
			if child.Type() == "function_definition" || child.Type() == "class_definition" {
				def = child
				break
			}
		}
	}
	var decorators []*sitter.Node
	for _, child := range pyNamed(n) {
		if child.Type() == "decorator" {
			decorators = append(decorators, child)
		}
	}
	if def == nil || def.Type() != "function_definition" {
		if def != nil {
			c.walk(def, scope, inMain)
		}
		return
	}
	fnName := ""
	if name := pyField(def, "name"); name != nil {
		fnName = pyText(name, c.source)
		c.setPlainBinding(scope, fnName)
		c.functions[fnName] = def
	}
	for _, dec := range decorators {
		expr := dec.NamedChild(0)
		if expr == nil || expr.Type() != "call" {
			continue
		}
		c.routeDecorator(expr, fnName, scope)
	}
	c.clickDecorators(decorators, fnName, scope)
	c.typerDecorated(def, decorators, scope)
	c.walkFunctionBody(def, pyField(def, "body"), scope, inMain)
}

// routeDecorator reads `@app.get("/x")`, `@app.route("/x", methods=[...])`,
// `@app.api_route(...)` and `@app.websocket(...)`. The app must be a locally tracked Flask or
// FastAPI constructor; an arbitrary `.get("/x")` decorator is not a route.
func (c *pythonContext) routeDecorator(expr *sitter.Node, handler string, scope uintptr) {
	fn := pyField(expr, "function")
	if fn == nil || fn.Type() != "attribute" {
		return
	}
	obj := pyField(fn, "object")
	methodNode := pyField(fn, "attribute")
	if obj == nil || methodNode == nil {
		return
	}
	web, ok := c.value(obj, scope)
	if !ok || web.kind != pyWeb {
		return
	}
	method := pyText(methodNode, c.source)
	line := pyLine(expr)
	args := c.args(expr)
	switch method {
	case "get", "post", "put", "delete", "patch", "head", "options":
		c.routeAdd(web, strings.ToUpper(method), args.positionalAt(0), nil, handler, line)
	case "websocket":
		c.routeAdd(web, "WEBSOCKET", args.positionalAt(0), nil, handler, line)
	case "route":
		pathNode := args.positionalAt(0)
		if pathNode == nil {
			pathNode = args.keyword("rule")
		}
		methods, ok := c.routeMethods(args.keyword("methods"), []string{"GET"})
		if !ok {
			c.unresolved(FamilyRoute, line, "route methods are not string literals")
			return
		}
		c.routeAdd(web, "", pathNode, methods, handler, line)
	case "api_route":
		pathNode := args.positionalAt(0)
		methods, ok := c.routeMethods(args.keyword("methods"), []string{"GET"})
		if !ok {
			c.unresolved(FamilyRoute, line, "route methods are not string literals")
			return
		}
		c.routeAdd(web, "", pathNode, methods, handler, line)
	}
}

func (c *pythonContext) routeMethods(n *sitter.Node, fallback []string) ([]string, bool) {
	if n == nil {
		return fallback, true
	}
	values, ok := c.literalStrings(n)
	if !ok || len(values) == 0 {
		return nil, false
	}
	for i := range values {
		values[i] = strings.ToUpper(values[i])
	}
	return values, true
}

// routeAdd emits one route per method (or one route with method fixed for decorators like get()).
// pathNode is required; a non-literal or interpolated path is an unresolved site.
func (c *pythonContext) routeAdd(web pythonVar, method string, pathNode *sitter.Node, methods []string, handler string, line uint32) {
	c.recognised(FamilyRoute, web.web)
	c.out.HasServer = true
	if pathNode == nil {
		c.unresolved(FamilyRoute, line, "route path is missing")
		return
	}
	path, ok := c.literalString(pathNode)
	if !ok || path == "" {
		c.unresolved(FamilyRoute, line, "route path is not a string literal")
		return
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	if method == "" {
		if len(methods) == 0 {
			c.unresolved(FamilyRoute, line, "route methods are not string literals")
			return
		}
		for _, m := range methods {
			c.routeAddWithPlaces(web, m, path, handler, line)
		}
		return
	}
	c.routeAddWithPlaces(web, method, path, handler, line)
}

func (c *pythonContext) routeFound(method, path, handler string, line uint32) {
	name := method + " " + path
	var detail *string
	if handler != "" {
		value := "handler " + handler
		detail = &value
	}
	c.found(FamilyRoute, name, line, nil, detail)
}

// webMethod covers registration calls after a web object exists. Flask/FastAPI/Starlette/aiohttp
// registrations are enumerated when their path/methods are literals. include_router and
// register_blueprint prefixes are composed before the walk by readPythonMounts; mount and
// add_subapp are unresolved rather than silently treated as complete.
func (c *pythonContext) webMethod(call *sitter.Node, web pythonVar, method string, scope uintptr) {
	line := pyLine(call)
	args := c.args(call)
	c.recognised(FamilyRoute, web.web)
	c.out.HasServer = true
	switch method {
	case "add_url_rule":
		pathNode := args.positionalAt(0)
		if pathNode == nil {
			pathNode = args.keyword("rule")
		}
		methods, ok := c.routeMethods(args.keyword("methods"), []string{"ANY"})
		if !ok {
			c.unresolved(FamilyRoute, line, "route methods are not string literals")
			return
		}
		handler := ""
		if n := args.positionalAt(1); n != nil {
			if s, ok := c.literalString(n); ok {
				handler = s
			}
		}
		if handler == "" {
			if n := args.keyword("endpoint"); n != nil {
				if s, ok := c.literalString(n); ok {
					handler = s
				}
			}
		}
		if handler == "" {
			if n := args.keyword("view_func"); n != nil {
				handler = pyText(n, c.source)
			}
		}
		c.routeAdd(web, "", pathNode, methods, handler, line)
	case "add_api_route":
		pathNode := args.positionalAt(0)
		methods, ok := c.routeMethods(args.keyword("methods"), []string{"GET"})
		if !ok {
			c.unresolved(FamilyRoute, line, "route methods are not string literals")
			return
		}
		handler := ""
		if n := args.positionalAt(1); n != nil {
			handler = pyText(n, c.source)
		}
		c.routeAdd(web, "", pathNode, methods, handler, line)
	case "add_api_websocket_route", "add_websocket_route":
		handler := ""
		if n := args.positionalAt(1); n != nil {
			handler = pyText(n, c.source)
		}
		c.routeAdd(web, "WEBSOCKET", args.positionalAt(0), nil, handler, line)
	case "add_route":
		if web.web == "aiohttp" {
			first, ok := c.literalString(args.positionalAt(0))
			method, known := pyMethodNames[strings.ToUpper(first)]
			if !ok || !known {
				c.unresolved(FamilyRoute, line, "route method is not a literal method name")
				return
			}
			handler := ""
			if n := args.positionalAt(2); n != nil {
				handler = pyText(n, c.source)
			}
			c.routeAdd(web, method, args.positionalAt(1), nil, handler, line)
			return
		}
		methods, ok := c.routeMethods(args.keyword("methods"), []string{"GET"})
		if !ok {
			c.unresolved(FamilyRoute, line, "route methods are not string literals")
			return
		}
		handler := ""
		if n := args.positionalAt(1); n != nil {
			handler = pyText(n, c.source)
		}
		c.routeAdd(web, "", args.positionalAt(0), methods, handler, line)
	case "add_view":
		handler := ""
		if n := args.positionalAt(1); n != nil {
			handler = pyText(n, c.source)
		}
		c.routeAdd(web, "ANY", args.positionalAt(0), nil, handler, line)
	case "add_get", "add_post", "add_put", "add_patch", "add_delete", "add_head", "add_options":
		if web.web == "aiohttp" {
			handler := ""
			if n := args.positionalAt(1); n != nil {
				handler = pyText(n, c.source)
			}
			c.routeAdd(web, strings.ToUpper(strings.TrimPrefix(method, "add_")), args.positionalAt(0), nil, handler, line)
		}
	case "add_resource":
		if web.web == "aiohttp" {
			c.unresolved(FamilyRoute, line, "route is added through a resource object")
		} else {
			c.unresolved(FamilyRoute, line, "route is added through a resource object whose paths are not enumerated")
		}
	case "add_static":
		c.unresolved(FamilyRoute, line, "static files are mounted under a prefix (add_static); listed paths under it are relative")
	case "add_routes":
		// The RouteTableDef entries were already declared by their decorators or web.* calls.
	case "include_router", "register_blueprint":
		// Composed by readPythonMounts before the walk; failures are filed there.
	case "mount", "add_subapp":
		reason := "routes are mounted by " + method + "; this bounded detector does not follow mount prefixes"
		c.unresolved(FamilyRoute, line, reason)
	}
}
