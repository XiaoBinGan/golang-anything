//go:build cgo

package ts

import (
	"encoding/json"
	"strings"
	"testing"
)

func fnNamed(t *testing.T, fns []ExportedFn, name string) ExportedFn {
	t.Helper()
	for _, f := range fns {
		if f.Name == name {
			return f
		}
	}
	t.Fatalf("function %q not found in %v", name, exportedNames(fns))
	return ExportedFn{}
}

func TestObservedEffectsMetadata(t *testing.T) {
	found := ExportedFunctions("e.ts", `export function fill(o: {n: number}) { o.n = 99 }
export function mutate(a: number[]): number { a.push(1); return a.length }
export function log(s: string): string { console.log(s); return s }
export const quiet = (s: string) => { void s }
export const arrow = (s: string) => s.length
export function pure(a: number[]): number[] { const b = [...a]; b.sort(); return b }
`)
	fill := fnNamed(t, found, "fill")
	if fill.Returns != "void" || len(fill.Mutates) != 1 || fill.Mutates[0] != "o" || fill.Blocker != "" {
		t.Fatalf("fill=%+v", fill)
	}
	mutate := fnNamed(t, found, "mutate")
	if mutate.Blocker != "" || len(mutate.Mutates) != 1 || mutate.Mutates[0] != "a" || mutate.Returns != "number" {
		t.Fatalf("mutate=%+v", mutate)
	}
	log := fnNamed(t, found, "log")
	if log.Blocker != "" || !log.Prints {
		t.Fatalf("log=%+v", log)
	}
	if pure := fnNamed(t, found, "pure"); len(pure.Mutates) != 0 || pure.Blocker != "" {
		t.Fatalf("pure=%+v", pure)
	}
	if quiet := fnNamed(t, found, "quiet"); quiet.Returns != "void" {
		t.Fatalf("quiet=%+v", quiet)
	}
	if arrow := fnNamed(t, found, "arrow"); arrow.Returns != "unknown" {
		t.Fatalf("arrow=%+v", arrow)
	}
}

func TestObservedEffectsDirect(t *testing.T) {
	params := []Param{{Name: "a", Type: "number[]"}, {Name: "s", Type: "string"}}
	mutates, prints := ObservedEffects(params, "function f(a, s) { a.push(1); console.log(s) }")
	if len(mutates) != 1 || mutates[0] != "a" || !prints {
		t.Fatalf("mutates=%v prints=%v", mutates, prints)
	}
	mutates, prints = ObservedEffects(params, "function f(a, s) { console.log('a.push(1)'); return s }")
	if len(mutates) != 0 || !prints {
		t.Fatalf("string text was treated as code: mutates=%v prints=%v", mutates, prints)
	}
	mutates, prints = ObservedEffects(params, "function f(a, s) { return `${process.env.HOME}/${s}` }")
	if len(mutates) != 0 || prints {
		t.Fatalf("mutates=%v prints=%v", mutates, prints)
	}
}

func TestEffectBlockersForStateAndOutput(t *testing.T) {
	found := ExportedFunctions("a.js", `export function home(x) { return process.env.HOME + x }
export function now() { return Date.now() }
export function later(x) { return Date.now() + x }
export function warn(x) { console.warn(x); return x }
export function okay(process) { return process.env.HOME }
export function osRead() { return os.tmpdir() }
export function osShadow(os) { return os.tmpdir() }
`)
	home := fnNamed(t, found, "home")
	if !strings.HasPrefix(home.Blocker, "reads the environment (`process.env`)") {
		t.Fatalf("home=%+v", home)
	}
	now := fnNamed(t, found, "now")
	if !strings.HasPrefix(now.Blocker, "takes nothing and reads the clock") {
		t.Fatalf("now=%+v", now)
	}
	if later := fnNamed(t, found, "later"); later.Blocker != "" {
		t.Fatalf("later=%+v", later)
	}
	warn := fnNamed(t, found, "warn")
	if !strings.HasPrefix(warn.Blocker, "prints (`console.warn`)") || warn.Prints {
		t.Fatalf("warn=%+v", warn)
	}
	if okay := fnNamed(t, found, "okay"); okay.Blocker != "" {
		t.Fatalf("okay=%+v", okay)
	}
	if osRead := fnNamed(t, found, "osRead"); !strings.HasPrefix(osRead.Blocker, "reads the environment (`os.tmpdir`)") {
		t.Fatalf("osRead=%+v", osRead)
	}
	if osShadow := fnNamed(t, found, "osShadow"); osShadow.Blocker != "" {
		t.Fatalf("osShadow=%+v", osShadow)
	}
}

