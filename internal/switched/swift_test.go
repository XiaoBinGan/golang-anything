package switched

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSwiftEnableWrapsTopLevelAndDisableRestores(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "crate")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Port.swift", "portctl"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(""), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	unit := filepath.Join(root, "lib.swift")
	original := "public func twice(_ n: Int) -> Int { return n * 2 }\n"
	if err := os.WriteFile(unit, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := Options{
		CrateDir: dir,
		Unit:     "lib.swift",
		Crate:    "example.com/x/crate",
		Exports:  []string{"twice"},
		Params:   map[string][]string{"twice": {"int"}},
		Returns:  map[string]string{"twice": "int"},
	}
	if _, err := Enable(opts); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	raw, err := os.ReadFile(unit)
	if err != nil {
		t.Fatal(err)
	}
	got := string(raw)
	for _, want := range []string{
		"public func __go_anything_original_twice(_ n: Int) -> Int",
		`Port.call("twice", [n])`,
		"public func twice(_ n: Int) -> Int",
		"return Int(s)!",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("enabled file does not contain %q:\n%s", want, got)
		}
	}
	if _, _, err := Disable(dir, "lib.swift", "example.com/x/crate"); err != nil {
		t.Fatalf("Disable: %v", err)
	}
	raw, _ = os.ReadFile(unit)
	if string(raw) != original {
		t.Errorf("disable did not restore the file:\n%s", raw)
	}
}

func TestSwiftEnableWrapsStaticMemberInsideItsType(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "crate")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Port.swift", "portctl"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(""), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	unit := filepath.Join(root, "math.swift")
	original := "public struct Math {\n    public static func add(a: Int, b: Int) -> Int { return a + b }\n}\n"
	if err := os.WriteFile(unit, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := Options{
		CrateDir: dir, Unit: "math.swift", Crate: "example.com/x/crate", Exports: []string{"add"},
		Params: map[string][]string{"add": {"int", "int"}}, Returns: map[string]string{"add": "int"},
	}
	if _, err := Enable(opts); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	raw, _ := os.ReadFile(unit)
	got := string(raw)
	for _, want := range []string{
		"public static func __go_anything_original_add(a: Int, b: Int) -> Int",
		`Port.call("add", [a, b])`,
		"public static func add(a: Int, b: Int) -> Int",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("enabled file does not contain %q:\n%s", want, got)
		}
	}
	// The block has to land inside the struct's braces, not after them.
	if strings.Index(got, "// >>> golang-anything") < strings.Index(got, "public struct Math {") ||
		strings.LastIndex(got, "// <<< golang-anything") > strings.LastIndex(got, "}") {
		t.Errorf("the block is not inside the struct:\n%s", got)
	}
	if _, _, err := Disable(dir, "math.swift", "example.com/x/crate"); err != nil {
		t.Fatalf("Disable: %v", err)
	}
	raw, _ = os.ReadFile(unit)
	if string(raw) != original {
		t.Errorf("disable did not restore the file:\n%s", raw)
	}
}

func TestSwiftEnableRefusesDefaultedParameters(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "crate")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Port.swift", "portctl"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(""), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	unit := filepath.Join(root, "pad.swift")
	src := "public func pad(text s: String, width w: Int = 3) -> String { return s }\n"
	if err := os.WriteFile(unit, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Enable(Options{
		CrateDir: dir, Unit: "pad.swift", Crate: "example.com/x/crate", Exports: []string{"pad"},
		Params: map[string][]string{"pad": {"String", "int"}}, Returns: map[string]string{"pad": "String"},
	})
	if err == nil || !strings.Contains(err.Error(), "defaulted signature") {
		t.Fatalf("Enable on a defaulted parameter: %v", err)
	}
	raw, _ := os.ReadFile(unit)
	if string(raw) != src {
		t.Errorf("a refused enable changed the file:\n%s", raw)
	}
}
