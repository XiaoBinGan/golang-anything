package ts

import (
	"reflect"
	"testing"
)

func riskLines(f FileFacts, kind string) []uint32 { return f.Risks[kind] }

func TestScanImportsTypeOnlyAndReexports(t *testing.T) {
	f := Scan("a.ts", `import { readFile } from 'node:fs'
import type { X } from './types'
import type * as ns from 'node:fs'
export * from './util.js'
export type { C } from './r'
import { type Y, z } from './m'
export { a as b } from './q'
`)
	want := []struct {
		spec     string
		typeOnly bool
	}{
		{"node:fs", false}, {"./types", true}, {"node:fs", true}, {"./util.js", false},
		{"./r", true}, {"./m", false}, {"./q", false},
	}
	if len(f.Imports) != len(want) {
		t.Fatalf("imports=%+v", f.Imports)
	}
	for i, w := range want {
		if f.Imports[i].Specifier != w.spec || f.Imports[i].TypeOnly != w.typeOnly {
			t.Fatalf("import %d = %+v, want %+v", i, f.Imports[i], w)
		}
	}
	if len(f.Platforms) != 1 || f.Platforms[0] != PlatformNode {
		t.Fatalf("platforms=%v (type-only imports must not pin node)", f.Platforms)
	}
	if f.ParseErrors != 0 {
		t.Fatalf("parse errors=%d", f.ParseErrors)
	}
}

func TestScanDynamicImportsAndRequire(t *testing.T) {
	f := Scan("a.js", "const a = import('./a.js')\nconst b = require('node:fs')\nconst c = import(name)\n")
	if len(f.Imports) != 2 || !f.Imports[0].Dynamic || f.Imports[0].Specifier != "./a.js" || !f.Imports[1].Dynamic || f.Imports[1].Specifier != "node:fs" {
		t.Fatalf("imports=%+v", f.Imports)
	}
	if _, ok := f.Risks[riskDynamicCode]; !ok {
		t.Fatalf("computed import must raise dynamic-code: %+v", f.Risks)
	}
	if len(f.Platforms) != 1 || f.Platforms[0] != PlatformNode {
		t.Fatalf("platforms=%v", f.Platforms)
	}
}

func TestScanPlatformsFromGlobalsAndShadowing(t *testing.T) {
	local := "export const label = (process: {argv0: string}) => process.argv0;\nfunction f({process}) { return () => process.cwd() + process.uptime() }"
	f := Scan("index.ts", local)
	if len(f.Platforms) != 0 {
		t.Fatalf("platforms=%v", f.Platforms)
	}
	if len(f.Risks[riskSharedState]) != 0 || len(f.Risks[riskClockAndRandom]) != 0 {
		t.Fatalf("risks=%+v", f.Risks)
	}
	f = Scan("index.ts", local+"\nexport const g = () => process.argv0;")
	if !reflect.DeepEqual(f.Risks[riskSharedState], []uint32{3}) {
		t.Fatalf("shared-state=%v risks=%+v", f.Risks[riskSharedState], f.Risks)
	}

	f = Scan("index.ts", "function f(os) { return os.platform() }")
	if len(f.Risks[riskSharedState]) != 0 {
		t.Fatalf("os parameter leaked: %+v", f.Risks)
	}
	f = Scan("index.ts", "function f(os) { return os.platform() }\nos.platform()")
	if !reflect.DeepEqual(f.Risks[riskSharedState], []uint32{2}) {
		t.Fatalf("shared-state=%v", f.Risks[riskSharedState])
	}

	f = Scan("x.ts", "window.location\nexport const b = Buffer.from('x')\n")
	if !reflect.DeepEqual(f.Platforms, []Platform{PlatformNode, PlatformBrowser}) {
		t.Fatalf("platforms=%v", f.Platforms)
	}
}

func TestScanLoopsCountsEveryForm(t *testing.T) {
	f := Scan("x.ts", "for (let i=0;i<1;i++) {}\nwhile (false) {}\ndo {} while (false)\nfor (const x of xs) {}\nfor (const k in obj) {}\n")
	if f.Loops != 5 {
		t.Fatalf("loops=%d f=%+v", f.Loops, f)
	}
	if !reflect.DeepEqual(f.Risks[riskOrderedCollections], []uint32{5}) {
		t.Fatalf("ordered=%v risks=%+v", f.Risks[riskOrderedCollections], f.Risks)
	}
}

