//go:build cgo

package obligations

// This file ports upstream src/obligations/ts/manual.rs: routes that exist without being
// nameable. A file's path can itself be the route (Next.js app/pages, SvelteKit, Nuxt, Remix
// and similar conventions), and a server file that compares the request path by hand
// (`req.url === "/ping"`, `switch (ctx.path)`, `req.url.startsWith("/api")`, `new URL(...)`
// or `url.parse(...)`) declares routes this bounded reader does not enumerate. Both become
// unresolved route sites instead of an empty complete surface.

import (
	"fmt"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
)

const (
	tsManualByHand     = "the path is matched by hand"
	tsManualFilePrefix = "file-based route ("
)

// The expressions that read a request's path, without any alias.
var tsManualPathSubjects = [][]string{
	{"req", "url"},
	{"req", "path"},
	{"req", "originalUrl"},
	{"request", "url"},
	{"ctx", "path"},
	{"ctx", "url"},
	{"ctx", "request", "path"},
	{"ctx", "request", "url"},
	{"req", "nextUrl", "pathname"},
	{"request", "nextUrl", "pathname"},
}

// The methods that compare text to a pattern.
var tsManualMatchers = map[string]bool{
	"startsWith": true, "endsWith": true, "match": true, "matchAll": true,
	"includes": true, "indexOf": true, "search": true, "test": true, "exec": true,
}

// Server frameworks the upstream manual detector recognises. The route reader itself may know
// fewer of these; hand-written routing is still routing in a file that imports any of them.
var tsManualFrameworks = map[string]bool{
	"express": true, "koa-router": true, "@koa/router": true, "fastify": true, "hono": true,
	"@tinyhttp/app": true, "restify": true, "polka": true, "itty-router": true,
	"@hapi/hapi": true,
}

var tsManualOtherServers = map[string]bool{
	"@nestjs/common": true, "@nestjs/core": true, "h3": true, "nitropack": true,
	"@trpc/server": true, "@apollo/server": true, "graphql-yoga": true, "type-graphql": true,
	"socket.io": true, "ws": true, "elysia": true, "moleculer": true,
}

var tsManualServerPrefixes = []string{"apollo-server", "@elysiajs/", "@adonisjs/"}

func tsManualServerPackage(pkg string) bool {
	if tsManualFrameworks[pkg] || tsRouteHTTPModules[pkg] || tsManualOtherServers[pkg] {
		return true
	}
	switch pkg {
	case "koa", "next", "nuxt", "@sveltejs/kit":
		return true
	}
	if strings.HasPrefix(pkg, "@remix-run/") {
		return true
	}
	for _, prefix := range tsManualServerPrefixes {
		if strings.HasPrefix(pkg, prefix) {
			return true
		}
	}
	return false
}

// manualServes reports whether the file imports a server at runtime: a framework followed by
// the route reader, a raw http module, a file-routing framework or a server with no detector.
// Type-only imports never reach runtimePkgs and therefore do not make hand-written comparisons
// look like routing.
func (c *tsContext) manualServes() bool {
	for pkg := range c.runtimePkgs {
		if tsManualServerPackage(pkg) {
			return true
		}
	}
	return false
}

