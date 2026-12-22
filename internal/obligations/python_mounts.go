//go:build cgo

package obligations

import (
	"fmt"
	"sort"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
)

// This file is a bounded port of upstream python/mounts.rs plus python/routes.rs constructor
// handling. It composes Blueprint(url_prefix=...) + register_blueprint(url_prefix=...) and
// APIRouter(prefix=...) + include_router(prefix=...) prefixes before routes are emitted. An
// unmounted or otherwise unreadable prefix keeps the route relative, marks the detail, and
// leaves an unresolved site. Mount()/add_subapp()/add_routes() composition remains outside this
// bounded reader; those calls produce sites in webMethod.

const pyMountRelative = "relative to a mount prefix that was not read"

type pyConstructor struct {
	library string // flask, fastapi, starlette, aiohttp, typer
	head    string // import head, e.g. quart
	name    string
}

func (c *pythonContext) constructorOf(call *sitter.Node) (pyConstructor, bool) {
	if call == nil || call.Type() != "call" {
		return pyConstructor{}, false
	}
	q := c.callQualified(pyField(call, "function"), 0)
	if q == "" {
		return pyConstructor{}, false
	}
	head := pythonModuleHead(q)
	name := lastQualified(q)
	switch head {
	case "flask":
		if name == "Flask" || name == "Blueprint" {
			return pyConstructor{library: "flask", head: head, name: name}, true
		}
	case "quart":
		if name == "Quart" || name == "Blueprint" {
			return pyConstructor{library: "flask", head: head, name: name}, true
		}
	case "fastapi":
		if name == "FastAPI" || name == "APIRouter" {
			return pyConstructor{library: "fastapi", head: head, name: name}, true
		}
	case "starlette":
		if name == "Starlette" || name == "Router" {
			return pyConstructor{library: "starlette", head: head, name: name}, true
		}
	case "aiohttp":
		if name == "Application" || name == "RouteTableDef" {
			return pyConstructor{library: "aiohttp", head: head, name: name}, true
		}
	case "typer":
		if name == "Typer" {
			return pyConstructor{library: "typer", head: head, name: name}, true
		}
	}
	return pyConstructor{}, false
}

type pyMountContainer struct {
	name         string
	library      string
	kind         string // app, blueprint, router, external
	needsMount   bool
	external     bool
	line         uint32
	ownPresent   bool
	ownLiteral   string
	ownComputed  string // nonempty when computed
	assignments  int
	constructors int
	resolution   *pyMountResolution
}

type pyMountEdge struct {
	parent         string
	child          string
	line           uint32
	join           string // Flask or Include
	hasPrefix      bool
	prefixLiteral  string
	prefixComputed string
}

type pyMountOpen struct {
	line   uint32
	reason string
}

type pyMountResolution struct {
	prefixes []string
	relative []string
	open     []pyMountOpen
	resolved bool
}

type pyMountState struct {
	containers map[string]*pyMountContainer
	order      []string
	assigns    map[string]int
	edges      map[string][]pyMountEdge // by child
	allEdges   []pyMountEdge
}

func newPyMountState() *pyMountState {
	return &pyMountState{
		containers: map[string]*pyMountContainer{},
		assigns:    map[string]int{},
		edges:      map[string][]pyMountEdge{},
	}
}

func (st *pyMountState) container(name string, line uint32) *pyMountContainer {
	if name == "" {
		return nil
	}
	if c, ok := st.containers[name]; ok {
		return c
	}
	c := &pyMountContainer{name: name, line: line}
	st.containers[name] = c
	st.order = append(st.order, name)
	return c
}

func walkPyNodes(n *sitter.Node, visit func(*sitter.Node)) {
	if n == nil {
		return
	}
	visit(n)
	for _, child := range pyNamed(n) {
		walkPyNodes(child, visit)
	}
}

