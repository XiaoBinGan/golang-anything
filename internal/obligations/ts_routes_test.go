//go:build cgo

package obligations

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func tsRouteDetail(scan tsScan, name string) string {
	for _, f := range scan.Found {
		if f.Family == FamilyRoute && f.Name == name && f.Detail != nil {
			return *f.Detail
		}
	}
	return ""
}

func tsRouteHasReason(scan tsScan, want string) bool {
	for _, u := range scan.Unresolved {
		if u.Family == FamilyRoute && u.Reason == want {
			return true
		}
	}
	return false
}

func TestTSExpressRoutesArraysChainsAndLiteralMount(t *testing.T) {
	scan := scanTS(t, `
import express from "express";
const app = express();
const router = express.Router();
app.get("/users/:id", getUser);
app.post("/users", (req, res) => res.end());
app.del("/users/:id", remove);
router.get("/ping", ping);
app.get(["/a", "/b"], h);
app.route("/items").get(list).post(create);
app.use("/api", router);
app.get("settings");
`)
	want := []string{
		"DELETE /users/:id", "GET /a", "GET /api/ping", "GET /b", "GET /items",
		"GET /users/:id", "POST /items", "POST /users",
	}
	if got := tsFamilyNames(scan, FamilyRoute); !reflect.DeepEqual(got, want) {
		t.Fatalf("routes = %v, want %v", got, want)
	}
	if got := tsFamilyReasons(scan, FamilyRoute); len(got) != 0 {
		t.Fatalf("route sites = %v, want none", got)
	}
	if got := tsRouteDetail(scan, "GET /users/:id"); got != "getUser" {
		t.Errorf("GET /users/:id detail = %q, want getUser", got)
	}
	if got := tsRouteDetail(scan, "GET /api/ping"); got != "ping" {
		t.Errorf("GET /api/ping detail = %q, want ping", got)
	}
	if !scan.HasServer {
		t.Error("express file was not marked as a server")
	}
	if got := tsFamilyRecognised(scan, FamilyRoute); !reflect.DeepEqual(got, []string{"express"}) {
		t.Errorf("recognised = %v, want express", got)
	}
}

func TestTSCommonJSRequireCreatesFrameworkApp(t *testing.T) {
	scan := scanTS(t, `
const app = require("express")();
app.get("/ping", (req, res) => res.send("ok"));
`)
	if got := tsFamilyNames(scan, FamilyRoute); !reflect.DeepEqual(got, []string{"GET /ping"}) {
		t.Fatalf("routes = %v, want GET /ping", got)
	}
	if got := tsFamilyReasons(scan, FamilyRoute); len(got) != 0 {
		t.Fatalf("route sites = %v, want none", got)
	}
	if !scan.HasServer {
		t.Fatal("direct require(express) app was not marked as a server")
	}
	if got := tsFamilyRecognised(scan, FamilyRoute); !reflect.DeepEqual(got, []string{"express"}) {
		t.Fatalf("recognised = %v, want express", got)
	}
}

func TestTSExpressMountsComposeRegardlessOfDeclarationOrMountOrder(t *testing.T) {
	scan := scanTS(t, `
import express from "express";
const app = express();
app.use(["/api", "/v1/"], v1);
const users = express.Router();
users.get("/me", h);
const v1 = express.Router();
v1.use("/users", users);
app.get("/health", h);
`)
	want := []string{"GET /api/users/me", "GET /health", "GET /v1/users/me"}
	if got := tsFamilyNames(scan, FamilyRoute); !reflect.DeepEqual(got, want) {
		t.Fatalf("routes = %v, want %v", got, want)
	}
	if got := tsFamilyReasons(scan, FamilyRoute); len(got) != 0 {
		t.Fatalf("route sites = %v, want none", got)
	}
}

func TestTSRouteHeldInAVariableAndChainedVerbs(t *testing.T) {
	scan := scanTS(t, `
import express from "express";
const app = express();
const doc = app.route("/doc");
doc.get(show).post(save);
const other = app.route(PATH);
other.delete(remove);
`)
	want := []string{"GET /doc", "POST /doc"}
	if got := tsFamilyNames(scan, FamilyRoute); !reflect.DeepEqual(got, want) {
		t.Fatalf("routes = %v, want %v", got, want)
	}
	if got := tsFamilyReasons(scan, FamilyRoute); !reflect.DeepEqual(got, []string{tsRouteNotLiteralPath}) {
		t.Fatalf("sites = %v, want one computed route path", got)
	}
	if got := tsRouteDetail(scan, "GET /doc"); got != "show" {
		t.Errorf("GET /doc detail = %q, want show", got)
	}
}

