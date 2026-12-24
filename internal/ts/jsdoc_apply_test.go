//go:build cgo

package ts

import (
	"os"
	"path/filepath"
	"testing"
)

func TestApplyDeclarationsFillsJavaScriptSignatures(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("add.d.ts", "export function add(a: number, b?: number): number\nexport function overloaded(a: string): string\nexport function overloaded(a: number): number\n")
	write("fallback.d.ts", "export function fromFallback(a: boolean): string\n")
	fns := []ExportedFn{
		{Name: "add", Params: []Param{{Name: "a", Type: "unknown"}, {Name: "b", Type: "number"}}, Returns: "unknown"},
		{Name: "overloaded", Params: []Param{{Name: "a", Type: "unknown"}}, Returns: "unknown"},
		{Name: "fromFallback", Params: []Param{{Name: "a", Type: "unknown"}}, Returns: "unknown"},
	}
	ApplyDeclarations(root, "add.js", fns)
	if fns[0].Params[0].Type != "number" || fns[0].Params[1].Type != "number" || !fns[0].Params[1].Optional || fns[0].Returns != "number" {
		t.Fatalf("declarations not applied: %+v", fns[0])
	}
	if fns[1].Params[0].Type != "unknown" || fns[1].Returns != "unknown" {
		t.Fatalf("ambiguous overload changed the signature: %+v", fns[1])
	}
	if fns[2].Returns != "unknown" {
		t.Fatalf("missing declaration changed the signature: %+v", fns[2])
	}

	write("add.d.mts", "export function add(a: string): string\n")
	apply := []ExportedFn{{Name: "add", Params: []Param{{Name: "a", Type: "unknown"}}, Returns: "unknown"}}
	ApplyDeclarations(root, "add.mjs", apply)
	if apply[0].Params[0].Type != "string" || apply[0].Returns != "string" {
		t.Fatalf("mjs should prefer .d.mts: %+v", apply[0])
	}
}
