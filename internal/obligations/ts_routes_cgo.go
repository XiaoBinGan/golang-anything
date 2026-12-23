//go:build cgo

package obligations

// This file is the bounded TypeScript/JavaScript routes surface chunk. It follows upstream
// src/obligations/ts/routes.rs and the same-file mount reader in mounts.rs for express,
// koa-router/@koa/router, fastify and hono: literal route calls, route objects, Hono on(),
// Koa named routes/redirects, literal router ownership and in-file mounts. Raw Node/Bun/Deno
// HTTP servers are unresolved sites. A route whose prefix comes from outside the file stays
// relative, and a mount/options form this chunk cannot follow leaves a site so the family
// never reads as complete when routes may have been missed.

import (
	"fmt"
	"sort"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
)

const (
	tsRouteNotLiteralPath     = "route path is not a string literal"
	tsRouteRawServer          = "requests are handled by a raw http server; routes cannot be enumerated"
	tsRouteRelative           = "relative to a mount prefix that was not read"
	tsRouteUnknownReceiver    = "receiver of unknown origin"
	tsRouteRegisterUnfollowed = "routes are registered with fastify.register, which this bounded detector does not follow"
)

var tsRouteFrameworkList = []string{"express", "koa-router", "@koa/router", "fastify", "hono"}

var tsRouteCommonVerbs = map[string]string{
	"get": "GET", "post": "POST", "put": "PUT", "patch": "PATCH", "delete": "DELETE",
	"del": "DELETE", "head": "HEAD", "options": "OPTIONS", "all": "ALL",
}

var tsRouteOtherVerbs = map[string]string{
	"opts": "OPTIONS", "acl": "ACL", "bind": "BIND", "checkout": "CHECKOUT",
	"connect": "CONNECT", "copy": "COPY", "link": "LINK", "lock": "LOCK",
	"m-search": "M-SEARCH", "merge": "MERGE", "mkactivity": "MKACTIVITY",
	"mkcalendar": "MKCALENDAR", "mkcol": "MKCOL", "move": "MOVE", "notify": "NOTIFY",
	"pri": "PRI", "propfind": "PROPFIND", "proppatch": "PROPPATCH", "purge": "PURGE",
	"query": "QUERY", "rebind": "REBIND", "report": "REPORT", "search": "SEARCH",
	"source": "SOURCE", "subscribe": "SUBSCRIBE", "trace": "TRACE", "unbind": "UNBIND",
	"unlink": "UNLINK", "unlock": "UNLOCK", "unsubscribe": "UNSUBSCRIBE",
}

var tsRouteNotMethods = map[string]bool{
	"listen": true, "set": true, "engine": true, "render": true,
	"request": true, "inject": true, "fetch": true, "url": true,
}

var tsRouteGlobalClasses = map[string]bool{
	"Map": true, "Set": true, "WeakMap": true, "WeakSet": true, "Array": true,
	"Object": true, "Headers": true, "URLSearchParams": true, "FormData": true,
	"Request": true, "Response": true, "Promise": true, "Date": true, "URL": true,
	"Error": true,
}

var tsRouteHTTPModules = map[string]bool{"http": true, "https": true, "http2": true}

var tsRouteNodeBuiltins = map[string]bool{
	"assert": true, "async_hooks": true, "buffer": true, "child_process": true,
	"cluster": true, "console": true, "constants": true, "crypto": true, "dgram": true,
	"diagnostics_channel": true, "dns": true, "domain": true, "events": true,
	"fs": true, "http": true, "http2": true, "https": true, "inspector": true,
	"module": true, "net": true, "os": true, "path": true, "perf_hooks": true,
	"process": true, "punycode": true, "querystring": true, "readline": true,
	"repl": true, "stream": true, "string_decoder": true, "sys": true, "timers": true,
	"tls": true, "trace_events": true, "tty": true, "url": true, "util": true,
	"v8": true, "vm": true, "wasi": true, "worker_threads": true, "zlib": true,
}

// A small bounded part of upstream packages.rs: the clients and utilities that must not be
// mistaken for a server framework when a route-shaped method is called on them.
var tsRouteKnownInert = map[string]bool{
	"axios": true, "lru-cache": true, "got": true, "node-fetch": true, "cross-fetch": true,
	"ky": true, "superagent": true, "supertest": true, "react": true, "vue": true,
	"lodash": true, "lodash-es": true, "rxjs": true, "chalk": true, "zod": true,
	"joi": true, "uuid": true, "nanoid": true, "date-fns": true, "dayjs": true,
	"moment": true,
}

type tsMountKit uint8

const (
	tsKitExpress tsMountKit = iota + 1
	tsKitKoa
	tsKitFastify
	tsKitHono
)

type tsMountRole uint8

const (
	tsRoleApp tsMountRole = iota + 1
	tsRoleRouter
)

type tsRouteFootKind uint8

const (
	tsFootUnknown tsRouteFootKind = iota
	tsFootExpr
	tsFootNotRouter
)

type tsRouteSpan struct {
	start uint32
	end   uint32
}

type tsRouteFoot struct {
	kind tsRouteFootKind
	key  tsRouteSpan
}

type tsRouteNode struct {
	kit        tsMountKit
	role       tsMountRole
	pkg        string
	ownPrefix  string
	ownUnread  bool
	ownDefined bool
}

type tsRouteMount struct {
	children []tsRouteFoot
	parent   tsRouteFoot
	prefixes []string // nil: the prefix is computed and cannot be read
	join     tsMountKit
	line     uint32
	reason   string
	hasSite  bool
	forced   bool
}

type tsRoutePending struct {
	verb    string
	path    string
	line    uint32
	note    string
	foot    tsRouteFoot
	unknown bool
}

type tsRouteState struct {
	frameworks   []string
	frameworkSet map[string]bool
	nodes        map[tsRouteSpan]tsRouteNode
	vars         map[string][]*sitter.Node
	ambiguous    map[string]bool
	funcs        map[string]bool
	recognised   map[string]bool
	mounts       []tsRouteMount
	routes       []tsRoutePending
}

type tsRouteOriginKind uint8

const (
	tsOriginUnknown tsRouteOriginKind = iota
	tsOriginFramework
	tsOriginOther
	tsOriginExternal
)

type tsRouteOrigin struct {
	kind tsRouteOriginKind
	pkg  string
}

func tsRouteVerb(name string) (verb string, common, ok bool) {
	if v, found := tsRouteCommonVerbs[name]; found {
		return v, true, true
	}
	if v, found := tsRouteOtherVerbs[name]; found {
		return v, false, true
	}
	return "", false, false
}

func tsIsRoutePath(path string) bool {
	return strings.HasPrefix(path, "/") || strings.HasPrefix(path, "*")
}

func tsIsRouteFramework(pkg string) bool {
	for _, known := range tsRouteFrameworkList {
		if known == pkg {
			return true
		}
	}
	return false
}

func tsIsRelativePackage(pkg string) bool {
	return pkg == "" || strings.HasPrefix(pkg, ".") || strings.HasPrefix(pkg, "/") || strings.HasPrefix(pkg, "#")
}

func tsRouteSpanOf(n *sitter.Node) tsRouteSpan {
	return tsRouteSpan{start: n.StartByte(), end: n.EndByte()}
}

func tsRoutePrefixReason(prefix string, known bool) string {
	if known {
		return fmt.Sprintf("routes are mounted under a prefix %q; listed paths under it are relative", prefix)
	}
	return "routes are mounted under a prefix that is not a string literal; listed paths under it are relative"
}

func tsRoutePrefixesReason(prefixes []string) string {
	if len(prefixes) == 1 {
		return tsRoutePrefixReason(prefixes[0], true)
	}
	quoted := make([]string, 0, len(prefixes))
	for _, prefix := range prefixes {
		quoted = append(quoted, fmt.Sprintf("%q", prefix))
	}
	return "routes are mounted under the prefixes " + strings.Join(quoted, ", ") + "; listed paths under them are relative"
}

func newTSRouteState(c *tsContext) *tsRouteState {
	st := &tsRouteState{
		frameworkSet: map[string]bool{},
		nodes:        map[tsRouteSpan]tsRouteNode{},
		vars:         map[string][]*sitter.Node{},
		ambiguous:    map[string]bool{},
		funcs:        map[string]bool{},
		recognised:   map[string]bool{},
	}
	for _, pkg := range tsRouteFrameworkList {
		if c.runtimePkgs[pkg] {
			st.frameworks = append(st.frameworks, pkg)
			st.frameworkSet[pkg] = true
		}
	}
	return st
}