func TestTSMountCycleKeepsRouteRelativeAndLeavesASite(t *testing.T) {
	scan := scanTS(t, `
import express from "express";
const a = express.Router();
const b = express.Router();
a.use("/b", b);
b.use("/a", a);
a.get("/z", h);
`)
	if got := tsFamilyNames(scan, FamilyRoute); !reflect.DeepEqual(got, []string{"GET /z"}) {
		t.Fatalf("routes = %v, want GET /z", got)
	}
	if got := tsRouteDetail(scan, "GET /z"); !strings.Contains(got, tsRouteRelative) {
		t.Fatalf("cycle route detail = %q, want relative", got)
	}
	want := "1 route(s) sit under mounts that form a cycle or nest too deeply; listed paths under them are relative"
	if !tsRouteHasReason(scan, want) {
		t.Fatalf("cycle site missing: %v", tsFamilyReasons(scan, FamilyRoute))
	}
}

func TestTSKoaRouterNamedRoutesOwnPrefixAndNestedMount(t *testing.T) {
	scan := scanTS(t, `
import Koa from "koa";
import Router from "@koa/router";
const app = new Koa();
const router = new Router({ prefix: "/api" });
const r2 = new Router();
r2.get("/y", h);
router.get("user", "/users/:id", handler);
router.get("/plain", h);
router.use("/nested", r2.routes());
app.use(router.routes()).use(router.allowedMethods());
`)
	want := []string{"GET /api/nested/y", "GET /api/plain", "GET /api/users/:id"}
	if got := tsFamilyNames(scan, FamilyRoute); !reflect.DeepEqual(got, want) {
		t.Fatalf("routes = %v, want %v", got, want)
	}
	if got := tsFamilyReasons(scan, FamilyRoute); len(got) != 0 {
		t.Fatalf("route sites = %v, want none", got)
	}
	if got := tsRouteDetail(scan, "GET /api/users/:id"); got != "handler" {
		t.Errorf("named route detail = %q, want handler", got)
	}
}

func TestTSKoaRouterPrefixStaysRelativeWithoutMount(t *testing.T) {
	scan := scanTS(t, `
import Router from "@koa/router";
const router = new Router({ prefix: "/api" });
router.get("user", "/users/:id", handler);
router.get("/plain", h);
`)
	want := []string{"GET /api/plain", "GET /api/users/:id"}
	if got := tsFamilyNames(scan, FamilyRoute); !reflect.DeepEqual(got, want) {
		t.Fatalf("routes = %v, want %v", got, want)
	}
	if got := tsFamilyReasons(scan, FamilyRoute); len(got) != 0 {
		t.Fatalf("route sites = %v, want none", got)
	}
	for _, name := range want {
		if got := tsRouteDetail(scan, name); !strings.Contains(got, tsRouteRelative) {
			t.Errorf("%s detail = %q, want relative mount note", name, got)
		}
	}
}

func TestTSFastifyAndHonoRoutesObjectsMountsAndRegisterSite(t *testing.T) {
	scan := scanTS(t, `
import Fastify from "fastify";
import { Hono } from "hono";
const f = Fastify();
f.get("/health", async () => ({}));
f.route({ method: "GET", url: "/a", handler: ha });
f.route({ method: ["PUT", "PATCH"], url: "/b", handler });
f.register(plugin, { prefix: "/v1" });
const h = new Hono();
h.get("/", (c) => c.text("hi"));
h.on(["GET", "POST"], "/multi", handler);
const books = new Hono();
books.get("/", home);
books.get("/:id", book);
h.route("/books", books);
`)
	want := []string{
		"GET /", "GET /a", "GET /books", "GET /books/:id", "GET /health",
		"GET /multi", "PATCH /b", "POST /multi", "PUT /b",
	}
	if got := tsFamilyNames(scan, FamilyRoute); !reflect.DeepEqual(got, want) {
		t.Fatalf("routes = %v, want %v", got, want)
	}
	wantSites := []string{tsRoutePrefixReason("/v1", true)}
	if got := tsFamilyReasons(scan, FamilyRoute); !reflect.DeepEqual(got, wantSites) {
		t.Fatalf("route sites = %v, want %v", got, wantSites)
	}
	if got := tsFamilyRecognised(scan, FamilyRoute); !reflect.DeepEqual(got, []string{"fastify", "hono"}) {
		t.Errorf("recognised = %v, want fastify and hono", got)
	}
}

