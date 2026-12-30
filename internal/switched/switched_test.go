package switched

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// crate makes a throwaway crate folder with the files `enable` insists on.
func crate(t *testing.T, unit string) (dir, path string) {
	t.Helper()
	root := t.TempDir()
	dir = filepath.Join(root, "port-rs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"index.cjs", "addon.node"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(""), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"unit":"`+unit+`","crate":"example.com/x/port-rs","exports":[{"name":"pad"},{"name":"count"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	src := "export function pad(t: string, w: number): string { return t }\nexport function count(t: string): number { return 0 }\n"
	path = filepath.Join(root, filepath.FromSlash(unit))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, path
}

func TestEnableThenDisableGivesTheOriginalBackByteForByte(t *testing.T) {
	dir, path := crate(t, "src/text.ts")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Enable(Options{CrateDir: dir, Unit: "src/text.ts", Crate: "x", Exports: []string{"pad", "count"}}); err != nil {
		t.Fatal(err)
	}
	on, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	block := string(on)
	for _, want := range []string{">>> golang-anything: port-rs is on", `callSync("pad"`, `callSync("count"`, "<<< golang-anything: port-rs"} {
		if !strings.Contains(block, want) {
			t.Errorf("the block is missing %q:\n%s", want, block)
		}
	}

	// Enabling twice adds one block, not two.
	if _, err := Enable(Options{CrateDir: dir, Unit: "src/text.ts", Crate: "x", Exports: []string{"pad", "count"}}); err != nil {
		t.Fatal(err)
	}
	twice, _ := os.ReadFile(path)
	if strings.Count(string(twice), ">>> golang-anything") != 1 {
		t.Errorf("the block landed twice:\n%s", twice)
	}

	// Disabling gives back exactly the bytes the file had.
	if _, removed, err := Disable(dir, "src/text.ts", "x"); err != nil || !removed {
		t.Fatalf("disable: removed=%v err=%v", removed, err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Errorf("not byte for byte:\nbefore=%q\nafter =%q", before, after)
	}
	// And a second disable has nothing to do.
	if _, removed, err := Disable(dir, "src/text.ts", "x"); err != nil || removed {
		t.Errorf("second disable: removed=%v err=%v", removed, err)
	}
}

func TestEnableRefusesAnUnknownExportAndAnUnbuiltCrate(t *testing.T) {
	dir, _ := crate(t, "src/text.ts")
	if _, err := Enable(Options{CrateDir: dir, Unit: "src/text.ts", Crate: "x", Exports: []string{"pad"}, Only: []string{"nope"}}); err == nil {
		t.Error("an unknown export must be refused, not silently skipped")
	}
	// A crate that was never bridged has no wrapper to call.
	empty := t.TempDir()
	if _, err := Enable(Options{CrateDir: empty, Unit: "src/text.ts", Crate: "x", Exports: []string{"pad"}}); err == nil {
		t.Error("an unbuilt crate must be refused")
	}
}

func TestOnlySwitchesTheNamedExports(t *testing.T) {
	dir, path := crate(t, "src/text.ts")
	if _, err := Enable(Options{CrateDir: dir, Unit: "src/text.ts", Crate: "x",
		Exports: []string{"pad", "count"}, Only: []string{"count"}}); err != nil {
		t.Fatal(err)
	}
	text, _ := os.ReadFile(path)
	if strings.Contains(string(text), `callSync("pad"`) {
		t.Errorf("--only count switched pad too:\n%s", text)
	}
	if !strings.Contains(string(text), `callSync("count"`) {
		t.Errorf("--only count did not switch count:\n%s", text)
	}
}

// The modern spelling is `export const f = () => …`, and a block that assigns to it throws
// "Assignment to constant variable" the moment the module loads. Enable has to loosen the declaration,
// and disable has to put the original text back exactly.
func TestAConstExportCanBeSwitchedAndRestored(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "uleb-go")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"index.cjs", "addon.node"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(""), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	manifest := `{"unit":"src/unit.ts","crate":"example.com/x/uleb-go","exports":[{"name":"read"}]}`
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	src := "// A const arrow, the way most TypeScript is written today.\nexport const read = (n: number): number => n\n"
	path := filepath.Join(root, "src", "unit.ts")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := Enable(Options{CrateDir: dir, Unit: "src/unit.ts", Exports: []string{"read"}}); err != nil {
		t.Fatal(err)
	}
	on, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(on), "export let read =") {
		t.Errorf("the declaration was not loosened, so the block cannot assign to it:\n%s", on)
	}
	if _, removed, err := Disable(dir, "src/unit.ts", ""); err != nil || !removed {
		t.Fatalf("disable: %v %v", err, removed)
	}
	off, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(off) != src {
		t.Errorf("disable did not restore the original:\nwant %q\ngot  %q", src, string(off))
	}
}