// tsManualFileConvention returns the file-routing convention the path follows, if any. Some
// conventions hold only when the file imports the framework (a pages/ folder can have nothing
// to do with Next); others are structural.
func tsManualFileConvention(path string, runtime map[string]bool) string {
	normalized := strings.ReplaceAll(path, "\\", "/")
	raw := strings.Split(normalized, "/")
	segments := make([]string, 0, len(raw))
	for _, s := range raw {
		if s != "" {
			segments = append(segments, s)
		}
	}
	if len(segments) == 0 {
		return ""
	}
	file := segments[len(segments)-1]
	dirs := segments[:len(segments)-1]
	stem, ext := file, ""
	if i := strings.LastIndexByte(file, '.'); i >= 0 {
		stem, ext = file[:i], file[i+1:]
	}
	inDir := func(name string) bool {
		for _, d := range dirs {
			if d == name {
				return true
			}
		}
		return false
	}
	nested := func(outer, inner string) bool {
		for i := 0; i+1 < len(dirs); i++ {
			if dirs[i] == outer && dirs[i+1] == inner {
				return true
			}
		}
		return false
	}
	script := false
	switch ext {
	case "ts", "tsx", "js", "jsx", "mjs":
		script = true
	}
	next := runtime["next"]
	react := runtime["react"]
	switch {
	case stem == "route" && inDir("app"):
		return "app/**/route"
	case stem == "page" && inDir("app") && script:
		return "app/**/page"
	case nested("pages", "api"):
		return "pages/api/**"
	case inDir("pages") && script && stem != "_app" && stem != "_document" && stem != "_error" && (next || react):
		return "pages/**"
	case stem == "middleware" && (ext == "ts" || ext == "js" || ext == "mjs") &&
		(len(dirs) == 0 || (len(dirs) == 1 && dirs[0] == "src")) && next:
		return "middleware"
	case nested("server", "api"):
		return "server/api/**"
	case nested("server", "routes"):
		return "server/routes/**"
	case nested("server", "middleware"):
		return "server/middleware/**"
	case stem == "+server":
		return "**/+server"
	case nested("app", "routes"):
		return "app/routes/**"
	case stem == "+page.server" && nested("src", "routes"):
		return "src/routes/**/+page.server"
	}
	return ""
}

// manualFileConvention adds the file-based route site at line 1, as upstream does.
func (c *tsContext) manualFileConvention(path string) {
	if convention := tsManualFileConvention(path, c.runtimePkgs); convention != "" {
		c.unresolved(FamilyRoute, 1, fmt.Sprintf("%s%s)", tsManualFilePrefix, convention))
	}
}

// manualDotted reads a.b.c as segments, or nil when the expression is not a chain of static
// accesses on a name.
func (c *tsContext) manualDotted(expr *sitter.Node) []string {
	parts := make([]string, 0, 4)
	current := tsUnwrap(expr)
	for i := 0; i < 256 && current != nil; i++ {
		if current.Type() == "identifier" {
			parts = append(parts, tsText(current, c.source))
			for left, right := 0, len(parts)-1; left < right; left, right = left+1, right-1 {
				parts[left], parts[right] = parts[right], parts[left]
			}
			return parts
		}
		if current.Type() != "member_expression" {
			return nil
		}
		prop := tsField(current, "property")
		if prop == nil {
			names := tsSkipComments(tsNamed(current))
			if len(names) > 1 {
				prop = names[len(names)-1]
			}
		}
		if prop == nil || prop.Type() != "property_identifier" && prop.Type() != "identifier" {
			return nil
		}
		parts = append(parts, tsText(prop, c.source))
		current = tsUnwrap(tsField(current, "object"))
	}
	return nil
}

