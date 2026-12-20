//go:build cgo

package ts

import "testing"

func TestLuaExportsReadsTopLevelFunctions(t *testing.T) {
	src := []byte("local function add(a, b)\n  return a + b\nend\nfunction greet(name, times)\n  return name .. times\nend\nlocal helper = function(x) return x end\nfunction M.mul(x, y) return x*y end\n")
	f, err := ParseSource(src, Lua, "lib.lua")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Fns) != 2 {
		t.Fatalf("Lua exports = %d, want 2: %+v", len(f.Fns), f.Fns)
	}
	if f.Fns[0].Name != "add" || len(f.Fns[0].Params) != 2 || f.Fns[0].Params[0].Type != "any" {
		t.Errorf("first Lua export = %+v", f.Fns[0])
	}
	if f.Fns[1].Name != "greet" || len(f.Fns[1].Params) != 2 {
		t.Errorf("second Lua export = %+v", f.Fns[1])
	}
}