func TestScanRuntimeAPIRisks(t *testing.T) {
	f := Scan("t.ts", `const seg = new Intl.Segmenter('und', { granularity: 'word' })
export const same = (a: string, b: string) => a.localeCompare(b) === 0
export const nfc = (s: string) => s.normalize('NFC')
import * as path from 'node:path'
export const p = (s: string) => path.normalize(s)
export const ms = (s: string) => Date.parse(s)
export const d = (s: string) => new Date(s)
export const epoch = () => new Date(0)
export const before = () => new Date(-1)
export const host = (u: string) => new URL(u).host
export const b = (s: string) => atob(s)
export const t = (b: Uint8Array) => new TextDecoder().decode(b)
export const price = (n: number) => n.toLocaleString('de-DE')
export const day = (d: Date) => d.toLocaleDateString('en-US')
export const hour = (d: Date) => d.toLocaleTimeString()
`)
	if got := riskLines(f, riskIntl); !reflect.DeepEqual(got, []uint32{1, 2, 3, 13, 14, 15}) {
		t.Fatalf("intl=%v risks=%+v", got, f.Risks)
	}
	if got := riskLines(f, riskDateParsing); !reflect.DeepEqual(got, []uint32{6, 7}) {
		t.Fatalf("date-parsing=%v risks=%+v", got, f.Risks)
	}
	if got := riskLines(f, riskWebApis); !reflect.DeepEqual(got, []uint32{10, 11, 12}) {
		t.Fatalf("web-apis=%v risks=%+v", got, f.Risks)
	}
}

func TestScanNumericRisks(t *testing.T) {
	f := Scan("ms.ts", `const re = /^(\d+) *(secs?|ms)$/i
export const r = (x: number) => Math.round(x)
export const f = (x: number) => x.toFixed(2)
export const i = (s: string) => Number.parseInt(s, 10)
export const p = (s: string) => Number.parseFloat(s)
export const inv = (x: number) => ~x
export function mask(x: number) { x &= 0xff; x >>>= 1; return x }
`)
	if got := riskLines(f, riskRegexSyntax); !reflect.DeepEqual(got, []uint32{1}) {
		t.Fatalf("regex-syntax=%v", got)
	}
	if got := riskLines(f, riskNumberSemantics); !reflect.DeepEqual(got, []uint32{2, 3, 4, 5, 6, 7, 7}) {
		t.Fatalf("number-semantics=%v risks=%+v", got, f.Risks)
	}
}