func tsManualSubject(parts []string) bool {
	for _, subject := range tsManualPathSubjects {
		if len(subject) != len(parts) {
			continue
		}
		match := true
		for i := range subject {
			if subject[i] != parts[i] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// manualIsPathSubject reports whether expr reads the request's path: a known chain, an alias
// declared earlier in the file, or the pathname of a URL object built from the request path.
func (c *tsContext) manualIsPathSubject(expr *sitter.Node) bool {
	if parts := c.manualDotted(expr); parts != nil {
		if tsManualSubject(parts) {
			return true
		}
		if len(parts) == 1 && c.manualPathAliases[parts[0]] {
			return true
		}
		if parts[len(parts)-1] == "pathname" {
			inner := tsUnwrap(expr)
			if inner != nil && inner.Type() == "member_expression" {
				return c.manualIsURLObject(tsField(inner, "object"))
			}
		}
		return false
	}
	inner := tsUnwrap(expr)
	if inner != nil && inner.Type() == "member_expression" && c.memberProp(inner) == "pathname" {
		return c.manualIsURLObject(tsField(inner, "object"))
	}
	return false
}

// manualIsURLObject reports whether expr is `new URL(req.url, base)`, `url.parse(req.url)`
// or a variable that holds one.
func (c *tsContext) manualIsURLObject(expr *sitter.Node) bool {
	inner := tsUnwrap(expr)
	if inner == nil {
		return false
	}
	if inner.Type() == "identifier" {
		return c.manualURLNames[tsText(inner, c.source)]
	}
	if inner.Type() == "new_expression" {
		callee := tsUnwrap(tsField(inner, "constructor"))
		if callee == nil || callee.Type() != "identifier" || tsText(callee, c.source) != "URL" {
			return false
		}
		args := tsCallArgs(inner)
		return len(args) > 0 && c.manualIsPathSubject(args[0])
	}
	if inner.Type() == "call_expression" {
		fn := tsUnwrap(tsField(inner, "function"))
		if fn == nil || fn.Type() != "member_expression" || c.memberProp(fn) != "parse" {
			return false
		}
		args := tsCallArgs(inner)
		return len(args) > 0 && c.manualIsPathSubject(args[0])
	}
	return false
}

// manualBindingName is the local name bound by a destructuring value.
func (c *tsContext) manualBindingName(n *sitter.Node) string {
	n = tsUnwrap(n)
	if n == nil {
		return ""
	}
	switch n.Type() {
	case "identifier", "shorthand_property_identifier_pattern", "shorthand_property_identifier":
		return tsText(n, c.source)
	case "assignment_pattern", "object_assignment_pattern":
		names := tsSkipComments(tsNamed(n))
		if len(names) > 0 {
			return c.manualBindingName(names[0])
		}
	}
	return ""
}

// manualDeclarator tracks `const path = req.url`, `const u = new URL(req.url, base)` and
// `const { pathname } = u`; later comparisons through those names are still hand-written.
func (c *tsContext) manualDeclarator(n *sitter.Node) {
	init := tsField(n, "value")
	id := tsUnwrap(tsField(n, "name"))
	if init == nil || id == nil {
		return
	}
	switch id.Type() {
	case "identifier":
		name := tsText(id, c.source)
		if c.manualIsPathSubject(init) {
			c.manualPathAliases[name] = true
		} else if c.manualIsURLObject(init) {
			c.manualURLNames[name] = true
		}
	case "object_pattern":
		url := c.manualIsURLObject(init)
		base := c.manualDotted(init)
		for _, prop := range tsSkipComments(tsNamed(id)) {
			var key, local string
			switch prop.Type() {
			case "shorthand_property_identifier_pattern":
				key = tsText(prop, c.source)
				local = key
			case "pair_pattern":
				k, v := tsPairKeyValue(prop)
				key, _ = c.tsKeyName(k)
				local = c.manualBindingName(v)
			case "object_assignment_pattern":
				names := tsSkipComments(tsNamed(prop))
				if len(names) > 0 {
					key = c.manualBindingName(names[0])
					local = key
				}
			default:
				continue
			}
			if key == "" || local == "" {
				continue
			}
			fromRequest := false
			if base != nil {
				parts := append(append([]string{}, base...), key)
				fromRequest = tsManualSubject(parts)
			}
			if url && key == "pathname" || fromRequest {
				c.manualPathAliases[local] = true
			}
		}
	}
}

func (c *tsContext) manualBinary(n *sitter.Node) {
	if !c.manualServes() {
		return
	}
	op := tsText(tsField(n, "operator"), c.source)
	switch op {
	case "==", "===", "!=", "!==":
	default:
		return
	}
	if c.manualIsPathSubject(tsField(n, "left")) || c.manualIsPathSubject(tsField(n, "right")) {
		c.unresolved(FamilyRoute, tsLine(n), tsManualByHand)
	}
}

func (c *tsContext) manualSwitch(n *sitter.Node) {
	if !c.manualServes() {
		return
	}
	subject := tsField(n, "value")
	if subject == nil {
		names := tsSkipComments(tsNamed(n))
		if len(names) > 0 {
			subject = names[0]
		}
	}
	if c.manualIsPathSubject(subject) {
		c.unresolved(FamilyRoute, tsLine(n), tsManualByHand)
	}
}

func (c *tsContext) manualCall(n *sitter.Node) {
	if !c.manualServes() {
		return
	}
	fn := tsUnwrap(tsField(n, "function"))
	if fn == nil || fn.Type() != "member_expression" {
		return
	}
	if !tsManualMatchers[c.memberProp(fn)] {
		return
	}
	onReceiver := c.manualIsPathSubject(tsField(fn, "object"))
	args := tsCallArgs(n)
	onArgument := len(args) > 0 && c.manualIsPathSubject(args[0])
	if onReceiver || onArgument {
		c.unresolved(FamilyRoute, tsLine(n), tsManualByHand)
	}
}