// Upstream keeps an export that returns nothing and has no observed effect, because a port
// that does nothing would match a recording that compares only return values. Printing to
// standard output and changing an argument are observed, so those void functions still bridge.
func TestVoidExportsWithoutObservedEffectsAreKept(t *testing.T) {
	found := ExportedFunctions("m.ts", `export function sortInPlace(xs: number[]): void { xs.sort((a, b) => a - b) }
export function fill(o: { n: number }) { o.n = 99 }
export function shout(s: string): string { console.log(s); return s.toUpperCase() }
export function grow(xs: number[]): number { xs.push(1); return xs.length }
export function warn(s: string): string { console.error(s); return s }
export function quiet(s: string): void { void s }
export function say(s: string): void { console.log(s) }
export function quietAsync(): Promise<void> {}
export function total(xs: number[]): number { let t = 0; for (const x of xs) t += x; return t }
`)
	for _, name := range []string{"sortInPlace", "fill", "shout", "grow", "say", "total"} {
		if fn := fnNamed(t, found, name); fn.Blocker != "" {
			t.Fatalf("%s should bridge, blocker=%q mutates=%v prints=%v", name, fn.Blocker, fn.Mutates, fn.Prints)
		}
	}
	if warn := fnNamed(t, found, "warn"); !strings.HasPrefix(warn.Blocker, "prints (`console.error`)") {
		t.Fatalf("warn=%+v", warn)
	}
	for _, name := range []string{"quiet", "quietAsync"} {
		if fn := fnNamed(t, found, name); !strings.HasPrefix(fn.Blocker, "returns nothing:") {
			t.Fatalf("%s should stay for returning nothing: %+v", name, fn)
		}
	}
}

func TestParameterFunctionCallsBlockUnguardedExport(t *testing.T) {
	found := ExportedFunctions("a.ts", `export function direct(plugin) { return plugin(1) }
export function handed(fn) { return [1].map(fn) }
export function typed(f: (x: number) => number): number { return f(1) }
`)
	direct := fnNamed(t, found, "direct")
	if !strings.Contains(direct.Blocker, "calls its parameter `plugin`") {
		t.Fatalf("direct=%+v", direct)
	}
	handed := fnNamed(t, found, "handed")
	if !strings.Contains(handed.Blocker, "hands its parameter `fn`") {
		t.Fatalf("handed=%+v", handed)
	}
	if typed := fnNamed(t, found, "typed"); typed.Blocker != "" {
		t.Fatalf("typed=%+v", typed)
	}
}

func TestClassMethodAndConstructorEffects(t *testing.T) {
	classes := ExportedClasses("c.ts", `export class Sorter { run(a: number[]): number { a.sort(); return a[0] } }
export class Quiet { run(a: number[]): number { return a.length } }
export class Writer { constructor() { console.warn('x') } }
export class Stdout { constructor() { console.log('x') } }
export class Logger { run() { console.log('x') } }
`)
	by := func(name string) ExportedClass {
		for _, c := range classes {
			if c.Name == name {
				return c
			}
		}
		t.Fatalf("class %q not found", name)
		return ExportedClass{}
	}
	if m := by("Sorter").Methods[0]; !strings.Contains(m.Blocker, "mutates its argument `a`") {
		t.Fatalf("Sorter=%+v", by("Sorter"))
	}
	if c := by("Quiet"); c.Blocker != "" || c.Methods[0].Blocker != "" {
		t.Fatalf("Quiet=%+v", c)
	}
	if c := by("Writer"); !strings.Contains(c.Blocker, "constructor: prints (`console.warn`)") {
		t.Fatalf("Writer=%+v", c)
	}
	if c := by("Stdout"); c.Blocker != "" {
		t.Fatalf("constructor stdout should not block the class: %+v", c)
	}
	if m := by("Logger").Methods[0]; !strings.Contains(m.Blocker, "prints (`console.log`)") {
		t.Fatalf("Logger=%+v", by("Logger"))
	}
}