// A hand-edited block — the opening marker without its closing one — must not be removed silently, and
// must not take the code after it along. "Nothing to remove" would send a person looking in the wrong
// place.
func TestATruncatedBlockIsReportedNotRemoved(t *testing.T) {
	dir, path := crate(t, "src/unit.ts")
	if _, err := Enable(Options{CrateDir: dir, Unit: "src/unit.ts", Exports: []string{"pad"}}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(raw), "\n")
	var kept []string
	for _, line := range lines {
		if strings.HasPrefix(line, "// <<< golang-anything") {
			continue
		}
		kept = append(kept, line)
	}
	edited := strings.Join(kept, "\n") + "\nexport const after = 1\n"
	if err := os.WriteFile(path, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Disable(dir, "src/unit.ts", ""); err == nil {
		t.Fatal("a truncated block must be reported")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(after), "export const after = 1") {
		t.Errorf("the code after the block was taken with it:\n%s", after)
	}
}

// A unit written in a language with no block is refused, and refused before anything is written: the
// JavaScript block went into a .rs file, the run printed success, and the compiler found out later. The
// refusal is the only place that knows the difference between "switched on" and "no longer compiles".
func TestEnableRefusesAUnitWithNoTakeover(t *testing.T) {
	dir, path := crate(t, "src/text.c")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Enable(Options{CrateDir: dir, Unit: "src/text.c", Crate: "port-c", Exports: []string{"pad"}})
	if err == nil {
		t.Fatal("enable accepted a C unit")
	}
	if !strings.Contains(err.Error(), "no takeover") || !strings.Contains(err.Error(), "Ruby (.rb)") ||
		!strings.Contains(err.Error(), "Python (.py)") || !strings.Contains(err.Error(), "PHP (.php)") ||
		!strings.Contains(err.Error(), "C# (.cs)") ||
		!strings.Contains(err.Error(), "Java (.java)") ||
		!strings.Contains(err.Error(), "Kotlin (.kt)") ||
		!strings.Contains(err.Error(), "PowerShell (.ps1)") ||
		!strings.Contains(err.Error(), "Swift (.swift)") ||
		!strings.Contains(err.Error(), "Rust (.rs)") {
		t.Errorf("the refusal does not say what is supported: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Errorf("the refused enable wrote to the file anyway:\nwant %q\ngot  %q", before, after)
	}
}

// The languages that do have a block must keep working: a guard that refuses everything also passes the
// test above.
func TestEveryLanguageWithABlockIsAccepted(t *testing.T) {
	for _, unit := range []string{"src/a.ts", "src/a.tsx", "src/a.js", "src/a.jsx", "src/a.mjs", "src/a.cjs", "src/a.rb", "src/a.py", "src/a.php", "src/a.cs", "src/a.java", "src/a.kt", "src/a.ps1", "src/a.psm1", "src/a.swift", "src/a.rs"} {
		if _, ok := takeover(unit); !ok {
			t.Errorf("%s has a block but enable refuses it", unit)
		}
	}
	for _, unit := range []string{"src/a.go", "src/a.c", "src/a", "src/a.ts.bak", "src/a.pyi"} {
		if kind, ok := takeover(unit); ok {
			t.Errorf("%s has no block but enable calls it %q", unit, kind)
		}
	}
}

// TestEveryBlockIsRemovable covers the languages whose blocks rewrite the declaration (rename + wrapper, or redefine): the unit has to come back byte for byte, and the
// block has to be there in between. Smoke proves it end to end with a compiler; this proves the string surgery alone, which is where the renames live.
func TestEveryBlockIsRemovable(t *testing.T) {
	cases := []struct {
		unit    string
		source  string
		renames bool // the languages that rename the declaration and list it in the block
	}{
		{"src/a.rb", "class A\n  def self.pad(t)\n    t\n  end\nend\n", false},
		{"src/a.py", "def pad(t):\n    return t\n", false},
		{"src/a.php", "<?php\nfunction pad($t) { return $t; }\n", true},
		// The type is on two lines on purpose: with the closing brace at the end of a line of code the block's opening marker lands mid-line, and `enable` refuses that
		// shape (ROADMAP, 二之二) rather than write a block `disable` cannot find.
		{"src/a.cs", "public class A\n{\n    public static string pad(string t) { return t; }\n}\n", true},
		{"src/a.java", "public final class A\n{\n    public static String pad(String t) { return t; }\n}\n", true},
		{"src/a.kt", "fun pad(t: String): String = t\n", true},
		{"src/a.rs", "pub fn pad(t: i64) -> i64 { t }\n", true},
		{"src/a.ps1", "function Pad {\n  param([string]$T)\n  $T\n}\n", false},
		// A member of a Kotlin object is reached through the object, so the block has to land between its braces rather than after the last one in the file.
		{"src/Obj.kt", "object Obj {\n    fun pad(t: String): String = t\n}\n", true},
	}
	for _, c := range cases {
		t.Run(c.unit, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "crate")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			manifest := `{"unit":"` + c.unit + `","crate":"example.com/x/crate","exports":[{"name":"pad","returns":"string"}]}`
			if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
				t.Fatal(err)
			}
			// `enable` refuses a crate whose wrapper for that language was never generated; this test is about the block, so the wrappers are stubbed.
			for _, name := range []string{"index.cjs", "portctl", "port.rb", "port.py", "port.php", "Port.cs", "Port.java", "Port.kt", "port.ps1", "Port.swift"} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(""), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(root, filepath.FromSlash(c.unit))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(c.source), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := Enable(Options{CrateDir: dir, Unit: c.unit, Crate: "example.com/x/crate", Exports: []string{"pad"},
				Returns: map[string]string{"pad": "string"}, Params: map[string][]string{"pad": {"string"}}}); err != nil {
				t.Fatalf("enable: %v", err)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(after), ">>> golang-anything: crate") {
				t.Fatalf("no block:\n%s", after)
			}
			if got := strings.Contains(string(after), "golang-anything renamed"); got != c.renames {
				t.Errorf("rename list present = %v, want %v:\n%s", got, c.renames, after)
			}
			if _, _, err := Disable(dir, c.unit, "example.com/x/crate"); err != nil {
				t.Fatalf("disable: %v", err)
			}
			back, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(back) != c.source {
				t.Errorf("disable did not restore the original:\n got %q\nwant %q", back, c.source)
			}
		})
	}
}