func TestScanCommonTraps(t *testing.T) {
	traps := []struct {
		code string
		risk string
	}{
		{`export const a = (xs: number[]) => xs.sort()`, riskOrderedCollections},
		{`export const a = (s: string) => s.split('')`, riskStringOffsets},
		{`export const a = (x: any, y: any) => x == y`, riskDynamicTyping},
		{`export const a = (d: Date) => d.getDay()`, riskDateParsing},
		{`export const a = (y: number) => new Date(y, 1, 2)`, riskDateParsing},
		{`export const a = (x: number) => Math.sin(x) + Math.pow(x, 0.3)`, riskNumberSemantics},
		{`export const a = (n: number) => n.toString(2)`, riskNumberSemantics},
		{`export const a = (n: number) => n.toPrecision(3)`, riskNumberSemantics},
		{`export const a = () => process.env.HOME`, riskSharedState},
		{`export const a = () => os.homedir()`, riskSharedState},
		{`export const a = () => os.cpus().length`, riskSharedState},
		{`export const a = () => os.availableParallelism()`, riskSharedState},
		{`export const a = () => process.platform`, riskSharedState},
		{`export const a = () => process.memoryUsage().rss`, riskSharedState},
		{`export const a = () => process.cwd()`, riskSharedState},
		{`export const a = (p: string) => path.resolve(p)`, riskSharedState},
		{`export const a = (p: string) => path.posix.resolve(p)`, riskSharedState},
		{`export const a = (p: string) => path.win32.resolve(p)`, riskSharedState},
		{`export const a = () => process.pid`, riskSharedState},
		{`export const a = () => process.argv0`, riskSharedState},
		{`export const a = () => process.getuid()`, riskSharedState},
		{`export const a = () => process.hrtime()`, riskClockAndRandom},
		{`export const a = () => process.hrtime.bigint()`, riskClockAndRandom},
		{`export const a = () => process.uptime()`, riskClockAndRandom},
		{`export const a = () => crypto.randomInt(6)`, riskClockAndRandom},
		{`export const a = () => crypto.randomBytes(4)`, riskClockAndRandom},
		{`let counter = 0
export const a = () => ++counter`, riskSharedState},
		{`let total = 0
export function add(n: number) { total += n; return total }`, riskSharedState},
		{`export const a = () => { throw new Error('x') }`, riskExceptions},
		{`export async function a() { await f() }`, riskAsync},
		{`export function* a() { yield 1 }`, riskGenerators},
		{`export class A extends B {}`, riskClassInheritance},
		{`export const a = Symbol('x')`, riskReflection},
		{`export const a = (f: (x: number) => void) => f(1)`, riskCallbacks},
		{`const re = new RegExp(input)`, riskDynamicRegex},
		{`const re = new RegExp('(?<=a)b')`, riskRegexSyntax},
		{`export const a = (o: object) => JSON.parse(JSON.stringify(o))`, riskJson},
	}
	for _, trap := range traps {
		f := Scan("t.ts", trap.code)
		if len(f.Risks[trap.risk]) == 0 {
			t.Errorf("%s: missing %s in %+v", trap.code, trap.risk, f.Risks)
		}
	}
	for _, code := range []string{
		`export const a = (xs: number[]) => xs.sort((p, q) => p - q)`,
		`export const a = (x: number, y: number) => x === y`,
		"const k = 1\nexport const a = () => k",
		`export const a = (n: number) => n.toString()`,
		`export const a = (h: Registry) => h.process.getuid()`,
	} {
		if f := Scan("t.ts", code); len(f.Risks) != 0 {
			t.Errorf("%s: unexpected risks %+v", code, f.Risks)
		}
	}
}

func TestScanModuleStateDestructured(t *testing.T) {
	for _, source := range []string{
		"let { count } = { count: 0 }\nexport function bump() { count++ }\n",
		"let [first] = [0]\nexport function next() { return ++first }\n",
		"export let { total } = { total: 0 }\nexport const add = (n: number) => (total += n)\n",
	} {
		f := Scan("t.ts", source)
		if got := riskLines(f, riskSharedState); !reflect.DeepEqual(got, []uint32{2}) {
			t.Errorf("%s: shared-state=%v risks=%+v", source, got, f.Risks)
		}
	}
}

func decodedOf(source string) []Decoded { return Scan("t.ts", source).Decoded }

func TestScanDecodedParamsPort(t *testing.T) {
	source := `export function payloadDate(raw: string): string | null {
  try {
    const at = JSON.parse(Buffer.from(raw, "base64url").toString("utf8")).at;
    const ms = Date.parse(at);
    return Number.isFinite(ms) ? new Date(ms).toISOString() : null;
  } catch { return null; }
}
`
	got := decodedOf(source)
	want := []Decoded{{Function: "payloadDate", Param: "raw", Call: `JSON.parse(Buffer.from(raw, "base64url").toString("utf8"))`, Line: 3}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("decoded=%+v want=%+v", got, want)
	}
	got = decodedOf("export const f = (raw: string) => JSON.parse(atob(raw))\n")
	if len(got) != 1 || got[0].Function != "f" || got[0].Param != "raw" || got[0].Call != "JSON.parse(atob(raw))" || got[0].Line != 1 {
		t.Fatalf("decoded=%+v", got)
	}
}