func TestConstructorStdoutTracking(t *testing.T) {
	with := classesWithStdoutImpl("a.ts", `export class Direct { constructor() { console.log(1) } }
export class Param { constructor(x = console.log(1)) {} }
export class Field { value = console.info(1) }
export class Static { static value = console.log(1) }
export class Quiet { constructor() { console.warn(1) } }
`)
	want := map[string]uint32{"Direct": 1, "Param": 2, "Field": 3}
	for _, c := range with {
		line, ok := want[c.Class.Name]
		if !ok {
			if c.Stdout != nil {
				t.Fatalf("%s unexpectedly has constructor stdout %d", c.Class.Name, *c.Stdout)
			}
			continue
		}
		if c.Stdout == nil || *c.Stdout != line {
			t.Fatalf("%s stdout=%v want %d", c.Class.Name, c.Stdout, line)
		}
	}
}

func TestProcessEmitWarningAliases(t *testing.T) {
	cases := []struct{ imports, call string }{
		{"import { emitWarning } from 'node:process';", "emitWarning('old')"},
		{"import { emitWarning as warn } from 'process';", "warn('old')"},
		{"import proc from 'process';", "proc.emitWarning('old')"},
		{"import * as proc from 'node:process';", "proc.emitWarning('old')"},
		{"const { emitWarning: warn } = process;", "warn('old')"},
		{"export const { emitWarning } = process;", "emitWarning('old')"},
		{"const { emitWarning } = require('process');", "emitWarning('old')"},
		{"const proc = require('node:process');", "proc.emitWarning('old')"},
	}
	for _, tc := range cases {
		source := tc.imports + "\nexport function old(n: number): number {\n  " + tc.call + ";\n  return n;\n}\n" +
			"export const plain = (n: number): number => n;\n"
		found := ExportedFunctions("a.ts", source)
		old := fnNamed(t, found, "old")
		if old.Blocker != "" {
			t.Fatalf("%s: old blocker=%q", source, old.Blocker)
		}
		if len(old.Warnings) != 1 || old.Warnings[0] != NodeEmitsWarning {
			t.Fatalf("%s: warnings=%v", source, old.Warnings)
		}
		if plain := fnNamed(t, found, "plain"); len(plain.Warnings) != 0 {
			t.Fatalf("%s: plain warnings=%v", source, plain.Warnings)
		}
	}
	for _, source := range []string{
		"import { emitWarning } from './mine';\nexport function f(n: number): number {\n  emitWarning('x');\n  return n;\n}\n",
		"const { emitWarning } = require('./mine');\nexport function f(n: number): number {\n  emitWarning('x');\n  return n;\n}\n",
		"export function f(n: number): number {\n  emitWarning('x');\n  return n;\n}\n",
		"import type { emitWarning } from 'process';\nexport function f(n: number): number {\n  emitWarning('x');\n  return n;\n}\n",
	} {
		found := ExportedFunctions("a.ts", source)
		if len(found[0].Warnings) != 0 {
			t.Fatalf("%s: warnings=%v", source, found[0].Warnings)
		}
	}
}

