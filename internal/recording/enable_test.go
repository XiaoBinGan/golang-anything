package recording

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/switched"
)

func testEnableBlock(tool, owner, line string) string {
	return "// >>> " + tool + ": " + owner + " is on. `" + tool + " disable` removes this block.\n" +
		line + "\n// <<< " + tool + ": " + owner + "\n"
}

func TestStripEnableBlocksRemovesBlocksAndRestoresRenamedDeclarations(t *testing.T) {
	original := "export function pad(x: number) { return x }\n"
	text := original + testEnableBlock("golang-anything", "demo", "import './from-block'") +
		testEnableBlock("rust-anything", "other", "const switched = true")
	if got := StripEnableBlocks(text); got != original {
		t.Fatalf("strip = %q, want %q", got, original)
	}

	originalPhp := "<?php\nfunction pad($x) { return $x; }\n"
	enabled := strings.Replace(originalPhp, "function pad(", "function __go_anything_original_pad(", 1) +
		"// >>> golang-anything: demo is on. `golang-anything disable` removes this block.\n" +
		"// golang-anything renamed: pad\n" +
		"// <<< golang-anything: demo\n"
	if got := StripEnableBlocks(enabled); got != originalPhp {
		t.Fatalf("renamed declaration was not restored:\n%q\nwant %q", got, originalPhp)
	}

	broken := original + "// >>> golang-anything: demo is on. no closing marker\nconst x = 1\n"
	if got := StripEnableBlocks(broken); got != broken {
		t.Fatalf("truncated block was changed: %q", got)
	}
}

func TestOriginalTextWithShiftCountsRemovedEnableLines(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.ts")
	original := "line one\nline two\n"
	enabled := original + "// >>> golang-anything: demo is on. `golang-anything disable` removes this block.\n" +
		"const switched = 1\n// <<< golang-anything: demo\n"
	writeTestFile(t, path, enabled)
	text, shift, ok := OriginalTextWithShift(path)
	if !ok {
		t.Fatal("OriginalTextWithShift could not read the source")
	}
	if text != original {
		t.Fatalf("text = %q, want %q", text, original)
	}
	if shift != 3 {
		t.Fatalf("shift = %d, want 3", shift)
	}
	if got, ok := OriginalText(path); !ok || got != original {
		t.Fatalf("OriginalText = %q, %v; want %q", got, ok, original)
	}
}

func TestSnapshotAndImportsIgnoreAnEnableBlock(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "src", "a.ts"), "import { d } from './dep'\nexport const a = d\n")
	writeTestFile(t, filepath.Join(root, "src", "dep.ts"), "export const d = 1\n")
	writeTestFile(t, filepath.Join(root, "src", "from-block.ts"), "export const fake = 1\n")
	before, err := SnapshotFiles(root, []string{"src/a.ts", "src/dep.ts"})
	if err != nil {
		t.Fatalf("SnapshotFiles: %v", err)
	}
	original, _ := os.ReadFile(filepath.Join(root, "src", "a.ts"))
	enabled := string(original) + testEnableBlock("golang-anything", "demo", "import { fake } from './from-block'")
	writeTestFile(t, filepath.Join(root, "src", "a.ts"), enabled)

	after, err := SnapshotFiles(root, []string{"src/a.ts", "src/dep.ts"})
	if err != nil {
		t.Fatalf("SnapshotFiles with enabled block: %v", err)
	}
	if after.Hash != before.Hash || after.Files != before.Files || after.Digests["src/a.ts"] != before.Digests["src/a.ts"] {
		t.Fatalf("enable block changed the snapshot:\nbefore=%#v\nafter=%#v", before, after)
	}
	if got := ImportedClosure(root, []string{"src/a.ts"}, LangTS); len(got) != 2 || got[0] != "src/a.ts" || got[1] != "src/dep.ts" {
		t.Fatalf("enable block import entered the closure: %#v", got)
	}
}

func TestSnapshotIsStableAcrossARealSwitchedEnable(t *testing.T) {
	root := t.TempDir()
	crate := filepath.Join(root, "demo")
	writeTestFile(t, filepath.Join(crate, "golang-anything.json"),
		`{"unit":"src/a.ts","crate":"example.com/demo","exports":[{"name":"pad"}]}`)
	writeTestFile(t, filepath.Join(crate, "index.cjs"), "")
	writeTestFile(t, filepath.Join(crate, "addon.node"), "")
	unit := filepath.Join(root, "src", "a.ts")
	writeTestFile(t, unit, "export function pad(x: number): number { return x }\n")
	before, err := SnapshotFiles(root, []string{"src/a.ts"})
	if err != nil {
		t.Fatalf("SnapshotFiles before enable: %v", err)
	}
	if _, err := switched.Enable(switched.Options{
		CrateDir: crate, Unit: "src/a.ts", Crate: "demo", Exports: []string{"pad"},
	}); err != nil {
		t.Fatalf("switched.Enable: %v", err)
	}
	if on, err := switched.IsOn(crate, "src/a.ts", "demo"); err != nil || !on {
		t.Fatalf("enable block did not land: on=%v err=%v", on, err)
	}
	after, err := SnapshotFiles(root, []string{"src/a.ts"})
	if err != nil {
		t.Fatalf("SnapshotFiles after enable: %v", err)
	}
	if after.Hash != before.Hash || after.Digests["src/a.ts"] != before.Digests["src/a.ts"] {
		t.Fatalf("a real enable block changed the original snapshot:\nbefore=%#v\nafter=%#v", before, after)
	}
	if text, ok := OriginalText(unit); !ok || text != "export function pad(x: number): number { return x }\n" {
		t.Fatalf("OriginalText did not strip the real block: %q, %v", text, ok)
	}
}

func TestOriginalBytesKeepsUTF16ByteOrderAndStripsBlocks(t *testing.T) {
	dir := t.TempDir()
	original := "hello\n"
	enabled := original + testEnableBlock("golang-anything", "demo", "const switched = 1")
	path := filepath.Join(dir, "source.ps1")
	raw := encodeUTF16BOM([]byte{0xff, 0xfe}, enabled)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatalf("write UTF-16 source: %v", err)
	}
	got, err := originalBytes(path)
	if err != nil {
		t.Fatalf("originalBytes: %v", err)
	}
	want := encodeUTF16BOM([]byte{0xff, 0xfe}, original)
	if string(got) != string(want) {
		t.Fatalf("originalBytes = %x, want %x", got, want)
	}
}
