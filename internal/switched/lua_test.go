package switched

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLuaEnableAndDisableAreByteIdentical(t *testing.T) {
	root := t.TempDir()
	crate := filepath.Join(root, "go-ports", "lua")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"port.lua", "portctl"} {
		if err := os.WriteFile(filepath.Join(crate, name), []byte("-- stub\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(root, "src", "text.lua")
	before := "local function twice(n)\n  return n * 2\nend\n"
	if err := os.WriteFile(unit, []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Enable(Options{CrateDir: crate, Unit: "src/text.lua", Crate: "lua", Exports: []string{"twice"}}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(unit)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "_go_port_call") || !strings.Contains(string(raw), "port.lua") {
		t.Fatalf("Lua enable block missing:\n%s", raw)
	}
	if _, removed, err := Disable(crate, "src/text.lua", "lua"); err != nil || !removed {
		t.Fatalf("Disable: removed=%v err=%v", removed, err)
	}
	after, _ := os.ReadFile(unit)
	if string(after) != before {
		t.Fatalf("disable was not byte-identical:\n%s", after)
	}
}
