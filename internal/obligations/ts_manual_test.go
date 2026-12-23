//go:build cgo

package obligations

import (
	"strings"
	"testing"
)

func tsManualRouteReasons(scan tsScan) []string {
	var out []string
	for _, u := range scan.Unresolved {
		if u.Family == FamilyRoute {
			out = append(out, u.Reason)
		}
	}
	return out
}

func tsManualHasRouteReason(scan tsScan, reason string) bool {
	for _, got := range tsManualRouteReasons(scan) {
		if got == reason {
			return true
		}
	}
	return false
}

func TestTSManualFileConventionsGiveTheirOwnSite(t *testing.T) {
	nextServer := "import { NextResponse } from 'next/server';\nexport const x = NextResponse;"
	cases := []struct {
		path, source, convention string
	}{
		{"app/dashboard/page.tsx", "export default function P() {}", "app/**/page"},
		{"src/app/page.jsx", "export default function P() {}", "app/**/page"},
		{"app/api/health/route.ts", "export async function GET() {}", "app/**/route"},
		{"pages/about.tsx", "import Link from 'next/link';\nexport default Link;", "pages/**"},
		{"src/pages/blog/[id].ts", "import React from 'react';\nexport default React;", "pages/**"},
		{"pages/api/users.ts", "export default function handler(req, res) {}", "pages/api/**"},
		{"middleware.ts", nextServer, "middleware"},
		{"src/middleware.js", nextServer, "middleware"},
		{"server/api/users.get.ts", "export default 1;", "server/api/**"},
		{"server/routes/health.ts", "export default 1;", "server/routes/**"},
		{"server/middleware/auth.ts", "export default 1;", "server/middleware/**"},
		{"src/routes/api/+server.ts", "export function GET() {}", "**/+server"},
		{"app/routes/home.tsx", "export default function Home() {}", "app/routes/**"},
		{"src/routes/blog/+page.server.ts", "export function load() {}", "src/routes/**/+page.server"},
	}
	for _, tc := range cases {
		scan, ok := scanTSSurface(tc.path, tc.source)
		if !ok {
			t.Fatal("the TypeScript parser is not available")
		}
		reason := "file-based route (" + tc.convention + ")"
		if !tsManualHasRouteReason(scan, reason) {
			t.Errorf("%s: route reasons %v, want %q", tc.path, tsManualRouteReasons(scan), reason)
		}
		found := false
		for _, u := range scan.Unresolved {
			if u.Family == FamilyRoute && u.Line == 1 && u.Reason == reason {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: no line-1 route site for %q in %+v", tc.path, reason, scan.Unresolved)
		}
	}
}

func TestTSManualFilesOutsideEveryConventionGiveNoSite(t *testing.T) {
	cases := []struct{ path, source string }{
		{"pages/about.tsx", "export default function A() {}"},
		{"src/pages/_app.tsx", "import React from 'react';\nexport default React;"},
		{"pages/_document.tsx", "import React from 'react';\nexport default React;"},
		{"middleware.ts", "export default 1;"},
		{"lib/middleware.ts", "import { x } from 'next/server';\nexport default x;"},
		{"components/Nav.tsx", "import Link from 'next/link';\nexport const Nav = () => Link;"},
		{"pages/about.ts", "import { type Metadata } from 'next';\nexport const metadata: Metadata = { title: 'About' };"},
	}
	for _, tc := range cases {
		scan, ok := scanTSSurface(tc.path, tc.source)
		if !ok {
			t.Fatal("the TypeScript parser is not available")
		}
		for _, reason := range tsManualRouteReasons(scan) {
			if strings.HasPrefix(reason, "file-based route (") {
				t.Errorf("%s: unexpected file route site %q", tc.path, reason)
			}
		}
	}
}

func TestTSManualHandWrittenRoutingIsReported(t *testing.T) {
	sources := []string{
		"import Koa from 'koa'; const app = new Koa(); app.use(ctx => { if (ctx.path === '/ping') ctx.body = 1; });",
		"import http from 'http'; http.createServer((req, res) => { if (req.url == '/a') {} });",
		"import http from 'http'; http.createServer((req, res) => { switch (req.url) { case '/a': break; } });",
		"import http from 'http'; http.createServer((req, res) => { if (req.url.startsWith('/api')) {} });",
		"import http from 'http'; http.createServer((req, res) => { if (/^\\/x/.test(req.url)) {} });",
		"import http from 'node:http'; http.createServer((req, res) => { req.url.match(/x/); });",
		"import express from 'express'; const a = (req) => req.path !== '/health';",
		"import express from 'express'; const a = (req) => req.originalUrl.includes('/x');",
		"import Koa from 'koa'; const a = (ctx) => ctx.request.path === '/x' || ctx.request.url === '/y' || ctx.url === '/z';",
		"import http from 'http'; const a = (request) => request.url === '/x';",
		"import http from 'http'; const a = (req) => new URL(req.url, 'http://x').pathname === '/x';",
		"import http from 'http'; const a = (req) => { const { pathname } = new URL(req.url, 'http://x'); return pathname === '/x'; };",
		"import http from 'http'; const a = (req) => { const u = new URL(req.url, 'http://x'); return u.pathname === '/x'; };",
		"import http from 'http'; const a = (req) => { const p = req.url; return p === '/x'; };",
		"import express from 'express'; const a = (req) => { const { url: target } = req; return target.startsWith('/x'); };",
		"import { NextResponse } from 'next/server';\nimport http from 'http';\nexport const m = (request) => request.nextUrl.pathname === '/a';",
		"import { type Request, json } from 'express';\nexport function isHealth(req: Request) { return req.url === '/health'; }",
	}
	for _, source := range sources {
		scan, ok := scanTSSurface("app.ts", source)
		if !ok {
			t.Fatal("the TypeScript parser is not available")
		}
		if !tsManualHasRouteReason(scan, "the path is matched by hand") {
			t.Errorf("source %q: route reasons %v", source, tsManualRouteReasons(scan))
		}
	}
}

func TestTSManualPathComparisonWithoutServerIsNotRouting(t *testing.T) {
	cases := []string{
		"const a = (req) => req.url === '/x';",
		"import http from 'http'; const a = (req) => req.method === 'GET';",
		"import { type Request } from 'express';\nexport function isHealth(req: Request) { return req.url === '/health'; }",
	}
	for _, source := range cases {
		scan, ok := scanTSSurface("lib/paths.ts", source)
		if !ok {
			t.Fatal("the TypeScript parser is not available")
		}
		if tsManualHasRouteReason(scan, "the path is matched by hand") {
			t.Errorf("source %q: unexpected hand-written route site in %+v", source, scan.Unresolved)
		}
	}
}