func (st *tsRouteState) hasFramework(name string) bool {
	return st != nil && st.frameworkSet[name]
}

func (st *tsRouteState) hasAnyFramework() bool {
	return st != nil && len(st.frameworks) > 0
}

func (c *tsContext) recogniseTSFrameworks() {
	for _, pkg := range c.routes.frameworks {
		if !c.routes.recognised[pkg] {
			c.routes.recognised[pkg] = true
			c.recognise(FamilyRoute, pkg)
		}
	}
}

// seedTSRoutes prepares the file-level facts routes need before the environment/CLI walk:
// import status, created routing objects, router options, variable values and in-file mounts.
func (c *tsContext) seedTSRoutes(root *sitter.Node) {
	if c.routes == nil {
		c.routes = newTSRouteState(c)
	}
	if len(c.routes.frameworks) > 0 {
		c.out.HasServer = true
	}
	c.collectTSRouteFunctions(root)
	c.collectTSRouteNodes(root)
	c.collectTSRouteVars(root)
	c.collectTSRouteBasePaths(root)
	c.collectTSRouteMounts(root)
}

func (c *tsContext) collectTSRouteFunctions(root *sitter.Node) {
	var visit func(*sitter.Node)
	visit = func(n *sitter.Node) {
		if n == nil {
			return
		}
		switch n.Type() {
		case "function_declaration", "generator_function_declaration":
			if name := tsField(n, "name"); name != nil && name.Type() == "identifier" {
				c.routes.funcs[tsText(name, c.source)] = true
			}
		case "variable_declarator":
			name := tsUnwrap(tsField(n, "name"))
			value := tsUnwrap(tsField(n, "value"))
			if name != nil && name.Type() == "identifier" && value != nil {
				switch value.Type() {
				case "arrow_function", "function_expression":
					c.routes.funcs[tsText(name, c.source)] = true
				}
			}
		}
		for _, child := range tsNamed(n) {
			visit(child)
		}
	}
	visit(root)
}

// tsExpressModule reports whether expr is the express module itself (default/namespace import
// or require("express")), never a router or middleware factory.
func (c *tsContext) tsExpressModule(expr *sitter.Node) bool {
	expr = tsUnwrap(expr)
	if expr == nil {
		return false
	}
	if expr.Type() == "identifier" {
		name := tsText(expr, c.source)
		if c.routes.ambiguous[name] || c.bindCounts[name] > 1 {
			return false
		}
		imp, ok := c.imports[name]
		return ok && imp.packageName == "express" && imp.imported == "" && c.runtimePkgs["express"]
	}
	if expr.Type() == "call_expression" {
		return c.requirePackage(expr) == "express"
	}
	return false
}

func (c *tsContext) tsCreatedByIdent(callee *sitter.Node) (tsMountKit, tsMountRole, string, bool) {
	callee = tsUnwrap(callee)
	if callee == nil || callee.Type() != "identifier" {
		return 0, 0, "", false
	}
	name := tsText(callee, c.source)
	if c.routes.ambiguous[name] || c.bindCounts[name] > 1 {
		return 0, 0, "", false
	}
	imp, ok := c.imports[name]
	if !ok || !c.runtimePkgs[imp.packageName] {
		return 0, 0, "", false
	}
	switch imp.packageName {
	case "express":
		if imp.imported == "" {
			return tsKitExpress, tsRoleApp, "express", true
		}
		if imp.imported == "Router" {
			return tsKitExpress, tsRoleRouter, "express", true
		}
	case "fastify":
		if imp.imported == "" || imp.imported == "fastify" || imp.imported == "default" {
			return tsKitFastify, tsRoleApp, "fastify", true
		}
	case "@koa/router", "koa-router":
		if imp.imported == "" || imp.imported == "Router" || imp.imported == "default" {
			return tsKitKoa, tsRoleRouter, imp.packageName, true
		}
	case "koa":
		if imp.imported == "" {
			return tsKitKoa, tsRoleApp, "koa", true
		}
	case "hono":
		if imp.imported == "Hono" {
			return tsKitHono, tsRoleApp, "hono", true
		}
	}
	return 0, 0, "", false
}

// tsCreatedBy reports the routing object created by callee(...) or new callee(...).
func (c *tsContext) tsCreatedBy(callee *sitter.Node) (tsMountKit, tsMountRole, string, bool) {
	callee = tsUnwrap(callee)
	if callee == nil {
		return 0, 0, "", false
	}
	if callee.Type() == "identifier" {
		return c.tsCreatedByIdent(callee)
	}
	if callee.Type() == "member_expression" && c.memberProp(callee) == "Router" && c.tsExpressModule(tsField(callee, "object")) {
		return tsKitExpress, tsRoleRouter, "express", true
	}
	if callee.Type() == "call_expression" {
		switch c.requirePackage(callee) {
		case "express":
			return tsKitExpress, tsRoleApp, "express", true
		case "fastify":
			return tsKitFastify, tsRoleApp, "fastify", true
		case "@koa/router", "koa-router":
			return tsKitKoa, tsRoleRouter, c.requirePackage(callee), true
		}
	}
	return 0, 0, "", false
}

func (c *tsContext) collectTSRouteNodes(root *sitter.Node) {
	var visit func(*sitter.Node)
	visit = func(n *sitter.Node) {
		if n == nil {
			return
		}
		for _, child := range tsNamed(n) {
			visit(child)
		}
		var callee *sitter.Node
		switch n.Type() {
		case "call_expression":
			callee = tsField(n, "function")
		case "new_expression":
			callee = tsField(n, "constructor")
		default:
			return
		}
		kit, role, pkg, ok := c.tsCreatedBy(callee)
		if !ok {
			return
		}
		args := tsCallArgs(n)
		node := tsRouteNode{kit: kit, role: role, pkg: pkg}
		if role == tsRoleRouter && (kit == tsKitKoa || kit == tsKitExpress) {
			node.ownPrefix, node.ownDefined, node.ownUnread = c.tsRouterOptions(n, kit, args)
		}
		c.routes.nodes[tsRouteSpanOf(n)] = node
	}
	visit(root)
}

// tsRouterOptions reads new Router({ prefix }) / express.Router({...}) options. Koa's literal
// prefix is composed with its routes; every other unread or uncomposed prefix stays a site.
func (c *tsContext) tsRouterOptions(at *sitter.Node, kit tsMountKit, args []*sitter.Node) (prefix string, defined, unread bool) {
	if len(args) == 0 {
		return "", false, false
	}
	line := tsLine(at)
	object := c.tsObject(args[0])
	if object == nil {
		c.unresolved(FamilyRoute, line, "router options are not an object literal, so a path prefix cannot be ruled out")
		return "", false, kit == tsKitKoa
	}
	if value, ok := c.tsObjectGet(object, "prefix"); ok {
		if text, ok := tsStringValue(value, c.source); ok {
			if kit == tsKitKoa {
				return text, true, false
			}
			// Express Router options have no prefix; keep the path relative rather than invent it.
			c.unresolved(FamilyRoute, line, tsRoutePrefixReason(text, true))
			return "", false, false
		}
		c.unresolved(FamilyRoute, line, tsRoutePrefixReason("", false))
		return "", false, kit == tsKitKoa
	}
	if kit == tsKitKoa {
		if value, ok := c.tsObjectGet(object, "base"); ok {
			if text, ok := tsStringValue(value, c.source); ok {
				c.unresolved(FamilyRoute, line, tsRoutePrefixReason(text, true))
			} else {
				c.unresolved(FamilyRoute, line, tsRoutePrefixReason("", false))
			}
			return "", false, false
		}
	}
	if c.tsObjectHasSpread(object) {
		c.unresolved(FamilyRoute, line, "router options are spread from another object, so a path prefix cannot be ruled out")
		return "", false, kit == tsKitKoa
	}
	return "", false, false
}