func TestRestCopiesAndDestructuredWrites(t *testing.T) {
	fns := ExportedFunctions("rest.ts", `
export function own({...copy}: {n:number}): number { copy.n = 7; return copy.n }
export const array = ([...copy]: number[]) => { copy.push(1); copy[0] = 2; return copy }
export function nested({...copy}: any) { copy.obj.n = 7; return copy }
export const indexed = ([...copy]: any[]) => { copy[0].n = 7; return copy }
export function shared({obj}: any) { obj.n = 7; return obj }
`)
	for _, name := range []string{"own", "array"} {
		if fn := fnNamed(t, fns, name); len(fn.Mutates) != 0 {
			t.Fatalf("%s=%+v", name, fn)
		}
	}
	for _, name := range []string{"nested", "indexed", "shared"} {
		if fn := fnNamed(t, fns, name); len(fn.Mutates) != 1 || fn.Mutates[0] != "arg0" {
			t.Fatalf("%s=%+v", name, fn)
		}
	}

	found := ExportedFunctions("a.ts", `
export function update({process}: {process: {argv0: string}}): number {
    process.argv0 = "new"; return 1;
}
export const edit = (x: number[], {payload: {item: process, other}}: any): number => {
    other.push(2); process.argv0 = "new"; x.push(1); return 2;
};
`)
	if len(found[0].Mutates) != 1 || found[0].Mutates[0] != "arg0" {
		t.Fatalf("update=%+v", found[0])
	}
	if len(found[1].Mutates) != 2 || found[1].Mutates[0] != "x" || found[1].Mutates[1] != "arg1" {
		t.Fatalf("edit=%+v", found[1])
	}
}

func TestCommonJSExportsCarryEffects(t *testing.T) {
	found := ExportedFunctions("a.js", `function fill(o) { o.n = 1 }
function log(s) { console.log(s); return s }
function own(s) { return this.size(s) }
module.exports = fill;
module.exports.log = log;
module.exports.own = own;
`)
	fill := fnNamed(t, found, "default")
	if !fill.WholeModule || len(fill.Mutates) != 1 || fill.Mutates[0] != "o" || fill.Blocker != "" {
		t.Fatalf("fill=%+v", fill)
	}
	log := fnNamed(t, found, "log")
	if log.WholeModule || !log.Prints || log.Blocker != "" {
		t.Fatalf("log=%+v", log)
	}
	if own := fnNamed(t, found, "own"); !strings.Contains(own.Blocker, "`this`") {
		t.Fatalf("own=%+v", own)
	}
}

func TestDestructuringShadowsProcessByBinding(t *testing.T) {
	found := ExportedFunctions("a.ts", `
export function label({process}: {process: {argv0: string}}): string { return process.argv0 }
export const local = ({item: process}: {item: {argv0: string}}): string => process.argv0
export const globalRead = ({process: item}: {process: string}): string => process.argv0
`)
	if f := fnNamed(t, found, "label"); f.Params[0].Name != "arg0" || f.Blocker != "" {
		t.Fatalf("label=%+v", f)
	}
	if f := fnNamed(t, found, "local"); f.Blocker != "" {
		t.Fatalf("local=%+v", f)
	}
	if f := fnNamed(t, found, "globalRead"); !strings.Contains(f.Blocker, "environment") {
		t.Fatalf("globalRead=%+v", f)
	}
}

func TestDeclareFieldsDoNotHideConstructorMutations(t *testing.T) {
	classes := ExportedClasses("a.ts", "export class Cache { declare value: number; constructor(a: number[]) { a.push(1) } read(): number { return 0 } }")
	if !strings.Contains(classes[0].Blocker, "constructor") || !strings.Contains(classes[0].Blocker, "mutates") {
		t.Fatalf("Cache=%+v", classes[0])
	}
	classes = ExportedClasses("a.ts", "export class Cache {\n  declare hidden: string\n  constructor(seed: string) {}\n  read(): string { return '' }\n}\n")
	if classes[0].Blocker != "" || len(classes[0].Methods) != 1 {
		t.Fatalf("Cache=%+v", classes[0])
	}
}

func TestEffectFieldsAreExportedMetadata(t *testing.T) {
	fn := ExportedFn{Name: "f", Mutates: []string{"a"}, Prints: true, Calls: []string{"helper"}, Warnings: []string{"warn"}}
	raw, err := json.Marshal(fn)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, `"mutates":["a"]`) || !strings.Contains(text, `"prints":true`) {
		t.Fatalf("effect metadata missing: %s", text)
	}
	if strings.Contains(text, "calls") || strings.Contains(text, "warn") {
		t.Fatalf("bridge-only metadata leaked into the plan schema: %s", text)
	}
}
