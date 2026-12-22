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