func (c *pythonContext) readPythonMounts() {
	st := newPyMountState()
	c.mounts = st
	var calls []*sitter.Node
	walkPyNodes(c.root, func(n *sitter.Node) {
		switch n.Type() {
		case "assignment":
			left := pyField(n, "left")
			right := pyField(n, "right")
			if left == nil || left.Type() != "identifier" {
				return
			}
			name := pyText(left, c.source)
			st.assigns[name]++
			existing := st.containers[name]
			con, ok := c.constructorOf(right)
			if !ok {
				return
			}
			box := existing
			if box == nil {
				box = st.container(name, pyLine(n))
			}
			box.library = con.library
			box.constructors++
			box.line = pyLine(n)
			switch {
			case con.library == "flask" && con.name == "Blueprint":
				box.kind = "blueprint"
				box.needsMount = true
				c.mountPrefix(box, right, "url_prefix", 5)
			case con.library == "fastapi" && con.name == "APIRouter":
				box.kind = "router"
				box.needsMount = true
				c.mountPrefix(box, right, "prefix", -1)
			default:
				box.kind = "app"
			}
		case "call":
			calls = append(calls, n)
		}
	})
	// Registration edges are read after the constructors, independent of statement order.
	for _, call := range calls {
		fn := pyField(call, "function")
		if fn == nil || fn.Type() != "attribute" {
			continue
		}
		obj := pyField(fn, "object")
		attr := pyField(fn, "attribute")
		if obj == nil || obj.Type() != "identifier" || attr == nil {
			continue
		}
		method := pyText(attr, c.source)
		if method != "register_blueprint" && method != "include_router" {
			continue
		}
		args := c.args(call)
		var childNode *sitter.Node
		kw := "blueprint"
		prefixkw := "url_prefix"
		join := "Flask"
		if method == "include_router" {
			kw = "router"
			prefixkw = "prefix"
			join = "Include"
		}
		if method == "register_blueprint" {
			childNode = args.positionalAt(0)
			if childNode == nil {
				childNode = args.keyword(kw)
			}
		} else {
			childNode = args.positionalAt(0)
			if childNode == nil {
				childNode = args.keyword(kw)
			}
		}
		if childNode == nil || childNode.Type() != "identifier" {
			c.unresolved(FamilyRoute, pyLine(call), "routes are mounted from a container that is not a local name; listed paths under it are relative")
			continue
		}
		edge := pyMountEdge{
			parent: pyText(obj, c.source),
			child:  pyText(childNode, c.source),
			line:   pyLine(call),
			join:   join,
		}
		if node := args.keyword(prefixkw); node != nil {
			edge.hasPrefix = true
			if s, ok := c.literalString(node); ok {
				edge.prefixLiteral = s
			} else {
				edge.prefixComputed = clipPython(pyText(node, c.source))
			}
		}
		st.allEdges = append(st.allEdges, edge)
		st.edges[edge.child] = append(st.edges[edge.child], edge)
		if _, ok := st.containers[edge.child]; !ok {
			box := st.container(edge.child, edge.line)
			box.kind = "external"
			box.external = true
			box.needsMount = true
			box.assignments = 1
		}
	}
	// A name assigned more than once or constructed more than once does not identify one object.
	for _, key := range st.order {
		box := st.containers[key]
		if st.assigns[key] > 1 {
			box.assignments = st.assigns[key]
		} else {
			box.assignments = 1
		}
		st.resolve(c, key, nil)
	}
	for _, key := range st.order {
		res := st.containers[key].resolution
		if res == nil || !res.resolved {
			continue
		}
		for _, open := range res.open {
			c.unresolved(FamilyRoute, open.line, open.reason)
		}
	}
}

func (c *pythonContext) mountPrefix(box *pyMountContainer, call *sitter.Node, keyword string, positional int) {
	args := c.args(call)
	node := args.keyword(keyword)
	if node == nil && positional >= 0 {
		node = args.positionalAt(positional)
	}
	if node == nil || node.Type() == "none" {
		return
	}
	box.ownPresent = true
	if s, ok := c.literalString(node); ok {
		box.ownLiteral = s
		return
	}
	box.ownComputed = clipPython(pyText(node, c.source))
}

func (st *pyMountState) resolve(c *pythonContext, key string, stack []string) *pyMountResolution {
	box := st.containers[key]
	if box == nil {
		return &pyMountResolution{prefixes: []string{""}, resolved: true}
	}
	if box.resolution != nil && box.resolution.resolved {
		return box.resolution
	}
	for _, s := range stack {
		if s == key || len(stack) >= 16 {
			res := &pyMountResolution{resolved: true}
			res.relative = append(res.relative, box.ownLiteral)
			res.open = append(res.open, pyMountOpen{line: box.line, reason: fmt.Sprintf("the mounts of %s form a cycle or nest too deeply; listed paths under it are relative", box.name)})
			box.resolution = res
			return res
		}
	}
	res := &pyMountResolution{}
	box.resolution = res
	reassigned := box.assignments > 1
	edges := st.edges[key]
	switch {
	case box.external:
		res.relative = append(res.relative, "")
		res.open = append(res.open, pyMountOpen{line: box.line, reason: fmt.Sprintf("%s is not created in this file and may be mounted under a prefix; listed paths under it are relative", box.name)})
	case box.ownComputed != "":
		res.relative = append(res.relative, "")
		res.open = append(res.open, pyMountOpen{line: box.line, reason: fmt.Sprintf("%s has a prefix that is not a literal; listed paths under it are relative", box.name)})
	case reassigned && (box.needsMount || box.ownPresent || box.constructors > 1 || len(edges) > 0):
		res.relative = append(res.relative, box.ownLiteral)
		res.open = append(res.open, pyMountOpen{line: box.line, reason: fmt.Sprintf("%s is assigned more than once; which object is mounted where is not known; listed paths under it are relative", box.name)})
	case len(edges) == 0:
		if box.needsMount {
			res.relative = append(res.relative, box.ownLiteral)
			res.open = append(res.open, pyMountOpen{line: box.line, reason: fmt.Sprintf("%s is not mounted in this file; listed paths under it are relative", box.name)})
		} else {
			res.prefixes = append(res.prefixes, box.ownLiteral)
		}
	default:
		for _, edge := range edges {
			if edge.prefixComputed != "" {
				res.open = append(res.open, pyMountOpen{line: edge.line, reason: fmt.Sprintf("%s is mounted under a prefix that is not a literal; listed paths under it are relative", box.name)})
				continue
			}
			parent := st.containers[edge.parent]
			if parent == nil {
				res.relative = append(res.relative, box.ownLiteral)
				res.open = append(res.open, pyMountOpen{line: edge.line, reason: fmt.Sprintf("%s is mounted on %s, which is not created in this file; listed paths under it are relative", box.name, edge.parent)})
				continue
			}
			parentRes := st.resolve(c, edge.parent, append(stack, key))
			res.open = append(res.open, parentRes.open...)
			branches := make([]struct {
				prefix   string
				relative bool
			}, 0, len(parentRes.prefixes)+len(parentRes.relative))
			for _, p := range parentRes.prefixes {
				branches = append(branches, struct {
					prefix   string
					relative bool
				}{p, false})
			}
			for _, p := range parentRes.relative {
				branches = append(branches, struct {
					prefix   string
					relative bool
				}{p, true})
			}
			for _, branch := range branches {
				joined, why := pyJoinMount(edge, branch.prefix, box)
				if why != "" {
					res.open = append(res.open, pyMountOpen{line: edge.line, reason: fmt.Sprintf("%s is mounted under prefix %s; listed paths under it are relative", box.name, why)})
					continue
				}
				if branch.relative {
					res.relative = append(res.relative, joined)
				} else {
					res.prefixes = append(res.prefixes, joined)
				}
			}
		}
	}
	res.prefixes = uniquePyStrings(res.prefixes)
	res.relative = uniquePyStrings(res.relative)
	res.resolved = true
	return res
}