func (c *tsContext) collectTSRouteVars(root *sitter.Node) {
	var visit func(*sitter.Node)
	visit = func(n *sitter.Node) {
		if n == nil {
			return
		}
		switch n.Type() {
		case "variable_declarator":
			name := tsUnwrap(tsField(n, "name"))
			value := tsField(n, "value")
			if name != nil && name.Type() == "identifier" && value != nil {
				local := tsText(name, c.source)
				c.routes.vars[local] = append(c.routes.vars[local], value)
			}
		case "assignment_expression":
			left := tsUnwrap(tsField(n, "left"))
			op := tsField(n, "operator")
			if left != nil && left.Type() == "identifier" {
				local := tsText(left, c.source)
				if op != nil && tsText(op, c.source) == "=" {
					if right := tsField(n, "right"); right != nil {
						c.routes.vars[local] = append(c.routes.vars[local], right)
					}
				} else {
					c.routes.ambiguous[local] = true
				}
			}
		}
		for _, child := range tsNamed(n) {
			visit(child)
		}
	}
	visit(root)
}

func (c *tsContext) tsUnambiguousValue(name string) (*sitter.Node, bool) {
	values := c.routes.vars[name]
	if len(values) != 1 || c.routes.ambiguous[name] || c.bindCounts[name] > 1 {
		return nil, false
	}
	return values[0], true
}

// collectTSRouteBasePaths creates the routing object returned by Hono's basePath(). It shares
// the parent application's mounts and carries its own literal prefix when there is one.
func (c *tsContext) collectTSRouteBasePaths(root *sitter.Node) {
	if !c.routes.hasFramework("hono") {
		return
	}
	var visit func(*sitter.Node)
	visit = func(n *sitter.Node) {
		if n == nil {
			return
		}
		for _, child := range tsNamed(n) {
			visit(child)
		}
		if n.Type() != "call_expression" {
			return
		}
		callee := tsUnwrap(tsField(n, "function"))
		if callee == nil || callee.Type() != "member_expression" || c.memberProp(callee) != "basePath" {
			return
		}
		key := tsRouteSpanOf(n)
		if _, exists := c.routes.nodes[key]; exists {
			return
		}
		receiver := tsField(callee, "object")
		if c.tsRouteOrigin(receiver, 0).kind != tsOriginFramework {
			return
		}
		args := tsCallArgs(n)
		prefix, known := "", false
		if len(args) > 0 {
			prefix, known = tsStringValue(args[0], c.source)
		}
		node := tsRouteNode{kit: tsKitHono, role: tsRoleRouter, pkg: "hono", ownDefined: true}
		if known {
			node.ownPrefix = prefix
		} else {
			node.ownUnread = true
		}
		c.routes.nodes[key] = node
		c.routes.mounts = append(c.routes.mounts, tsRouteMount{
			children: []tsRouteFoot{{kind: tsFootExpr, key: key}},
			parent:   c.tsFoot(receiver, 0),
			prefixes: []string{""},
			join:     tsKitHono,
			line:     tsLine(n),
			reason:   tsRoutePrefixReason(prefix, known),
			hasSite:  true,
			forced:   !known,
		})
	}
	visit(root)
}