func TestTSHonoExternalMountAndBasePathStayFailClosed(t *testing.T) {
	scan := scanTS(t, `
import { Hono } from "hono";
import books from "./books";
const app = new Hono();
app.route("/books", books);
const api = new Hono().basePath("/api");
api.get("/z", h);
`)
	if got := tsFamilyNames(scan, FamilyRoute); !reflect.DeepEqual(got, []string{"GET /api/z"}) {
		t.Fatalf("routes = %v, want GET /api/z", got)
	}
	if got := tsFamilyNames(scan, FamilyRoute); len(got) > 0 && strings.Contains(tsRouteDetail(scan, got[0]), tsRouteRelative) {
		t.Fatalf("literal basePath route should not be relative: %q", tsRouteDetail(scan, got[0]))
	}
	if !tsRouteHasReason(scan, tsRoutePrefixReason("/books", true)) {
		t.Fatalf("logical Hono mount site missing: %v", tsFamilyReasons(scan, FamilyRoute))
	}
}

func TestTSRawHTTPServersAreUnresolved(t *testing.T) {
	sources := []string{
		"import http from 'node:http';\nhttp.createServer((req, res) => res.end()).listen(1);",
		"const http = require('http');\nhttp.createServer(handler);",
		"import { createServer } from 'https';\ncreateServer(opts, handler);",
		"import * as http2 from 'node:http2';\nhttp2.createSecureServer(opts, h);",
		"require('http').createServer(h);",
		"Bun.serve({ fetch() {} });",
		"Deno.serve((req) => new Response());",
	}
	for _, source := range sources {
		scan := scanTS(t, source)
		if got := tsFamilyReasons(scan, FamilyRoute); !reflect.DeepEqual(got, []string{tsRouteRawServer}) {
			t.Errorf("sites for %q = %v, want raw server", source, got)
		}
		if got := tsFamilyNames(scan, FamilyRoute); len(got) != 0 {
			t.Errorf("raw server %q enumerated routes: %v", source, got)
		}
		if !scan.HasServer {
			t.Errorf("raw server %q was not marked as a server", source)
		}
	}
	net := scanTS(t, "import net from 'node:net'; net.createServer((c) => {});")
	if got := tsFamilyReasons(net, FamilyRoute); len(got) != 0 {
		t.Fatalf("net.createServer left route sites: %v", got)
	}
	framed := scanTS(t, `
import http from "http";
import express from "express";
const app = express();
app.get("/x", h);
http.createServer(app).listen(1);
`)
	if got := tsFamilyNames(framed, FamilyRoute); !reflect.DeepEqual(got, []string{"GET /x"}) {
		t.Fatalf("framework routes = %v", got)
	}
	if got := tsFamilyReasons(framed, FamilyRoute); len(got) != 0 {
		t.Fatalf("framework app on a raw server left sites: %v", got)
	}
}

func TestTSDynamicRoutesAndNonFrameworkReceivers(t *testing.T) {
	scan := scanTS(t, `
import express from "express";
import axios from "axios";
const app = express();
const map = new Map();
const lit = { get() {} };
const client = axios.create();
map.get("/m", fallback);
client.get("/users", cfg);
lit.get("/l", fallback);
app.get(path, handler);
app.get(`+"`"+`/v${v}/x`+"`"+`, handler);
app.get("/a" + suffix, handler);
app.get(["/ok", dynamic], handler);
app.get("/fine", handler);
`)
	want := []string{"GET /fine", "GET /ok"}
	if got := tsFamilyNames(scan, FamilyRoute); !reflect.DeepEqual(got, want) {
		t.Fatalf("routes = %v, want %v", got, want)
	}
	for i := 0; i < 4; i++ {
		if !tsRouteHasReason(scan, tsRouteNotLiteralPath) {
			t.Fatalf("missing computed path site: %v", tsFamilyReasons(scan, FamilyRoute))
		}
	}
	reasons := tsFamilyReasons(scan, FamilyRoute)
	count := 0
	for _, reason := range reasons {
		if reason == tsRouteNotLiteralPath {
			count++
		}
	}
	if count != 4 {
		t.Fatalf("computed path sites = %d (%v), want 4", count, reasons)
	}
}

func TestTSUnknownReceiverAndRareVerbSites(t *testing.T) {
	scan := scanTS(t, `
import express from "express";
export function mount(v1) {
  v1.get("/lit", handler);
  v1.get(path, (req, res) => res.end());
  v1.copy("/copy", handler);
  other.get(key, 0);
}
`)
	if got := tsFamilyNames(scan, FamilyRoute); !reflect.DeepEqual(got, []string{"GET /lit"}) {
		t.Fatalf("routes = %v, want GET /lit", got)
	}
	if got := tsRouteDetail(scan, "GET /lit"); !strings.Contains(got, tsRouteUnknownReceiver) || !strings.Contains(got, "handler") {
		t.Fatalf("unknown receiver detail = %q", got)
	}
	reasons := tsFamilyReasons(scan, FamilyRoute)
	if !tsRouteHasReason(scan, tsRouteNotLiteralPath) {
		t.Errorf("computed receiver path site missing: %v", reasons)
	}
	rare := "route-shaped call to .copy() on an object of unknown origin; only some frameworks declare COPY routes this way"
	if !tsRouteHasReason(scan, rare) {
		t.Errorf("rare verb site missing: %v", reasons)
	}
	countSite := "1 route(s) declared on an object whose origin is not known; they may not be routes"
	if !tsRouteHasReason(scan, countSite) {
		t.Errorf("unknown receiver count site missing: %v", reasons)
	}
}

