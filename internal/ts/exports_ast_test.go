//go:build cgo

package ts

import "testing"

func exportedNames(fns []ExportedFn) []string {
	out := make([]string, 0, len(fns))
	for _, fn := range fns {
		out = append(out, fn.Name)
	}
	return out
}

func hasNames(got []string, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestExportedFunctionsAST(t *testing.T) {
	src := `export function score(query: string, text: string): number { return 1 }
export const words = (text: string, ...extra: string[]): string[] => []
export async function load(path?: string, strict = false): Promise<void> {}
function hidden(a) { return a }
export const value = 1
export default function slugify(s: string): string { return s }
export { hidden as listed, value }
`
	fns := ExportedFunctions("a.ts", src)
	if got := exportedNames(fns); !hasNames(got, "score", "words", "load", "default", "listed") {
		t.Fatalf("names=%v", got)
	}
	if fns[0].Params[1].Type != "string" || fns[0].Returns != "number" {
		t.Fatalf("score=%+v", fns[0])
	}
	if !fns[1].Params[1].Rest || fns[1].Params[1].Type != "string[]" || fns[1].Blocker != "takes a rest parameter" {
		t.Fatalf("words=%+v", fns[1])
	}
	if !fns[2].IsAsync || !fns[2].Params[0].Optional || fns[2].Params[1].Type != "boolean" || !fns[2].Params[1].Optional || fns[2].Params[1].Default != "false" {
		t.Fatalf("load=%+v", fns[2])
	}
	if fns[3].Name != "default" || fns[3].Returns != "string" {
		t.Fatalf("default=%+v", fns[3])
	}
	if fns[4].Name != "listed" || len(fns[4].Params) != 1 || fns[4].Params[0].Type != "unknown" || fns[4].Returns != "unknown" {
		t.Fatalf("listed=%+v", fns[4])
	}
}

func TestExportedDefaultArrowAndTypeMetadata(t *testing.T) {
	src := `export default (s: string): number => s.length
export function isErr<T extends object>(e: unknown): boolean { return e instanceof Error }
export const plain = (instanceofCount: number): number => instanceofCount
`
	fns := ExportedFunctions("a.ts", src)
	if got := exportedNames(fns); !hasNames(got, "default", "isErr", "plain") {
		t.Fatalf("names=%v", got)
	}
	if fns[0].Params[0].Type != "string" || fns[0].Returns != "number" {
		t.Fatalf("default=%+v", fns[0])
	}
	if len(fns[1].TypeParams) != 1 || fns[1].TypeParams[0] != "T extends object" || !fns[1].UsesInstanceof {
		t.Fatalf("isErr=%+v", fns[1])
	}
	if fns[2].UsesInstanceof {
		t.Fatalf("plain=%+v", fns[2])
	}
}

func TestDeclaredFunctionsKeepsOverloadSignatures(t *testing.T) {
	src := `export function pick(value: string): string;
export function pick(value: number): number;
export function pick(value: any): any { return value }
export default function f(a: string): string;
export default function f(a: number): number;
export default function f(a: any): any { return a }
`
	if got := exportedNames(ExportedFunctions("a.ts", src)); !hasNames(got, "pick", "default") {
		t.Fatalf("exported=%v", got)
	}
	declared := DeclaredFunctions("a.ts", src)
	if got := exportedNames(declared); !hasNames(got, "pick", "pick", "default", "default") {
		t.Fatalf("declared=%v", got)
	}
	if declared[1].Returns != "number" || declared[3].Returns != "number" {
		t.Fatalf("declared=%+v", declared)
	}
}

func TestExportedFunctionJSDocAndReturns(t *testing.T) {
	src := `/**
 * @param {string} s
 * @returns {number}
 */
export function size(s) { return s.length }
/** @param {...string} parts */
export const join = (...parts) => parts.join('')
export function step(n = -1, delta = -0.5, bias = +2, ok = true, name = "x") { return n + delta + bias }
export function quiet(s: string) {}
export const arrow = (s: string) => s.length
`
	fns := ExportedFunctions("a.js", src)
	if len(fns) != 5 {
		t.Fatalf("fns=%+v", fns)
	}
	if fns[0].Params[0].Type != "string" || fns[0].Returns != "number" {
		t.Fatalf("size=%+v", fns[0])
	}
	if !fns[1].Params[0].Rest || fns[1].Params[0].Type != "(string)[]" || !fns[1].Params[0].Optional {
		t.Fatalf("join=%+v", fns[1])
	}
	for i, want := range []string{"number", "number", "number", "boolean", "string"} {
		if fns[2].Params[i].Type != want || !fns[2].Params[i].Optional {
			t.Fatalf("step param %d=%+v", i, fns[2].Params)
		}
	}
	if fns[3].Returns != "void" || fns[4].Returns != "unknown" {
		t.Fatalf("returns quiet=%q arrow=%q", fns[3].Returns, fns[4].Returns)
	}
}

func TestExportedClassesAST(t *testing.T) {
	src := `export class Counter {
  private lines: string[] = []
  #seen = 0
  constructor(initial: string, private readonly sep = '\n') {}
  add(text: string): number { return 1 }
  private hidden(): void {}
  values(): string[] { return [] }
}
export class Box extends Counter { get size(): number { return 1 } static of(): Box { return new Box('') } }
export class Point { x = 1
  constructor(public y: number) {}
  clone(): Point { return this }
}
`
	cs := ExportedClasses("a.ts", src)
	if len(cs) != 3 {
		t.Fatalf("classes=%+v", cs)
	}
	counter := cs[0]
	if counter.Name != "Counter" || counter.Blocker != "" || len(counter.Constructor) != 2 || len(counter.Methods) != 2 {
		t.Fatalf("counter=%+v", counter)
	}
	if counter.Methods[0].Name != "add" || counter.Methods[0].Returns != "number" || counter.Methods[1].Name != "values" {
		t.Fatalf("counter methods=%+v", counter.Methods)
	}
	box := cs[1]
	if box.Blocker == "" || !containsAll(box.Blocker, "extends", "accessor", "static") || len(box.Methods) != 0 {
		t.Fatalf("box=%+v", box)
	}
	point := cs[2]
	if !containsAll(point.Blocker, "public field `x`", "parameter properties", "returns an instance") {
		t.Fatalf("point=%+v", point)
	}
	if len(point.Methods) != 1 || point.Methods[0].Name != "clone" {
		t.Fatalf("point methods=%+v", point.Methods)
	}
}

func containsAll(s string, parts ...string) bool {
	for _, part := range parts {
		found := false
		for i := 0; i+len(part) <= len(s); i++ {
			if s[i:i+len(part)] == part {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func TestExportedClassListsAliasesAndDefaults(t *testing.T) {
	src := `export { Local as Meter, type Private };
class Local { read(): number { return 1 } }
class Private {}
class Point { clone(): Point { return new Point() } }
class Hidden {}
export type { Hidden };
export { Point as Vector, Point };
export { Hidden as Other } from './other';
export class Direct { ping() {} }
export { Direct as Alias, Direct as Other };
`
	cs := ExportedClasses("api.ts", src)
	if len(cs) != 6 {
		t.Fatalf("classes=%+v", cs)
	}
	by := map[string]ExportedClass{}
	for _, c := range cs {
		by[c.Name] = c
	}
	if by["Meter"].Line != 2 || len(by["Meter"].Methods) != 1 || by["Meter"].Methods[0].Returns != "number" || by["Meter"].Blocker != "" {
		t.Fatalf("meter=%+v", by["Meter"])
	}
	for _, name := range []string{"Point", "Vector"} {
		if !containsAll(by[name].Blocker, "returns an instance") {
			t.Fatalf("%s=%+v", name, by[name])
		}
	}
	if !containsAll(by["Direct"].Blocker, "multiple export names share one constructor") ||
		by["Direct"].Blocker != by["Alias"].Blocker || by["Direct"].Blocker != by["Other"].Blocker {
		t.Fatalf("direct=%+v alias=%+v other=%+v", by["Direct"], by["Alias"], by["Other"])
	}
	if len(by["Direct"].Methods) != len(by["Alias"].Methods) {
		t.Fatalf("direct methods=%v alias methods=%v", by["Direct"].Methods, by["Alias"].Methods)
	}
}

func TestExportedClassJSDocAndConstructorParams(t *testing.T) {
	src := `class Spherical {
  /** @param {number} [radius=1] */
  constructor(radius = 1, enabled = false) {}
  /** @param {number} value
   * @return {Spherical} The same instance. */
  set(value) { this.radius = value; return this; }
}
export { Spherical as Coordinates };
`
	cs := ExportedClasses("coords.js", src)
	if len(cs) != 1 || cs[0].Name != "Coordinates" || len(cs[0].Constructor) != 2 {
		t.Fatalf("classes=%+v", cs)
	}
	if cs[0].Constructor[0].Type != "number" || !cs[0].Constructor[0].Optional || cs[0].Constructor[1].Type != "boolean" {
		t.Fatalf("constructor=%+v", cs[0].Constructor)
	}
	if cs[0].Methods[0].Params[0].Type != "number" || cs[0].Methods[0].Returns != "Spherical" ||
		!containsAll(cs[0].Blocker, "returns an instance") {
		t.Fatalf("class=%+v", cs[0])
	}
}

func TestReexportsAST(t *testing.T) {
	src := `import { a as b } from './a'
import type { T } from './t'
export * from './all'
export * as ns from './ns'
export { x, y as z } from './xy'
export type { U } from './u'
export { b, T }
`
	got := Reexports("index.ts", src)
	want := []ReExport{
		{Kind: "all", From: "./all"},
		{Kind: "named", From: "./xy", Names: [][2]string{{"x", "x"}, {"y", "z"}}},
		{Kind: "named", From: "./a", Names: [][2]string{{"a", "b"}}},
	}
	if len(got) != len(want) {
		t.Fatalf("got=%+v", got)
	}
	for i := range want {
		if got[i].Kind != want[i].Kind || got[i].From != want[i].From || len(got[i].Names) != len(want[i].Names) {
			t.Fatalf("got=%+v want=%+v", got, want)
		}
		for j := range want[i].Names {
			if got[i].Names[j] != want[i].Names[j] {
				t.Fatalf("got=%+v want=%+v", got, want)
			}
		}
	}
}

func TestLocalTypesAST(t *testing.T) {
	src := `export interface LineIndex { readonly line: (n: number) => string }
type Id = string
export type Box<T> = { value: T }
`
	types := LocalTypes("a.ts", src)
	if len(types) != 3 || types[0].Name != "LineIndex" || types[1].Name != "Id" || types[2].Name != "Box" {
		t.Fatalf("types=%+v", types)
	}
	if !containsAll(types[0].Text, "interface LineIndex", "=>") || types[0].Alias {
		t.Fatalf("interface=%+v", types[0])
	}
	if types[1].Text != "string" || !types[1].Alias {
		t.Fatalf("id=%+v", types[1])
	}
	if types[2].Text != "{ value: T }" || types[2].Alias {
		t.Fatalf("box=%+v", types[2])
	}
}

func TestCommonJSDetectionAndLocalsAST(t *testing.T) {
	if !IsCommonJS("a.js", "module.exports = { a: 1 };") || !IsCommonJS("a.js", `exports["a"] = 1;`) {
		t.Fatal("expected CommonJS")
	}
	for _, src := range []string{`const x = require('x');`, `foo.exports = {};`, `export function f() {}`, `const x = { exports: 1 };`} {
		if IsCommonJS("a.js", src) {
			t.Fatalf("unexpected CommonJS: %s", src)
		}
	}
	got := CommonJSLocals("a.js", "const local = 1; exports.a = local; module.exports.b = local;\n")
	if len(got) != 2 || got[0] != [2]string{"a", "local"} || got[1] != [2]string{"b", "local"} {
		t.Fatalf("locals=%v", got)
	}
	got = CommonJSLocals("a.js", "const local = 1; exports.a = local; module.exports = { c: local };\n")
	if len(got) != 1 || got[0] != [2]string{"c", "local"} {
		t.Fatalf("locals=%v", got)
	}
}

func TestExportLocalsAST(t *testing.T) {
	src := `const a = 1
export { a as b, type T }
export function f() {}
export default function g() {}
exports.c = a
`
	got := ExportLocals("a.ts", src)
	pairs := map[[2]string]bool{}
	for _, p := range got {
		pairs[p] = true
	}
	for _, want := range [][2]string{{"b", "a"}, {"f", "f"}, {"default", "g"}, {"c", "a"}} {
		if !pairs[want] {
			t.Fatalf("missing %v in %v", want, got)
		}
	}
	if pairs[[2]string{"T", "T"}] {
		t.Fatalf("type-only export leaked: %v", got)
	}
}

func TestCommonJSFunctionsAST(t *testing.T) {
	cases := []struct {
		src   string
		names []string
	}{
		{"function slug(s) { return s }\nmodule.exports = slug;\n", []string{"default"}},
		{"module.exports = function (s) { return s }\n", []string{"default"}},
		{"module.exports = (s) => s\n", []string{"default"}},
		{"exports.two = function (s) { return s }\nexports.three = (s) => s\n", []string{"two", "three"}},
		{"module.exports.x = (s) => s\n", []string{"x"}},
		{`exports["y"] = (s) => s` + "\n", []string{"y"}},
		{"module.exports = { a: (s) => s, b(s) { return s }, 'c': function (s) { return s } }\n", []string{"a", "b", "c"}},
		{"function slug(s) { return s }\nexports = module.exports = slug\nexports.other = (s) => s\n", []string{"default", "other"}},
		{"function slug(s) { return s }\nexports.default = slug\n", []string{"default"}},
		{"function which(s) { return s }\nconst sync = (s) => s\nwhich.sync = sync\nmodule.exports = which\nwhich.other = (s) => s\nwhich.prototype = {}\n", []string{"default", "sync", "other"}},
		{"const a = (s) => s\nconst api = { a, b(s) { return s } }\napi.c = (s) => s\nmodule.exports = api\n", []string{"a", "b", "c"}},
		{"const env = (s) => s\nmodule.exports = env\nmodule.exports.default = env\n", []string{"default"}},
		{"const f = (s) => s\nmodule.exports = Object.assign(f, { g: f })\n", nil},
		{"exports.a = (s) => s\nexports.a = (s) => s + 1\n", []string{"a"}},
		{"exports.gone = (s) => s\nmodule.exports = (s) => s\n", []string{"default"}},
		{"exports.gone = (s) => s\nmodule.exports = make((s) => s)\n", nil},
		{"module.exports = (s) => s\nexports.lost = (s) => s\nmodule.exports.kept = (s) => s\n", []string{"default", "kept"}},
		{"module.exports = (s) => s\nexports = module.exports\nexports.back = (s) => s\n", []string{"default", "back"}},
		{"module.exports = {}\nmodule.exports = exports\nexports.a = (s) => s\n", []string{"a"}},
		{"exports = exports\nexports.a = (s) => s\n", []string{"a"}},
		{"module.exports = Object.assign(exports, {})\nexports.a = (s) => s\n", []string{"a"}},
		{"exports.a = (s) => s\nmodule.exports = Object.assign(exports, { b: 1 })\n", []string{"a"}},
		{"const lib = require('lib')\nmodule.exports = lib\nexports.n = 1\n", nil},
		{"module.exports = { get a() { return 1 }, ...rest, b: 1 }\n", nil},
	}
	for _, tc := range cases {
		fns := ExportedFunctions("a.js", tc.src)
		got := exportedNames(fns)
		if !hasNames(got, tc.names...) {
			t.Errorf("source:\n%s\ngot %v want %v", tc.src, got, tc.names)
		}
	}
}

func TestCommonJSFunctionMetadataAST(t *testing.T) {
	src := `"use strict";
async function lintText(args, text) { return text }
const width = (text) => text.length
function helper() {}
const value = 1
module.exports = { lintText, getWidth: width, value, other: () => 1 };
module.exports.helper = helper;
`
	fns := ExportedFunctions("a.js", src)
	if got := exportedNames(fns); !hasNames(got, "lintText", "getWidth", "other", "helper") {
		t.Fatalf("names=%v", got)
	}
	if !fns[0].IsAsync || len(fns[0].Params) != 2 || fns[0].WholeModule {
		t.Fatalf("lintText=%+v", fns[0])
	}
	if fns[1].Name != "getWidth" {
		t.Fatalf("getWidth=%+v", fns[1])
	}
	if fns[2].WholeModule || fns[3].WholeModule {
		t.Fatalf("named exports marked whole: %+v", fns)
	}

	fns = ExportedFunctions("b.js", "function f(a) {}\nexports.f = f;\n")
	if len(fns) != 1 || fns[0].Name != "f" || fns[0].WholeModule {
		t.Fatalf("f=%+v", fns)
	}
	if got := ExportedFunctions("c.js", "function f() {}\nfoo.exports = { f };\n"); len(got) != 0 {
		t.Fatalf("foo.exports=%+v", got)
	}

	fns = ExportedFunctions("a.js", `/**
 * @param {string} s
 * @returns {number}
 */
exports.size = function (s) { return s.length }
exports.own = function () { return this.size('a') }
exports.inner = function (s) { return [s].map(function () { return this }) }
function Old(x) { this.x = x }
exports.Old = Old
`)
	if len(fns) != 4 {
		t.Fatalf("fns=%+v", fns)
	}
	if fns[0].Params[0].Type != "string" || fns[0].Returns != "number" || fns[0].Line != 5 {
		t.Fatalf("size=%+v", fns[0])
	}
	for _, name := range []string{"own", "Old"} {
		for _, fn := range fns {
			if fn.Name == name && (fn.Blocker == "" || !containsAll(fn.Blocker, "`this`")) {
				t.Fatalf("%s blocker=%q", name, fn.Blocker)
			}
		}
	}
	for _, fn := range fns {
		if fn.Name == "inner" && fn.Blocker != "" {
			t.Fatalf("inner blocker=%q", fn.Blocker)
		}
	}
}

func TestCommonJSLastWriteWinsAST(t *testing.T) {
	for _, tc := range []struct {
		src   string
		arity int
	}{
		{"const api = {}\napi.f = () => 1\nmodule.exports = api\nmodule.exports.f = (a, b) => a\n", 2},
		{"const api = {}\nmodule.exports = api\nmodule.exports.f = (a, b) => a\napi.f = () => 1\n", 0},
	} {
		fns := ExportedFunctions("a.js", tc.src)
		if len(fns) != 1 || fns[0].Name != "f" || len(fns[0].Params) != tc.arity {
			t.Fatalf("source:\n%s\nfns=%+v", tc.src, fns)
		}
	}
}

func TestExportedClassComputedAndJSConstructorFields(t *testing.T) {
	src := `class Backend { constructor(input) { if (input) this.gl = input.gl } }
class Dynamic { constructor(key) { this[key] = 1 } }
class Counter { #n; constructor() { this.#n = 1; function nested() { this.x = 2 } } }
class Computed { [key]() {} static #hidden() {} }
export { Backend, Dynamic, Counter, Computed };
`
	cs := ExportedClasses("fields.js", src)
	if len(cs) != 4 {
		t.Fatalf("classes=%+v", cs)
	}
	by := map[string]ExportedClass{}
	for _, c := range cs {
		by[c.Name] = c
	}
	if by["Backend"].Blocker != "public field `gl`" {
		t.Fatalf("backend=%+v", by["Backend"])
	}
	if by["Dynamic"].Blocker != "computed public field" {
		t.Fatalf("dynamic=%+v", by["Dynamic"])
	}
	if by["Counter"].Blocker != "" {
		t.Fatalf("counter=%+v", by["Counter"])
	}
	if by["Computed"].Blocker != "computed method name" || len(by["Computed"].Methods) != 0 {
		t.Fatalf("computed=%+v", by["Computed"])
	}
}