func (c *tsContext) collectTSRouteMounts(root *sitter.Node) {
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
				args := tsCallArgs(n)
				origin := c.tsRouteOrigin(receiver, 0)
				switch method {
				case "use":
					c.tsCollectUseMount(n, receiver, args, origin)
				case "route":
					if len(args) >= 2 && c.routes.hasFramework("hono") && origin.kind == tsOriginFramework {
						prefix, known := tsStringValue(args[0], c.source)
						c.tsAddRouteMount(receiver, []tsRouteFoot{c.tsMountChild(args[1])}, prefix, known, tsKitHono, true, tsLine(n))
					}
				case "register":
					if c.routes.hasFramework("fastify") && origin.kind == tsOriginFramework {
						c.tsRegisterSite(args, tsLine(n))
					}
				case "prefix":
					if (c.routes.hasFramework("@koa/router") || c.routes.hasFramework("koa-router")) && origin.kind == tsOriginFramework {
						prefix, known := "", false
						if len(args) > 0 {
							prefix, known = tsStringValue(args[0], c.source)
						}
						// The prefix is not composed in this bounded chunk: keep routes on this
						// router relative instead of listing them as absolute.
						if key, ok := c.tsMountNode(c.tsFoot(receiver, 0)); ok {
							node := c.routes.nodes[key]
							node.ownUnread = true
							c.routes.nodes[key] = node
						}
						c.unresolved(FamilyRoute, tsLine(n), tsRoutePrefixReason(prefix, known))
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

type tsMountPrefixKind uint8

const (
	tsMountNoPrefix tsMountPrefixKind = iota
	tsMountLiteralPrefixes
	tsMountComputedPrefix
)

type tsMountPrefix struct {
	kind     tsMountPrefixKind
	prefixes []string
}

func (c *tsContext) tsCollectUseMount(call, receiver *sitter.Node, args []*sitter.Node, origin tsRouteOrigin) {
	if len(args) == 0 {
		return
	}
	parent := c.tsFoot(receiver, 0)
	loose := origin.kind == tsOriginUnknown || origin.kind == tsOriginFramework
	knownParent := parent.kind == tsFootExpr
	if !knownParent {
		if !loose {
			return
		}
		if !c.routes.hasAnyFramework() && c.tsRelativeReceiver(receiver) {
			return
		}
	}
	prefix := tsMountPrefix{kind: tsMountNoPrefix}
	if len(args) >= 2 {
		prefix = c.tsMountPrefixOf(args[0], loose, 0)
	}
	start := 0
	if prefix.kind != tsMountNoPrefix {
		start = 1
	}
	children := make([]tsRouteFoot, 0, len(args)-start)
	for _, arg := range args[start:] {
		children = append(children, c.tsMountChild(arg))
	}
	mount := tsRouteMount{
		children: children,
		parent:   parent,
		prefixes: []string{""},
		line:     tsLine(call),
	}
	switch prefix.kind {
	case tsMountLiteralPrefixes:
		mount.prefixes = prefix.prefixes
		mount.reason = tsRoutePrefixesReason(prefix.prefixes)
		mount.hasSite = true
	case tsMountComputedPrefix:
		mount.prefixes = nil
		mount.reason = tsRoutePrefixReason("", false)
		mount.hasSite = true
	}
	c.routes.mounts = append(c.routes.mounts, mount)
}

func (c *tsContext) tsAddRouteMount(receiver *sitter.Node, children []tsRouteFoot, prefix string, known bool, join tsMountKit, alwaysSite bool, line uint32) {
	mount := tsRouteMount{
		children: children,
		parent:   c.tsFoot(receiver, 0),
		prefixes: []string{""},
		join:     join,
		line:     line,
	}
	if !known {
		mount.prefixes = nil
		mount.reason = tsRoutePrefixReason("", false)
		mount.hasSite = true
		mount.forced = true
	} else {
		mount.prefixes = []string{prefix}
		if alwaysSite {
			mount.reason = tsRoutePrefixReason(prefix, true)
			mount.hasSite = true
		}
	}
	c.routes.mounts = append(c.routes.mounts, mount)
}

func (c *tsContext) tsMountPrefixOf(expr *sitter.Node, loose bool, depth int) tsMountPrefix {
	if depth > 64 {
		return tsMountPrefix{kind: tsMountComputedPrefix}
	}
	expr = tsUnwrap(expr)
	if expr == nil {
		return tsMountPrefix{kind: tsMountNoPrefix}
	}
	if text, ok := tsStringValue(expr, c.source); ok {
		if strings.HasPrefix(text, "/") && text != "/" {
			return tsMountPrefix{kind: tsMountLiteralPrefixes, prefixes: []string{text}}
		}
		return tsMountPrefix{kind: tsMountNoPrefix}
	}
	switch expr.Type() {
	case "template_string", "regex":
		return tsMountPrefix{kind: tsMountComputedPrefix}
	case "binary_expression":
		left := tsField(expr, "left")
		op := tsField(expr, "operator")
		if left != nil && ((op != nil && tsText(op, c.source) == "+") || func() bool {
			text, ok := tsStringValue(left, c.source)
			return ok && tsIsRoutePath(text)
		}()) {
			return tsMountPrefix{kind: tsMountComputedPrefix}
		}
		return tsMountPrefix{kind: tsMountNoPrefix}
	case "array":
		var prefixes []string
		computed := false
		for _, element := range tsSkipComments(tsNamed(expr)) {
			if element.Type() == "spread_element" {
				computed = true
				continue
			}
			item := c.tsMountPrefixOf(element, loose, depth+1)
			switch item.kind {
			case tsMountLiteralPrefixes:
				prefixes = append(prefixes, item.prefixes...)
			case tsMountComputedPrefix:
				computed = true
			}
		}
		if computed {
			return tsMountPrefix{kind: tsMountComputedPrefix}
		}
		if len(prefixes) == 0 {
			return tsMountPrefix{kind: tsMountNoPrefix}
		}
		return tsMountPrefix{kind: tsMountLiteralPrefixes, prefixes: prefixes}
	case "identifier":
		name := tsText(expr, c.source)
		if value, ok := c.tsUnambiguousValue(name); ok {
			return c.tsMountPrefixOf(value, loose, depth+1)
		}
		if c.routes.funcs[name] && !c.routes.ambiguous[name] && c.bindCounts[name] <= 1 {
			return tsMountPrefix{kind: tsMountNoPrefix}
		}
		if loose {
			origin := c.tsRouteOrigin(expr, depth+1)
			if tsRouteMiddlewareOrigin(origin) {
				return tsMountPrefix{kind: tsMountNoPrefix}
			}
			return tsMountPrefix{kind: tsMountComputedPrefix}
		}
		if imp, ok := c.imports[name]; ok && tsIsRelativePackage(imp.packageName) {
			return tsMountPrefix{kind: tsMountComputedPrefix}
		}
		return tsMountPrefix{kind: tsMountNoPrefix}
	case "arrow_function", "function_expression", "class", "object", "number", "true", "false", "null":
		return tsMountPrefix{kind: tsMountNoPrefix}
	}
	if !loose {
		return tsMountPrefix{kind: tsMountNoPrefix}
	}
	originExpr := expr
	if expr.Type() == "member_expression" {
		if object := tsField(expr, "object"); object != nil {
			originExpr = object
		}
	}
	if tsRouteMiddlewareOrigin(c.tsRouteOrigin(originExpr, depth+1)) {
		return tsMountPrefix{kind: tsMountNoPrefix}
	}
	return tsMountPrefix{kind: tsMountComputedPrefix}
}

func tsRouteMiddlewareOrigin(origin tsRouteOrigin) bool {
	switch origin.kind {
	case tsOriginFramework, tsOriginOther:
		return true
	case tsOriginExternal:
		return !tsRouteNodeBuiltins[origin.pkg] && !tsIsEnvLibrary(origin.pkg)
	}
	return false
}

func (c *tsContext) tsMountChild(expr *sitter.Node) tsRouteFoot {
	expr = tsUnwrap(expr)
	if expr == nil {
		return tsRouteFoot{kind: tsFootUnknown}
	}
	switch expr.Type() {
	case "arrow_function", "function_expression", "class":
		return tsRouteFoot{kind: tsFootNotRouter}
	case "array":
		return tsRouteFoot{kind: tsFootUnknown}
	case "identifier":
		name := tsText(expr, c.source)
		if c.routes.funcs[name] && !c.routes.ambiguous[name] && c.bindCounts[name] <= 1 {
			return tsRouteFoot{kind: tsFootNotRouter}
		}
	case "call_expression":
		callee := tsUnwrap(tsField(expr, "function"))
		if callee != nil && callee.Type() == "member_expression" {
			method := c.memberProp(callee)
			if method != "Router" && c.tsExpressModule(tsField(callee, "object")) {
				return tsRouteFoot{kind: tsFootNotRouter}
			}
		}
	}
	origin := c.tsRouteOrigin(expr, 0)
	if origin.kind == tsOriginExternal || origin.kind == tsOriginOther {
		return tsRouteFoot{kind: tsFootNotRouter}
	}
	return c.tsFoot(expr, 0)
}

func (c *tsContext) tsRegisterSite(args []*sitter.Node, line uint32) {
	reason := tsRouteRegisterUnfollowed
	if len(args) >= 2 {
		object := c.tsObject(args[1])
		if object == nil {
			reason = "plugin options are not an object literal, so a path prefix cannot be ruled out"
		} else if prefix, ok := c.tsObjectGet(object, "prefix"); ok {
			text, known := tsStringValue(prefix, c.source)
			reason = tsRoutePrefixReason(text, known)
		} else if routes, ok := c.tsObjectGet(object, "routes"); ok {
			if nested := c.tsObject(routes); nested != nil {
				if prefix, ok := c.tsObjectGet(nested, "prefix"); ok {
					text, known := tsStringValue(prefix, c.source)
					reason = tsRoutePrefixReason(text, known)
				}
			} else {
				reason = "plugin options are not all literal, so a path prefix cannot be ruled out"
			}
		} else if c.tsObjectHasSpread(object) {
			reason = "plugin options are not all literal, so a path prefix cannot be ruled out"
		}
	}
	c.unresolved(FamilyRoute, line, reason)
}

func (c *tsContext) tsRelativeReceiver(expr *sitter.Node) bool {
	name := tsRouteRootIdent(expr, c.source)
	if name == "" {
		return false
	}
	imp, ok := c.imports[name]
	return ok && tsIsRelativePackage(imp.packageName)
}

func tsRouteRootIdent(expr *sitter.Node, source []byte) string {
	for depth := 0; depth < 64 && expr != nil; depth++ {
		expr = tsUnwrap(expr)
		if expr == nil {
			return ""
		}
		switch expr.Type() {
		case "identifier":
			return tsText(expr, source)
		case "member_expression":
			expr = tsField(expr, "object")
		case "call_expression":
			callee := tsUnwrap(tsField(expr, "function"))
			if callee != nil && callee.Type() == "member_expression" {
				expr = tsField(callee, "object")
			} else {
				expr = callee
			}
		case "new_expression":
			expr = tsField(expr, "constructor")
		case "await_expression":
			children := tsSkipComments(tsNamed(expr))
			if len(children) == 0 {
				return ""
			}
			expr = children[0]
		default:
			return ""
		}
	}
	return ""
}

// tsPackageOrigin follows upstream package_origin for the packages routes care about.
func (c *tsContext) tsPackageOrigin(pkg string) tsRouteOrigin {
	if tsIsRouteFramework(pkg) {
		return tsRouteOrigin{kind: tsOriginFramework, pkg: pkg}
	}
	if tsIsRelativePackage(pkg) {
		return tsRouteOrigin{kind: tsOriginUnknown, pkg: pkg}
	}
	if tsRouteKnownInert[pkg] {
		return tsRouteOrigin{kind: tsOriginOther, pkg: pkg}
	}
	return tsRouteOrigin{kind: tsOriginExternal, pkg: pkg}
}

func (c *tsContext) tsRouteNameOrigin(name string, depth int) tsRouteOrigin {
	if depth > 64 {
		return tsRouteOrigin{kind: tsOriginUnknown}
	}
	if len(c.routes.vars[name]) > 0 || c.routes.ambiguous[name] {
		if value, ok := c.tsUnambiguousValue(name); ok {
			return c.tsRouteOrigin(value, depth+1)
		}
		return tsRouteOrigin{kind: tsOriginUnknown}
	}
	if c.bindCounts[name] > 1 {
		return tsRouteOrigin{kind: tsOriginUnknown}
	}
	if imp, ok := c.imports[name]; ok && c.runtimePkgs[imp.packageName] {
		return c.tsPackageOrigin(imp.packageName)
	}
	if tsRouteGlobalClasses[name] {
		return tsRouteOrigin{kind: tsOriginOther}
	}
	return tsRouteOrigin{kind: tsOriginUnknown}
}

func (c *tsContext) tsRouteCalleeOrigin(callee *sitter.Node, depth int) tsRouteOrigin {
	if depth > 64 {
		return tsRouteOrigin{kind: tsOriginUnknown}
	}
	callee = tsUnwrap(callee)
	if callee == nil {
		return tsRouteOrigin{kind: tsOriginUnknown}
	}
	if callee.Type() == "identifier" {
		name := tsText(callee, c.source)
		origin := c.tsRouteNameOrigin(name, depth+1)
		if origin.kind == tsOriginUnknown && tsRouteGlobalClasses[name] {
			return tsRouteOrigin{kind: tsOriginOther}
		}
		return origin
	}
	if callee.Type() == "member_expression" {
		return c.tsRouteOrigin(tsField(callee, "object"), depth+1)
	}
	return c.tsRouteOrigin(callee, depth+1)
}

func (c *tsContext) tsRouteOrigin(expr *sitter.Node, depth int) tsRouteOrigin {
	if depth > 64 {
		return tsRouteOrigin{kind: tsOriginUnknown}
	}
	expr = tsUnwrap(expr)
	if expr == nil {
		return tsRouteOrigin{kind: tsOriginUnknown}
	}
	if expr.Type() == "identifier" {
		return c.tsRouteNameOrigin(tsText(expr, c.source), depth+1)
	}
	if key := tsRouteSpanOf(expr); (expr.Type() == "call_expression" || expr.Type() == "new_expression") && c.routes != nil {
		if node, ok := c.routes.nodes[key]; ok {
			return c.tsPackageOrigin(node.pkg)
		}
	}
	switch expr.Type() {
	case "new_expression":
		return c.tsRouteCalleeOrigin(tsField(expr, "constructor"), depth+1)
	case "string", "number", "true", "false", "null", "template_string", "regex", "array",
		"object", "arrow_function", "function_expression", "class":
		return tsRouteOrigin{kind: tsOriginOther}
	case "call_expression":
		if pkg := c.requirePackage(expr); pkg != "" {
			return c.tsPackageOrigin(pkg)
		}
		callee := tsUnwrap(tsField(expr, "function"))
		if callee != nil && callee.Type() == "member_expression" {
			if receiver := tsField(callee, "object"); receiver != nil {
				return c.tsRouteOrigin(receiver, depth+1)
			}
		}
		return c.tsRouteCalleeOrigin(callee, depth+1)
	case "member_expression":
		return c.tsRouteOrigin(tsField(expr, "object"), depth+1)
	case "await_expression":
		children := tsSkipComments(tsNamed(expr))
		if len(children) > 0 {
			return c.tsRouteOrigin(children[0], depth+1)
		}
	}
	return tsRouteOrigin{kind: tsOriginUnknown}
}

func (st *tsRouteState) nodeAt(foot tsRouteFoot, depth int) (tsRouteSpan, bool) {
	if depth > 64 || foot.kind != tsFootExpr {
		return tsRouteSpan{}, false
	}
	_, ok := st.nodes[foot.key]
	return foot.key, ok
}

func (c *tsContext) tsFoot(expr *sitter.Node, depth int) tsRouteFoot {
	if depth > 64 {
		return tsRouteFoot{kind: tsFootUnknown}
	}
	expr = tsUnwrap(expr)
	if expr == nil {
		return tsRouteFoot{kind: tsFootUnknown}
	}
	switch expr.Type() {
	case "identifier":
		if value, ok := c.tsUnambiguousValue(tsText(expr, c.source)); ok {
			return c.tsFoot(value, depth+1)
		}
	case "new_expression":
		key := tsRouteSpanOf(expr)
		if _, ok := c.routes.nodes[key]; ok {
			return tsRouteFoot{kind: tsFootExpr, key: key}
		}
	case "call_expression":
		key := tsRouteSpanOf(expr)
		if _, ok := c.routes.nodes[key]; ok {
			return tsRouteFoot{kind: tsFootExpr, key: key}
		}
		if method, ok := c.tsRouteCallMethod(expr); ok && (tsRouteChainable(method) || func() bool { _, _, ok := tsRouteVerb(method); return ok }()) {
			if receiver := c.tsRouteCallReceiver(expr); receiver != nil {
				return c.tsFoot(receiver, depth+1)
			}
		}
	}
	return tsRouteFoot{kind: tsFootUnknown}
}

func (c *tsContext) tsRouteCallMethod(call *sitter.Node) (string, bool) {
	callee := tsUnwrap(tsField(call, "function"))
	if callee == nil || callee.Type() != "member_expression" {
		return "", false
	}
	return c.memberProp(callee), true
}

func (c *tsContext) tsRouteCallReceiver(call *sitter.Node) *sitter.Node {
	callee := tsUnwrap(tsField(call, "function"))
	if callee == nil || callee.Type() != "member_expression" {
		return nil
	}
	return tsField(callee, "object")
}

func tsRouteChainable(method string) bool {
	switch method {
	case "route", "use", "register", "on", "routes", "middleware", "prefix":
		return true
	}
	_, _, ok := tsRouteVerb(method)
	return ok
}

// tsRouteCall inspects one call during the main walk. Mounts are read in a prepass so statement
// order does not matter; this pass reads route declarations and fail-closed sites.
func (c *tsContext) tsRouteCall(call *sitter.Node) {
	if c.routes == nil {
		return
	}
	if !c.routes.hasAnyFramework() && c.tsIsRawServer(call) {
		c.out.HasServer = true
		c.unresolved(FamilyRoute, tsLine(call), tsRouteRawServer)
		return
	}
	callee := tsUnwrap(tsField(call, "function"))
	if callee == nil {
		return
	}
	if c.tsIsExpressStatic(call) {
		dir, known := "", false
		if args := tsCallArgs(call); len(args) > 0 {
			dir, known = tsStringValue(args[0], c.source)
		}
		if known {
			c.unresolved(FamilyRoute, tsLine(call), fmt.Sprintf("files under %q are served by express.static; their paths cannot be enumerated", dir))
		} else {
			c.unresolved(FamilyRoute, tsLine(call), "files are served by express.static from a directory that is not a string literal; their paths cannot be enumerated")
		}
		return
	}
	if callee.Type() == "subscript_expression" {
		c.tsComputedRouteMethod(call, callee)
		return
	}
	if callee.Type() != "member_expression" {
		return
	}
	method := c.memberProp(callee)
	receiver := tsField(callee, "object")
	args := tsCallArgs(call)
	origin := c.tsRouteOrigin(receiver, 0)

	switch method {
	case "call", "apply", "bind":
		c.tsIndirectRouteCall(call, receiver, method)
		return
	case "use", "register", "prefix":
		return
	case "static":
		return
	case "route":
		c.tsRouteRegistration(call, receiver, args, origin)
		return
	case "on":
		if c.routes.hasFramework("hono") && origin.kind == tsOriginFramework {
			c.tsHonoOn(call, args)
		}
		return
	case "basePath":
		if c.routes.hasFramework("hono") && origin.kind == tsOriginFramework {
			return
		}
		if c.routes.hasAnyFramework() && len(args) > 0 {
			prefix, known := tsStringValue(args[0], c.source)
			c.unresolved(FamilyRoute, tsLine(call), tsRoutePrefixReason(prefix, known))
		}
		return
	case "mount":
		if c.routes.hasFramework("hono") && origin.kind == tsOriginFramework && len(args) >= 2 {
			path, known := tsStringValue(args[0], c.source)
			if known {
				c.unresolved(FamilyRoute, tsLine(call), fmt.Sprintf("requests under %q are handled by a mounted application, whose routes cannot be enumerated", path))
			} else {
				c.unresolved(FamilyRoute, tsLine(call), "requests under a path that is not a string literal are handled by a mounted application, whose routes cannot be enumerated")
			}
		}
		return
	case "redirect":
		if c.routes.hasFramework("@koa/router") || c.routes.hasFramework("koa-router") {
			c.tsKoaRedirect(call, receiver, args, origin)
		}
		return
	}
	if verb, common, ok := tsRouteVerb(method); ok {
		c.tsVerbCall(call, receiver, method, verb, common)
		return
	}
	if origin.kind == tsOriginFramework && !tsRouteNotMethods[method] && len(args) >= 2 && !c.tsOnlyObjectsAfterPath(call) {
		if path, ok := tsStringValue(args[0], c.source); ok && tsIsRoutePath(path) {
			c.unresolved(FamilyRoute, tsLine(call), fmt.Sprintf("route-shaped call to .%s() on a server framework object, a method the detector does not read", method))
		}
	}
}

func (c *tsContext) tsComputedRouteMethod(call, callee *sitter.Node) {
	receiver := tsField(callee, "object")
	args := tsCallArgs(call)
	if receiver == nil || len(args) < 2 || c.tsOnlyObjectsAfterPath(call) {
		return
	}
	origin := c.tsRouteOrigin(receiver, 0)
	if origin.kind == tsOriginOther {
		return
	}
	path, literal := tsStringValue(args[0], c.source)
	shaped := literal && tsIsRoutePath(path)
	if !literal {
		shaped = c.routes.hasAnyFramework() || origin.kind == tsOriginFramework
	}
	if shaped {
		c.unresolved(FamilyRoute, tsLine(call), "route method is computed")
	}
}

func (c *tsContext) tsIndirectRouteCall(call, receiver *sitter.Node, kind string) {
	receiver = tsUnwrap(receiver)
	if receiver == nil || receiver.Type() != "member_expression" {
		return
	}
	name := c.memberProp(receiver)
	_, _, verb := tsRouteVerb(name)
	if !verb && name != "use" && name != "route" && name != "register" {
		return
	}
	object := tsField(receiver, "object")
	origin := c.tsRouteOrigin(object, 0)
	framework := origin.kind == tsOriginFramework || (origin.kind == tsOriginUnknown && c.routes.hasAnyFramework())
	if framework {
		c.unresolved(FamilyRoute, tsLine(call), "a routing method is called through .call, .apply or .bind, so what it declares cannot be read")
	}
}

func (c *tsContext) tsIsExpressStatic(call *sitter.Node) bool {
	callee := tsUnwrap(tsField(call, "function"))
	if callee == nil {
		return false
	}
	if callee.Type() == "identifier" {
		name := tsText(callee, c.source)
		if c.routes.ambiguous[name] || c.bindCounts[name] > 1 {
			return false
		}
		imp, ok := c.imports[name]
		return ok && imp.packageName == "express" && imp.imported == "static" && c.runtimePkgs["express"]
	}
	if callee.Type() == "member_expression" && c.memberProp(callee) == "static" {
		return c.tsExpressModule(tsField(callee, "object"))
	}
	return false
}

func (c *tsContext) tsIsHTTPModule(expr *sitter.Node) bool {
	expr = tsUnwrap(expr)
	if expr == nil {
		return false
	}
	if expr.Type() == "identifier" {
		name := tsText(expr, c.source)
		if c.routes.ambiguous[name] || c.bindCounts[name] > 1 {
			return false
		}
		imp, ok := c.imports[name]
		return ok && tsRouteHTTPModules[imp.packageName] && imp.imported == "" && c.runtimePkgs[imp.packageName]
	}
	if expr.Type() == "call_expression" {
		return tsRouteHTTPModules[c.requirePackage(expr)]
	}
	return false
}

func (c *tsContext) tsIsRawServer(call *sitter.Node) bool {
	callee := tsUnwrap(tsField(call, "function"))
	if callee == nil {
		return false
	}
	if callee.Type() == "member_expression" {
		method := c.memberProp(callee)
		receiver := tsField(callee, "object")
		switch method {
		case "createServer", "createSecureServer":
			return c.tsIsHTTPModule(receiver)
		case "serve":
			if receiver != nil && receiver.Type() == "identifier" {
				name := tsText(receiver, c.source)
				return (name == "Bun" || name == "Deno") && c.bindCounts[name] == 0
			}
		}
		return false
	}
	if callee.Type() == "identifier" {
		name := tsText(callee, c.source)
		if c.routes.ambiguous[name] || c.bindCounts[name] > 1 {
			return false
		}
		imp, ok := c.imports[name]
		return ok && tsRouteHTTPModules[imp.packageName] && c.runtimePkgs[imp.packageName] &&
			(imp.imported == "createServer" || imp.imported == "createSecureServer")
	}
	return false
}

func (c *tsContext) tsRouteRegistration(call, receiver *sitter.Node, args []*sitter.Node, origin tsRouteOrigin) {
	if len(args) >= 2 {
		return // Hono app.route("/prefix", sub) is an in-file mount, read in the prepass.
	}
	if len(args) != 1 {
		return
	}
	first := tsUnwrap(args[0])
	if first == nil {
		return
	}
	if origin.kind != tsOriginFramework {
		return
	}
	switch first.Type() {
	case "object":
		c.tsRouteObject(call, first)
	case "array":
		for _, element := range tsSkipComments(tsNamed(first)) {
			object := tsUnwrap(element)
			if object == nil || object.Type() != "object" {
				c.unresolved(FamilyRoute, tsLine(call), "route definition is not an object literal")
				continue
			}
			c.tsRouteObject(call, object)
		}
	case "string", "template_string":
		// app.route("/x") opens a chain; the chain verbs are read at the verb calls.
	default:
		if c.routes.hasFramework("fastify") {
			c.unresolved(FamilyRoute, tsLine(call), "route definition is not an object literal")
		}
	}
}

func (c *tsContext) tsRouteObject(call, object *sitter.Node) {
	methodsNode, hasMethods := c.tsObjectGet(object, "method")
	pathNode, hasPath := c.tsObjectGet(object, "url")
	if !hasPath {
		pathNode, hasPath = c.tsObjectGet(object, "path")
	}
	methods, methodsOK := c.tsTexts(methodsNode)
	path, pathOK := tsStringValue(pathNode, c.source)
	if !hasMethods || !hasPath || !methodsOK || !pathOK || len(methods) == 0 {
		c.unresolved(FamilyRoute, tsLine(call), "route method or path is not a string literal")
		return
	}
	note := ""
	if handler, ok := c.tsObjectGet(object, "handler"); ok {
		note = c.tsRouteHandlerName(handler)
	}
	for _, method := range methods {
		verb := strings.ToUpper(method)
		if method == "*" {
			verb = "ALL"
		}
		c.tsFoundRoute(verb, path, tsLine(call), note, c.tsFoot(tsField(tsUnwrap(tsField(call, "function")), "object"), 0), false)
	}
}

func (c *tsContext) tsHonoOn(call *sitter.Node, args []*sitter.Node) {
	if len(args) < 3 {
		return
	}
	methods, methodsOK := c.tsTexts(args[0])
	path, pathOK := tsStringValue(args[1], c.source)
	if !methodsOK || !pathOK || len(methods) == 0 {
		c.unresolved(FamilyRoute, tsLine(call), "route method or path is not a string literal")
		return
	}
	if !tsIsRoutePath(path) {
		return
	}
	note := c.tsRouteHandlerName(call)
	foot := c.tsFoot(c.tsRouteCallReceiver(call), 0)
	for _, method := range methods {
		c.tsFoundRoute(strings.ToUpper(method), path, tsLine(call), note, foot, false)
	}
}

func (c *tsContext) tsKoaRedirect(call, receiver *sitter.Node, args []*sitter.Node, origin tsRouteOrigin) {
	secondText, secondLiteral := "", false
	if len(args) >= 2 {
		secondText, secondLiteral = tsStringValue(args[1], c.source)
	}
	if origin.kind != tsOriginFramework && !(secondLiteral && len(args) >= 2) {
		return
	}
	if len(args) == 0 {
		c.unresolved(FamilyRoute, tsLine(call), tsRouteNotLiteralPath)
		return
	}
	sourcePath, ok := tsStringValue(args[0], c.source)
	if !ok {
		c.unresolved(FamilyRoute, tsLine(call), tsRouteNotLiteralPath)
		return
	}
	if !tsIsRoutePath(sourcePath) {
		c.unresolved(FamilyRoute, tsLine(call), "redirect source is a route name, so its path cannot be listed")
		return
	}
	note := ""
	if secondLiteral {
		note = "redirect to " + secondText
	}
	c.tsFoundRoute("ALL", sourcePath, tsLine(call), note, c.tsFoot(receiver, 0), false)
}

func (c *tsContext) tsRouteHandlerName(expr *sitter.Node) string {
	expr = tsUnwrap(expr)
	if expr == nil {
		return ""
	}
	switch expr.Type() {
	case "identifier":
		return tsText(expr, c.source)
	case "member_expression":
		return c.memberProp(expr)
	}
	return ""
}

func (c *tsContext) tsVerbHandlerName(call *sitter.Node) string {
	args := tsCallArgs(call)
	if len(args) == 0 {
		return ""
	}
	return c.tsRouteHandlerName(args[len(args)-1])
}

type tsRouteReceiverKind uint8

const (
	tsReceiverRoute tsRouteReceiverKind = iota
	tsReceiverNotRoute
	tsReceiverSite
)

func (c *tsContext) tsOnlyObjectsAfterPath(call *sitter.Node) bool {
	args := tsCallArgs(call)
	for _, arg := range args[1:] {
		object := c.tsObject(arg)
		if object == nil {
			return false
		}
		if _, ok := c.tsObjectGet(object, "handler"); ok {
			return false
		}
	}
	return true
}

func (c *tsContext) tsLiteralValue(expr *sitter.Node, depth int) bool {
	if depth > 64 {
		return false
	}
	expr = tsUnwrap(expr)
	if expr == nil {
		return false
	}
	switch expr.Type() {
	case "string", "number", "true", "false", "null", "template_string":
		return true
	case "array":
		for _, element := range tsSkipComments(tsNamed(expr)) {
			if element.Type() == "spread_element" || !c.tsLiteralValue(element, depth+1) {
				return false
			}
		}
		return true
	case "object":
		_, hasHandler := c.tsObjectGet(expr, "handler")
		return !hasHandler
	}
	return false
}

func (c *tsContext) tsOnlyLiteralsAfterPath(call *sitter.Node) bool {
	args := tsCallArgs(call)
	for _, arg := range args[1:] {
		if !c.tsLiteralValue(arg, 0) {
			return false
		}
	}
	return true
}

func (c *tsContext) tsMayBeHandler(call *sitter.Node) bool {
	args := tsCallArgs(call)
	if len(args) <= 1 {
		return false
	}
	last := args[len(args)-1]
	if last.Type() == "spread_element" {
		return true
	}
	last = tsUnwrap(last)
	if last == nil {
		return true
	}
	switch last.Type() {
	case "string", "number", "true", "false", "null", "template_string", "regex":
		return false
	case "object":
		_, hasHandler := c.tsObjectGet(last, "handler")
		return hasHandler
	}
	return true
}

func (c *tsContext) tsHandlerShaped(call *sitter.Node) bool {
	args := tsCallArgs(call)
	if len(args) <= 1 {
		return false
	}
	last := tsUnwrap(args[len(args)-1])
	if last == nil {
		return false
	}
	switch last.Type() {
	case "arrow_function", "function_expression", "member_expression", "call_expression":
		return true
	}
	return false
}

func (c *tsContext) tsExternalImport() string {
	names := make([]string, 0, len(c.runtimePkgs))
	for pkg := range c.runtimePkgs {
		if !tsIsRelativePackage(pkg) && !tsRouteNodeBuiltins[pkg] {
			names = append(names, pkg)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

func (c *tsContext) tsRouteReceiver(call, receiver *sitter.Node) (kind tsRouteReceiverKind, reason string, external, unknown bool) {
	origin := c.tsRouteOrigin(receiver, 0)
	switch origin.kind {
	case tsOriginFramework:
		return tsReceiverRoute, "", false, false
	case tsOriginOther:
		return tsReceiverNotRoute, "", false, false
	case tsOriginExternal:
		return tsReceiverSite, fmt.Sprintf("route-shaped call on an object from %s, which is not a known server framework", origin.pkg), true, false
	}
	if c.tsOnlyObjectsAfterPath(call) || c.tsOnlyLiteralsAfterPath(call) {
		return tsReceiverNotRoute, "", false, false
	}
	if c.routes.hasAnyFramework() {
		return tsReceiverRoute, "", false, true
	}
	fromProject := c.tsRelativeReceiver(receiver)
	if pkg := c.tsExternalImport(); pkg != "" && !fromProject {
		return tsReceiverSite, fmt.Sprintf("route-shaped call on an object of unknown origin, in a file that imports %s and no server framework", pkg), false, false
	}
	return tsReceiverRoute, "", false, true
}

func (c *tsContext) tsReportsComputedPath(call, receiver *sitter.Node) bool {
	if c.routes.hasAnyFramework() {
		return true
	}
	if c.tsRouteOrigin(receiver, 0).kind == tsOriginFramework {
		return true
	}
	return c.tsMayBeHandler(call)
}

func (c *tsContext) tsRouteChainPath(expr *sitter.Node, depth int) (string, bool) {
	if depth > 64 {
		return "", false
	}
	expr = tsUnwrap(expr)
	if expr == nil {
		return "", false
	}
	if expr.Type() == "identifier" {
		if value, ok := c.tsUnambiguousValue(tsText(expr, c.source)); ok {
			return c.tsRouteChainPath(value, depth+1)
		}
		return "", false
	}
	if expr.Type() != "call_expression" {
		return "", false
	}
	callee := tsUnwrap(tsField(expr, "function"))
	if callee == nil || callee.Type() != "member_expression" {
		return "", false
	}
	method := c.memberProp(callee)
	args := tsCallArgs(expr)
	if method == "route" && len(args) == 1 {
		path, _ := tsStringValue(args[0], c.source)
		return path, true
	}
	if _, _, ok := tsRouteVerb(method); ok {
		if receiver := tsField(callee, "object"); receiver != nil {
			return c.tsRouteChainPath(receiver, depth+1)
		}
	}
	return "", false
}

func (c *tsContext) tsVerbCall(call, receiver *sitter.Node, method, verb string, common bool) {
	line := tsLine(call)
	if path, ok := c.tsRouteChainPath(receiver, 0); ok {
		if path == "" {
			c.unresolved(FamilyRoute, line, tsRouteNotLiteralPath)
			return
		}
		c.tsFoundRoute(verb, path, line, c.tsVerbHandlerName(call), c.tsFoot(receiver, 0), false)
		return
	}
	args := tsCallArgs(call)
	if len(args) == 0 {
		return
	}
	first := tsUnwrap(args[0])
	if args[0].Type() == "spread_element" {
		if c.tsRouteOrigin(receiver, 0).kind != tsOriginOther {
			c.unresolved(FamilyRoute, line, tsRouteNotLiteralPath)
		}
		return
	}
	kind, reason, external, unknown := c.tsRouteReceiver(call, receiver)
	if kind == tsReceiverRoute && !common {
		origin := c.tsRouteOrigin(receiver, 0)
		if origin.kind != tsOriginFramework {
			if !c.tsMayBeHandler(call) {
				return
			}
			kind = tsReceiverSite
			reason = fmt.Sprintf("route-shaped call to .%s() on an object of unknown origin; only some frameworks declare %s routes this way", method, verb)
			external = false
			unknown = false
		}
	}
	if len(args) < 2 {
		return
	}
	switch kind {
	case tsReceiverNotRoute:
		return
	case tsReceiverSite:
		path, literal := tsStringValue(first, c.source)
		if literal {
			if tsIsRoutePath(path) && !c.tsOnlyObjectsAfterPath(call) {
				c.unresolved(FamilyRoute, line, reason)
			}
			return
		}
		if (external && c.tsHandlerShaped(call)) || (!external && c.tsMayBeHandler(call)) {
			c.unresolved(FamilyRoute, line, reason)
		}
		return
	}
	if path, ok := tsStringValue(first, c.source); ok {
		if tsIsRoutePath(path) {
			c.tsFoundRoute(verb, path, line, c.tsVerbHandlerName(call), c.tsFoot(receiver, 0), unknown)
			return
		}
		if len(args) >= 3 {
			if second, ok := tsStringValue(args[1], c.source); ok && tsIsRoutePath(second) {
				c.tsFoundRoute(verb, second, line, c.tsVerbHandlerName(call), c.tsFoot(receiver, 0), unknown)
			}
		}
		return
	}
	if first != nil && first.Type() == "array" {
		c.tsArrayRoutePaths(call, first, verb, line, unknown)
		return
	}
	if c.tsReportsComputedPath(call, receiver) {
		c.unresolved(FamilyRoute, line, tsRouteNotLiteralPath)
	}
}

func (c *tsContext) tsArrayRoutePaths(call, array *sitter.Node, verb string, line uint32, unknown bool) {
	note := c.tsVerbHandlerName(call)
	foot := c.tsFoot(c.tsRouteCallReceiver(call), 0)
	unread := false
	for _, element := range tsSkipComments(tsNamed(array)) {
		if element.Type() == "spread_element" {
			unread = true
			continue
		}
		path, ok := tsStringValue(element, c.source)
		if !ok {
			unread = true
			continue
		}
		if tsIsRoutePath(path) {
			c.tsFoundRoute(verb, path, line, note, foot, unknown)
		}
	}
	if unread {
		c.unresolved(FamilyRoute, line, tsRouteNotLiteralPath)
	}
}

func (c *tsContext) tsFoundRoute(verb, path string, line uint32, note string, foot tsRouteFoot, unknown bool) {
	if c.routes == nil {
		return
	}
	c.routes.routes = append(c.routes.routes, tsRoutePending{
		verb: verb, path: path, line: line, note: note, foot: foot, unknown: unknown,
	})
	c.recogniseTSFrameworks()
}

// --- same-file mount composition (port of the bounded part of mounts.rs) ---

type tsRouteTrail struct {
	path    string
	plugins []string
}

func (t tsRouteTrail) render() string {
	if len(t.plugins) == 0 {
		return t.path
	}
	reverse := make([]string, len(t.plugins))
	for i := range t.plugins {
		reverse[i] = t.plugins[len(t.plugins)-1-i]
	}
	return tsFastifyPath(reverse, t.path)
}

func (t tsRouteTrail) under(kit tsMountKit, prefix string) (tsRouteTrail, bool) {
	if kit != tsKitFastify {
		joined, ok := tsJoinRoutePath(kit, prefix, t.render())
		if !ok {
			return tsRouteTrail{}, false
		}
		return tsRouteTrail{path: joined}, true
	}
	if prefix == "" {
		clone := tsRouteTrail{path: t.path, plugins: append([]string(nil), t.plugins...)}
		return clone, true
	}
	if strings.HasPrefix(t.path, "*") {
		return tsRouteTrail{}, false
	}
	if strings.HasSuffix(prefix, "/") && len(t.plugins) > 0 && !strings.HasPrefix(t.plugins[len(t.plugins)-1], "/") {
		return tsRouteTrail{}, false
	}
	plugins := append(append([]string(nil), t.plugins...), prefix)
	return tsRouteTrail{path: t.path, plugins: plugins}, true
}

func tsJoinRoutePath(kit tsMountKit, prefix, path string) (string, bool) {
	if prefix == "" {
		return path, true
	}
	switch kit {
	case tsKitExpress:
		if strings.HasPrefix(path, "*") {
			return "", false
		}
		base := strings.TrimRight(prefix, "/")
		if base == "" {
			return path, true
		}
		if path == "/" {
			return base, true
		}
		return base + path, true
	case tsKitKoa:
		if strings.HasPrefix(path, "*") {
			return "", false
		}
		if path == "/" {
			return prefix, true
		}
		return prefix + path, true
	case tsKitFastify:
		if strings.HasPrefix(path, "*") {
			return "", false
		}
		return tsFastifyPath([]string{prefix}, path), true
	case tsKitHono:
		return tsMergeRoutePath(prefix, path), true
	}
	return path, true
}

func tsMergeRoutePath(base, sub string) string {
	lead := ""
	if !strings.HasPrefix(base, "/") {
		lead = "/"
	}
	tail := ""
	if sub != "/" {
		slash := ""
		if !strings.HasSuffix(base, "/") {
			slash = "/"
		}
		tail = slash + strings.TrimPrefix(sub, "/")
	}
	return lead + base + tail
}

func tsFastifyPath(prefixes []string, path string) string {
	prefix := ""
	for _, plugin := range prefixes {
		if strings.HasSuffix(prefix, "/") {
			prefix += strings.TrimPrefix(plugin, "/")
		} else {
			if plugin != "" && !strings.HasPrefix(plugin, "/") {
				prefix += "/"
			}
			prefix += plugin
		}
	}
	if path == "/" && prefix != "" {
		return prefix
	}
	if strings.HasSuffix(prefix, "/") && strings.HasPrefix(path, "/") {
		return prefix + path[1:]
	}
	return prefix + path
}

func (c *tsContext) tsMountNode(foot tsRouteFoot) (tsRouteSpan, bool) {
	return c.routes.nodeAt(foot, 0)
}

func (c *tsContext) tsExpandRoute(nodeKey tsRouteSpan, trail tsRouteTrail, visited []tsRouteSpan, out map[string]bool, broken map[int]bool, cycle *bool) {
	node, ok := c.routes.nodes[nodeKey]
	if !ok {
		out[trail.render()] = true
		return
	}
	if len(visited) > 64 || func() bool {
		for _, seen := range visited {
			if seen == nodeKey {
				return true
			}
		}
		return false
	}() {
		*cycle = true
		return
	}
	if node.ownUnread {
		out[trail.render()] = true
		return
	}
	if node.ownDefined && node.ownPrefix != "" {
		joined, ok := trail.under(node.kit, node.ownPrefix)
		if !ok {
			out[trail.render()] = true
			return
		}
		trail = joined
	}
	var ups []int
	for i, mount := range c.routes.mounts {
		for _, child := range mount.children {
			if key, ok := c.tsMountNode(child); ok && key == nodeKey {
				ups = append(ups, i)
				break
			}
		}
	}
	if len(ups) == 0 {
		out[trail.render()] = node.role == tsRoleRouter
		return
	}
	visited = append(visited, nodeKey)
	for _, index := range ups {
		mount := c.routes.mounts[index]
		parentKey, hasParent := c.tsMountNode(mount.parent)
		if hasParent {
			if parent, ok := c.routes.nodes[parentKey]; !ok || parent.kit != node.kit {
				hasParent = false
			}
		}
		if hasParent && mount.prefixes != nil {
			kit := node.kit
			if mount.join != 0 {
				kit = mount.join
			}
			for _, prefix := range mount.prefixes {
				joined, ok := trail.under(kit, prefix)
				if !ok {
					broken[index] = true
					out[trail.render()] = true
					continue
				}
				c.tsExpandRoute(parentKey, joined, visited, out, broken, cycle)
			}
		} else {
			out[trail.render()] = true
		}
	}
	visited = visited[:len(visited)-1]
}

func (c *tsContext) tsMountResolved(mount tsRouteMount) bool {
	parentKey, ok := c.tsMountNode(mount.parent)
	if !ok {
		return false
	}
	parent, ok := c.routes.nodes[parentKey]
	if !ok {
		return false
	}
	routers := 0
	for _, child := range mount.children {
		if child.kind == tsFootNotRouter {
			continue
		}
		key, ok := c.tsMountNode(child)
		if !ok {
			return false
		}
		node, ok := c.routes.nodes[key]
		if !ok || node.kit != parent.kit {
			return false
		}
		routers++
	}
	return !mount.forced && mount.prefixes != nil && routers > 0
}

func (c *tsContext) emitTSRoute(r tsRoutePending, path string, relative, unknown bool) {
	notes := make([]string, 0, 3)
	if r.note != "" {
		notes = append(notes, r.note)
	}
	if relative {
		notes = append(notes, tsRouteRelative)
	}
	if unknown {
		notes = append(notes, tsRouteUnknownReceiver)
	}
	var detail *string
	if len(notes) > 0 {
		d := strings.Join(notes, "; ")
		detail = &d
	}
	c.foundIn(FamilyRoute, strings.ToUpper(r.verb)+" "+path, r.line, detail, nil)
}

func (c *tsContext) emitTSRoutes() {
	if c.routes == nil {
		return
	}
	broken := map[int]bool{}
	var unknownLines, cyclic []uint32
	for _, route := range c.routes.routes {
		nodeKey, hasNode := c.tsMountNode(route.foot)
		if !hasNode {
			if route.unknown {
				unknownLines = append(unknownLines, route.line)
			}
			c.emitTSRoute(route, route.path, false, route.unknown)
			continue
		}
		out := map[string]bool{}
		cycle := false
		c.tsExpandRoute(nodeKey, tsRouteTrail{path: route.path}, nil, out, broken, &cycle)
		if cycle {
			out = map[string]bool{route.path: true}
			cyclic = append(cyclic, route.line)
		}
		relativePaths := map[string]bool{}
		for path, relative := range out {
			if relative {
				relativePaths[path] = true
			}
		}
		paths := make([]string, 0, len(out))
		for path := range out {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		for _, path := range paths {
			relative := out[path]
			if relative || !relativePaths[path] {
				c.emitTSRoute(route, path, relative, false)
			}
		}
	}
	if len(unknownLines) > 0 {
		sort.Slice(unknownLines, func(i, j int) bool { return unknownLines[i] < unknownLines[j] })
		reason := fmt.Sprintf("%d route(s) declared on an object whose origin is not known; they may not be routes", len(unknownLines))
		c.unresolved(FamilyRoute, unknownLines[0], reason)
	}
	if len(cyclic) > 0 {
		sort.Slice(cyclic, func(i, j int) bool { return cyclic[i] < cyclic[j] })
		reason := fmt.Sprintf("%d route(s) sit under mounts that form a cycle or nest too deeply; listed paths under them are relative", len(cyclic))
		c.unresolved(FamilyRoute, cyclic[0], reason)
	}
	for i, mount := range c.routes.mounts {
		if broken[i] || !c.tsMountResolved(mount) {
			if mount.hasSite {
				c.unresolved(FamilyRoute, mount.line, mount.reason)
			}
		}
	}
}
