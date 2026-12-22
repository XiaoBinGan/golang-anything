//go:build cgo

package obligations

import (
	"fmt"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
)

// This file ports the bounded remainder of upstream python/routes.rs that the first Go reader
// left unsupported: Starlette Route/WebSocketRoute constructors and inline Mount prefixes,
// aiohttp web.get/web.route/RouteTableDef registrations, and the Typer call forms.
// Django's URLConf reader lives in python_django.go.

var pyVerbs = map[string]string{
	"get": "GET", "post": "POST", "put": "PUT", "patch": "PATCH", "delete": "DELETE",
	"head": "HEAD", "options": "OPTIONS", "trace": "TRACE",
}

var pyMethodNames = map[string]string{
	"GET": "GET", "POST": "POST", "PUT": "PUT", "PATCH": "PATCH", "DELETE": "DELETE",
	"HEAD": "HEAD", "OPTIONS": "OPTIONS", "TRACE": "TRACE", "*": "ANY",
}

func (c *pythonContext) typerCallSite(call *sitter.Node, scope uintptr, inMain bool) {
	fn := pyField(call, "function")
	if fn == nil {
		return
	}
	q := c.callQualified(fn, scope)
	if q == "typer.run" {
		c.typerRun(call, scope, inMain)
		return
	}
	c.typerCalled(call, scope, inMain)
	if fn.Type() == "call" {
		c.typerApplied(call, scope)
	}
}

// qualifiedRouteCall handles route constructors and aiohttp web.* helpers called directly,
// independent of a tracked app object.
func (c *pythonContext) qualifiedRouteCall(call *sitter.Node, scope uintptr) {
	fn := pyField(call, "function")
	if fn == nil {
		return
	}
	q := c.callQualified(fn, scope)
	if q == "" {
		return
	}
	head := pythonModuleHead(q)
	name := lastQualified(q)
	switch head {
	case "starlette", "fastapi":
		switch name {
		case "Route", "APIRoute":
			c.starletteRouteConstructor(call, scope, false)
		case "WebSocketRoute", "APIWebSocketRoute":
			c.starletteRouteConstructor(call, scope, true)
		case "Mount":
			c.starletteMount(call)
		case "Host":
			c.unresolved(FamilyRoute, pyLine(call), "routes are mounted under a host (Host); listed paths under it are relative")
		}
	case "aiohttp":
		switch name {
		case "get", "post", "put", "patch", "delete", "head", "options", "trace":
			c.aiohttpDirectRoute(call, pyVerbs[name], 0)
		case "route":
			args := c.args(call)
			methodNode := args.positionalAt(0)
			if methodNode == nil {
				methodNode = args.keyword("method")
			}
			m, ok := c.literalString(methodNode)
			canonical, known := pyMethodNames[strings.ToUpper(m)]
			if !ok || !known {
				c.unresolved(FamilyRoute, pyLine(call), "route method is not a literal method name")
				return
			}
			path := args.positionalAt(1)
			if path == nil {
				path = args.keyword("path")
			}
			c.emitInlineRoute(call, "aiohttp", []string{canonical}, path, args.positionalAt(2))
		case "view":
			c.aiohttpDirectRoute(call, "ANY", 0)
		case "static":
			c.unresolved(FamilyRoute, pyLine(call), "static files are mounted under a prefix (web.static); listed paths under it are relative")
		}
	}
}

func (c *pythonContext) aiohttpDirectRoute(call *sitter.Node, method string, pathIndex int) {
	args := c.args(call)
	path := args.positionalAt(pathIndex)
	if path == nil {
		path = args.keyword("path")
	}
	handlerIndex := pathIndex + 1
	c.emitInlineRoute(call, "aiohttp", []string{method}, path, args.positionalAt(handlerIndex))
}

func (c *pythonContext) starletteRouteConstructor(call *sitter.Node, scope uintptr, websocket bool) {
	args := c.args(call)
	path := args.positionalAt(0)
	if path == nil {
		path = args.keyword("path")
	}
	line := pyLine(call)
	var methods []string
	if websocket {
		methods = []string{"WEBSOCKET"}
	} else if n := args.keyword("methods"); n != nil {
		ms, ok := c.routeMethods(n, []string{"GET"})
		if !ok {
			c.unresolved(FamilyRoute, line, "route methods are not string literals")
			return
		}
		methods = ms
	} else {
		methods = []string{"GET"}
	}
	handler := args.positionalAt(1)
	if handler == nil {
		handler = args.keyword("endpoint")
	}
	c.emitInlineRoute(call, "starlette", methods, path, handler)
}