// TestAOneLineTypeIsRefused covers the shape that would otherwise write a block `disable` cannot find: with the closing brace at the end of a line of code the markers land
// mid-line. Refusing is the honest half — `enable` used to write the block and report success.
func TestAOneLineTypeIsRefused(t *testing.T) {
	for _, c := range []struct{ unit, source string }{
		{"src/a.cs", "public class A { public static string pad(string t) { return t; } }\n"},
		{"src/a.java", "public final class A { public static String pad(String t) { return t; } }\n"},
	} {
		t.Run(c.unit, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "crate")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			manifest := `{"unit":"` + c.unit + `","crate":"example.com/x/crate","exports":[{"name":"pad","returns":"string"}]}`
			if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"Port.cs", "Port.java", "index.cjs", "portctl"} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(""), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(root, filepath.FromSlash(c.unit))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(c.source), 0o644); err != nil {
				t.Fatal(err)
			}
			before, _ := os.ReadFile(path)
			_, err := Enable(Options{CrateDir: dir, Unit: c.unit, Crate: "example.com/x/crate", Exports: []string{"pad"},
				Returns: map[string]string{"pad": "string"}, Params: map[string][]string{"pad": {"string"}}})
			if err == nil {
				t.Fatalf("enable accepted a one-line type")
			}
			if !strings.Contains(err.Error(), "closing brace is not on its own line") {
				t.Errorf("the refusal does not say what is wrong: %v", err)
			}
			after, _ := os.ReadFile(path)
			if string(after) != string(before) {
				t.Errorf("the file was touched before the refusal:\n got %q\nwant %q", after, before)
			}
		})
	}
}

// A PowerShell module exports its functions through Export-ModuleMember. Wrappers defined after that
// call are not exported, so enable puts the block before it; disable still restores the file byte for byte.
func TestPowerShellModuleTakesOverBeforeExportModuleMember(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "port-go")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"port.ps1", "portctl"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(""), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	source := "function Add([int]$A, [int]$B) { $A + $B }\n\nExport-ModuleMember -Function Add\n"
	path := filepath.Join(root, "Tools.psm1")
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Enable(Options{CrateDir: dir, Unit: "Tools.psm1", Exports: []string{"Add"}}); err != nil {
		t.Fatalf("enable module: %v", err)
	}
	on, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(on)
	block := strings.Index(text, "# >>> golang-anything: port-go is on")
	export := strings.Index(text, "Export-ModuleMember")
	if block < 0 || export < 0 || block > export {
		t.Fatalf("enable did not put the block before Export-ModuleMember:\n%s", text)
	}
	if !strings.Contains(text, "function Add { Invoke-GoPort \"Add\" $args }") {
		t.Errorf("module wrapper is missing:\n%s", text)
	}
	files, err := filepath.Glob(filepath.Join(root, ".golang-anything*"))
	if err != nil || len(files) != 0 {
		t.Errorf("enable left temporary files: %v", files)
	}
	if _, removed, err := Disable(dir, "Tools.psm1", ""); err != nil || !removed {
		t.Fatalf("disable module: removed=%v err=%v", removed, err)
	}
	off, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(off) != source {
		t.Fatalf("disable did not restore the module:\n%s", off)
	}
}
