package ts

import "testing"

func TestValidModuleBinding(t *testing.T) {
	if !ValidModuleBinding("foo_1") || ValidModuleBinding("class") || ValidModuleBinding("eval") || ValidModuleBinding("bad-name") {
		t.Fatal("binding validation")
	}
	r := ReExport{Kind: "all", From: "./a"}
	if r.From != "./a" {
		t.Fatal(r)
	}
}

func TestExportedFunctions(t *testing.T) {
	fns := ExportedFunctions("x.ts", "export function add(a: number, b: number): number { return a + b; }\n")
	if len(fns) != 1 || fns[0].Name != "add" || len(fns[0].Params) != 2 || fns[0].Returns != "number" {
		t.Fatalf("fns=%+v", fns)
	}
}

func TestExportedClasses(t *testing.T) {
	cs := ExportedClasses("x.ts", "export class Calc { static add(a: number, b: number): number { return a + b; } }\n")
	if len(cs) != 1 || cs[0].Name != "Calc" || len(cs[0].Methods) != 1 || cs[0].Methods[0].Name != "add" {
		t.Fatalf("cs=%+v", cs)
	}
}

func TestReexports(t *testing.T) {
	rs := Reexports("x.ts", "export * from './all';\nexport {a, b as c} from './named';\n")
	if len(rs) != 2 || rs[0].Kind != "all" || rs[0].From != "./all" || len(rs[1].Names) != 2 || rs[1].Names[1][1] != "c" {
		t.Fatalf("rs=%+v", rs)
	}
}

func TestLocalTypes(t *testing.T) {
	ts := LocalTypes("x.ts", "export type Id = string;\ninterface User { id: string; }\n")
	if len(ts) != 2 || ts[0].Name != "Id" || !ts[0].Alias || ts[1].Name != "User" {
		t.Fatalf("ts=%+v", ts)
	}
}

func TestIsCommonJS(t *testing.T) {
	if !IsCommonJS("x.js", "module.exports = { a: 1 };\n") || !IsCommonJS("x.js", "const x = require('x');\n") {
		t.Fatal("expected CommonJS")
	}
	if IsCommonJS("x.ts", "export function f() {}\n") || IsCommonJS("x.mjs", "module.exports = {}") {
		t.Fatal("unexpected CommonJS")
	}
}

func TestCommonJSLocals(t *testing.T) {
	got := CommonJSLocals("x.js", "const local = 1; exports.a = local; module.exports.b = local; module.exports = { c: local };\n")
	if len(got) != 3 || got[0][1] != "local" {
		t.Fatalf("got=%v", got)
	}
}

func TestExportLocals(t *testing.T) {
	got := ExportLocals("x.ts", "const a = 1; export { a as b };\nexport function f() {}\n")
	seen := map[string]bool{}
	for _, p := range got {
		seen[p[0]+":"+p[1]] = true
	}
	if !seen["b:a"] || !seen["f:f"] {
		t.Fatalf("got=%v", got)
	}
}