func TestScanDecodedDecodersAndAliases(t *testing.T) {
	for _, tc := range []struct {
		code string
		call string
	}{
		{"JSON.parse(s)", "JSON.parse(s)"},
		{"atob(s)", "atob(s)"},
		{"Buffer.from(s, 'base64')", "Buffer.from(s, 'base64')"},
		{"Buffer.from(s, 'hex')", "Buffer.from(s, 'hex')"},
		{"decodeURIComponent(s)", "decodeURIComponent(s)"},
		{"new URLSearchParams(s)", "new URLSearchParams(s)"},
	} {
		direct := "export function f(s: string) { return " + tc.code + " }"
		got := decodedOf(direct)
		if len(got) != 1 || got[0].Function != "f" || got[0].Param != "s" || got[0].Call != tc.call || got[0].Line != 1 {
			t.Errorf("%s: decoded=%+v", direct, got)
		}
		local := "export function f(raw: string) {\n  const s = raw.trim()\n  return " + tc.code + "\n}"
		got = decodedOf(local)
		if len(got) != 1 || got[0].Function != "f" || got[0].Param != "raw" || got[0].Call != tc.call || got[0].Line != 3 {
			t.Errorf("%s: decoded=%+v", local, got)
		}
	}
	got := decodedOf("function g(q: string) { return new URLSearchParams(q).get('a') }\nexport { g as query }")
	want := []Decoded{{Function: "query", Param: "q", Call: "new URLSearchParams(q)", Line: 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("alias export decoded=%+v", got)
	}
}

func TestScanDecodedNegatives(t *testing.T) {
	for _, code := range []string{
		`export function f(o: object) { return JSON.stringify(o) }`,
		`export const f = (s: string) => JSON.stringify({ s })`,
		`export function f(s: string) { return Buffer.from(s, 'utf8') }`,
		`export function f(s: string) { return Buffer.from(s) }`,
		`export function f(s: string) { return JSON.parse('{}') }`,
		`function f(s: string) { return JSON.parse(s) }`,
		`export function f(raw: string) { const a = raw.trim(); const b = a + '}'; return JSON.parse(b) }`,
	} {
		if got := decodedOf(code); len(got) != 0 {
			t.Errorf("%s: unexpected decoded=%+v", code, got)
		}
	}
}

func TestScanLocCommentsAndParseErrors(t *testing.T) {
	source := "/**\n * Counts words.\n *\n * @param s the text\n */\n// a note\n// another\nexport function f(s: string) {\n  return s.length\n}\n"
	f := Scan("src/f.ts", source)
	if f.LOC != 3 || f.ParseErrors != 0 {
		t.Fatalf("loc=%d parseErrors=%d", f.LOC, f.ParseErrors)
	}
	broken := Scan("x.ts", "const a = process.env.HOME\nexport function broken( {\n")
	if broken.ParseErrors == 0 {
		t.Fatalf("parse errors not reported: %+v", broken)
	}
	if !reflect.DeepEqual(riskLines(broken, riskSharedState), []uint32{1}) {
		t.Fatalf("facts should survive a parse error: %+v", broken.Risks)
	}
}

func TestPlatformOfSubpaths(t *testing.T) {
	for _, spec := range []string{"stream/web", "util/types", "dns/promises", "fs/promises", "node:fs/promises", "tls", "http2", "querystring", "string_decoder", "wasi"} {
		if p, ok := PlatformOf(spec); !ok || p != PlatformNode {
			t.Errorf("%s: p=%v ok=%v", spec, p, ok)
		}
	}
	for _, spec := range []string{"react/jsx-runtime", "@scope/pkg/sub", "path-to-regexp", "left-pad", "svelte/store"} {
		if p, ok := PlatformOf(spec); ok {
			t.Errorf("%s: unexpected platform %v", spec, p)
		}
	}
	if p, ok := PlatformOf("vscode"); !ok || p != PlatformEditor {
		t.Fatalf("vscode: p=%v ok=%v", p, ok)
	}
}

func TestScanSingleArrowParamAndDefaultParam(t *testing.T) {
	if got := decodedOf("export const f = raw => JSON.parse(raw)\n"); len(got) != 1 || got[0].Param != "raw" || got[0].Function != "f" {
		t.Fatalf("single arrow param decoded=%+v", got)
	}
	if got := decodedOf("export function f(raw = 'x') { return JSON.parse(raw) }\n"); len(got) != 0 {
		t.Fatalf("default param must be skipped like an assignment pattern: %+v", got)
	}
	if got := decodedOf("export function f(raw?: string) { return JSON.parse(raw) }\n"); len(got) != 1 || got[0].Param != "raw" {
		t.Fatalf("optional simple param decoded=%+v", got)
	}
	f := Scan("x.ts", "export const f = process => process.argv0\n")
	if len(f.Platforms) != 0 || len(f.Risks[riskSharedState]) != 0 {
		t.Fatalf("single arrow param should shadow process: %+v", f)
	}
}