func TestTSUnreadMountAndWildcardStayRelativeWithSites(t *testing.T) {
	scan := scanTS(t, `
import express from "express";
const app = express();
const router = express.Router();
router.get("/u", h);
app.use(PREFIX, router);
const wild = express.Router();
wild.get("*", h2);
app.use("/f", wild);
`)
	want := []string{"GET *", "GET /u"}
	if got := tsFamilyNames(scan, FamilyRoute); !reflect.DeepEqual(got, want) {
		t.Fatalf("routes = %v, want %v", got, want)
	}
	for _, name := range want {
		if got := tsRouteDetail(scan, name); !strings.Contains(got, tsRouteRelative) {
			t.Errorf("%s detail = %q, want relative", name, got)
		}
	}
	wantSites := []string{tsRoutePrefixReason("/f", true), tsRoutePrefixReason("", false)}
	if got := tsFamilyReasons(scan, FamilyRoute); !reflect.DeepEqual(got, wantSites) {
		t.Fatalf("sites = %v, want %v", got, wantSites)
	}
}

func TestTSExpressStaticAndUnreadRouterOptionsAreSites(t *testing.T) {
	scan := scanTS(t, `
import express from "express";
import Router from "@koa/router";
const app = express();
app.use(express.static("public"));
const k = new Router(options);
const s = new Router({ ...options });
`)
	if got := tsFamilyNames(scan, FamilyRoute); len(got) != 0 {
		t.Fatalf("static/options produced routes: %v", got)
	}
	reasons := tsFamilyReasons(scan, FamilyRoute)
	joined := strings.Join(reasons, " | ")
	for _, want := range []string{
		"files under \"public\" are served by express.static",
		"router options are not an object literal",
		"router options are spread from another object",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("sites %v missing %q", reasons, want)
		}
	}
}

func TestTSInlineTypeOnlyImportDoesNotActivateFramework(t *testing.T) {
	typeOnly := scanTS(t, `
import { type Request } from "express";
export function isHealth(req: Request) { return req.url === "/health"; }
`)
	if got := tsFamilyReasons(typeOnly, FamilyRoute); len(got) != 0 {
		t.Fatalf("type-only import left route sites: %v", got)
	}
	if typeOnly.HasServer {
		t.Fatal("type-only import was marked as a server")
	}
	runtime := scanTS(t, `
import { type Request, json } from "express";
export function isHealth(req: Request) { return req.url === "/health"; }
`)
	if !runtime.HasServer {
		t.Fatal("a runtime value import of express was not marked as a server")
	}
}

func TestBuildAssemblesTSRoutesAndExistingEnvSurface(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"fixture","type":"module"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	source := `
import { Hono } from "hono";
const app = new Hono();
const greeting = process.env.GREETING ?? "hi";
app.get("/ping", (c) => c.text(greeting));
`
	if err := os.WriteFile(filepath.Join(dir, "server.ts"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	ledger, err := Build(dir)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]Obligation{}
	for _, o := range ledger.Obligations {
		ids[o.ID] = o
	}
	if _, ok := ids["route:server.ts#GET /ping"]; !ok {
		t.Errorf("missing route obligation: %v", ledger.Obligations)
	}
	if _, ok := ids["env:GREETING"]; !ok {
		t.Errorf("missing env obligation: %v", ledger.Obligations)
	}
	reports := map[Family]FamilyReport{}
	for _, report := range ledger.Families {
		reports[report.Family] = report
	}
	if got := reports[FamilyRoute].Completeness; got != Enumerated {
		t.Errorf("route completeness = %s (%v), want enumerated", got, reports[FamilyRoute].Reason)
	}
	if got := reports[FamilyEnv].Completeness; got != Enumerated {
		t.Errorf("env completeness = %s (%v), want enumerated", got, reports[FamilyEnv].Reason)
	}
	detectors := strings.Join(reports[FamilyRoute].Detectors, ",")
	if !strings.Contains(detectors, "ts-surface") || !strings.Contains(detectors, "hono") {
		t.Errorf("route detectors = %v, want ts-surface and hono", reports[FamilyRoute].Detectors)
	}
}