// starletteMount does not emit routes itself: Route constructors inside its inline routes= list
// receive the Mount prefix through emitInlineRoute's ancestor walk. A Mount whose routes live in
// a name or another module is a site.
func (c *pythonContext) starletteMount(call *sitter.Node) {
	args := c.args(call)
	routes := args.keyword("routes")
	if routes != nil && routes.Type() == "list" {
		allRoutes := true
		for _, item := range pyNamed(routes) {
			if item.Type() == "comment" {
				continue
			}
			if item.Type() != "call" {
				allRoutes = false
				break
			}
			q := c.callQualified(pyField(item, "function"), 0)
			last := lastQualified(q)
			head := pythonModuleHead(q)
			if (head != "starlette" && head != "fastapi") || (last != "Route" && last != "WebSocketRoute" && last != "Mount" && last != "APIRoute" && last != "APIWebSocketRoute") {
				allRoutes = false
				break
			}
		}
		if allRoutes {
			return
		}
	}
	c.unresolved(FamilyRoute, pyLine(call), "routes are mounted by Mount; this bounded detector does not follow its routes from a name or another module")
}

// inlineRoutePlace returns the composed prefixes under the literal Mount/APIRouter constructors
// enclosing a Route constructor call. Unreadable prefixes are marked relative with a site.
func (c *pythonContext) inlineRoutePlace(call *sitter.Node) (prefixes []string, relative []bool, opens []pyMountOpen) {
	type segment struct {
		prefix   string
		relative bool
		open     *pyMountOpen
	}
	var segments []segment
	current := call
	for depth := 0; depth < 64; depth++ {
		parent := current.Parent()
		if parent == nil {
			break
		}
		if parent.Type() == "call" {
			fn := pyField(parent, "function")
			// Only an ancestor that receives the route as an argument applies; skip the call's
			// own callee chain.
			if fn == nil || fn.ID() == current.ID() {
				current = parent
				continue
			}
			q := c.callQualified(fn, 0)
			head := pythonModuleHead(q)
			last := lastQualified(q)
			if (head == "starlette" || head == "fastapi") && last == "Mount" {
				args := c.args(parent)
				node := args.positionalAt(0)
				if node == nil {
					node = args.keyword("path")
				}
				if node != nil {
					if s, ok := c.literalString(node); ok {
						segments = append(segments, segment{prefix: s})
					} else {
						msg := fmt.Sprintf("a Mount prefix is not a literal (%s); listed paths under it are relative", clipPython(pyText(node, c.source)))
						segments = append(segments, segment{relative: true, open: &pyMountOpen{line: pyLine(parent), reason: msg}})
					}
				}
			}
			if head == "fastapi" && last == "APIRouter" {
				args := c.args(parent)
				if node := args.keyword("prefix"); node != nil {
					if s, ok := c.literalString(node); ok {
						segments = append(segments, segment{prefix: s})
					} else {
						msg := fmt.Sprintf("an APIRouter prefix is not a literal (%s); listed paths under it are relative", clipPython(pyText(node, c.source)))
						segments = append(segments, segment{relative: true, open: &pyMountOpen{line: pyLine(parent), reason: msg}})
					}
				}
			}
		}
		current = parent
	}
	places := []string{""}
	rels := []bool{false}
	// Ancestors were collected from the inside out; compose from the outermost inwards.
	for i := len(segments) - 1; i >= 0; i-- {
		seg := segments[i]
		if seg.open != nil {
			opens = append(opens, *seg.open)
		}
		if seg.relative {
			for j := range rels {
				rels[j] = true
			}
			continue
		}
		// FastAPI concatenates prefixes; Starlette Mount also concatenates its path.
		for j := range places {
			places[j] += seg.prefix
		}
	}
	return places, rels, opens
}

func (c *pythonContext) emitInlineRoute(call *sitter.Node, library string, methods []string, pathNode, handlerNode *sitter.Node) {
	line := pyLine(call)
	c.recognised(FamilyRoute, library)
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
	handler := ""
	if handlerNode != nil {
		handler = clipPython(pyText(handlerNode, c.source))
	}
	places, relative, opens := c.inlineRoutePlace(call)
	for _, open := range opens {
		c.unresolved(FamilyRoute, open.line, open.reason)
	}
	for _, method := range methods {
		for i, prefix := range places {
			full := composeRoutePath(library, prefix, path)
			detail := ""
			if handler != "" {
				detail = "handler " + handler
			}
			if relative[i] {
				if detail != "" {
					detail += "; " + pyMountRelative
				} else {
					detail = pyMountRelative
				}
			}
			var dp *string
			if detail != "" {
				d := detail
				dp = &d
			}
			c.found(FamilyRoute, method+" "+full, line, nil, dp)
		}
	}
}