// pyJoinMount composes one parent branch with a registration edge. The returned reason is
// nonempty when the framework would refuse the prefix or the Blueprint prefix is unreadable.
func pyJoinMount(edge pyMountEdge, parent string, child *pyMountContainer) (string, string) {
	if edge.join == "Flask" {
		bp := child.ownLiteral
		if edge.hasPrefix {
			bp = edge.prefixLiteral
		}
		if child.ownComputed != "" && !edge.hasPrefix {
			return "", "a prefix that is not a literal"
		}
		if parent != "" && bp != "" {
			return strings.TrimRight(parent, "/") + "/" + strings.TrimLeft(bp, "/"), ""
		}
		if parent != "" {
			return parent, ""
		}
		return bp, ""
	}
	at := edge.prefixLiteral
	own := child.ownLiteral
	if child.ownComputed != "" {
		own = ""
	}
	for _, p := range []string{at, own} {
		if p != "" && (!strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/")) {
			return "", fmt.Sprintf("%q, which fastapi refuses", p)
		}
	}
	return parent + at + own, ""
}

func uniquePyStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := append([]string{}, in...)
	sort.Strings(out)
	j := 0
	for _, s := range out {
		if j == 0 || out[j-1] != s {
			out[j] = s
			j++
		}
	}
	return out[:j]
}

// routePlaces returns the composed prefixes for a route declared on a web object. known is false
// when the object is not one the pre-scan follows; the caller then keeps the constructor prefix.
func (c *pythonContext) routePlaces(web pythonVar) (places []string, relative []bool, known bool) {
	if web.name == "" || c.mounts == nil {
		return []string{web.prefix}, nil, false
	}
	box := c.mounts.containers[web.name]
	if box == nil || box.resolution == nil {
		return []string{web.prefix}, nil, false
	}
	res := box.resolution
	for _, p := range res.prefixes {
		places = append(places, p)
		relative = append(relative, false)
	}
	for _, p := range res.relative {
		places = append(places, p)
		relative = append(relative, true)
	}
	return places, relative, true
}

// composeRoutePath mirrors upstream mounts::compose: Flask joins a prefix and a path with one
// slash; FastAPI and the other frameworks concatenate.
func composeRoutePath(library, prefix, path string) string {
	if prefix == "" {
		return path
	}
	if library == "flask" {
		if path == "" {
			return prefix
		}
		return strings.TrimRight(prefix, "/") + "/" + strings.TrimLeft(path, "/")
	}
	return prefix + path
}

// pyRoutePath is one emitted route path and whether it is relative to an unread prefix.
func (c *pythonContext) routeAddWithPlaces(web pythonVar, method, path string, handler string, line uint32) {
	places, relative, known := c.routePlaces(web)
	if !known {
		places = []string{web.prefix}
		relative = make([]bool, len(places))
	}
	if len(places) == 0 {
		// A container whose mount chain could not be composed leaves its site in finish, not
		// a route at a made-up root path.
		return
	}
	for i, prefix := range places {
		full := composeRoutePath(web.web, prefix, path)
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
		var detailPtr *string
		if detail != "" {
			d := detail
			detailPtr = &d
		}
		c.found(FamilyRoute, method+" "+full, line, nil, detailPtr)
	}
}
