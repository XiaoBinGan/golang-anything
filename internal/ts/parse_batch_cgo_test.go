//go:build cgo

package ts

import (
	"os"
	"path/filepath"
	"testing"
)

func writeBatchSource(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// A batch is indexed by the caller's slice, not by completion order: the parser runs files
// concurrently and a read error must stay attached to the path that caused it.
func TestParseBatchKeepsOrderAndPerFileErrors(t *testing.T) {
	dir := t.TempDir()
	a := writeBatchSource(t, dir, "a.ts", "export function alpha(x: number) { return x + 1 }\n")
	b := writeBatchSource(t, dir, "b.ts", "export function beta(x: string) { return x.length }\n")
	missing := filepath.Join(dir, "missing.ts")
	unknown := writeBatchSource(t, dir, "notes.unknown", "nothing\n")
	goFile := writeBatchSource(t, dir, "native.go", "package native\n\nfunc Exported() {}\n")

	files, errs := ParseBatch([]string{a, missing, b, unknown, goFile})
	if len(files) != 5 || len(errs) != 5 {
		t.Fatalf("lengths: files=%d errs=%d", len(files), len(errs))
	}
	if errs[0] != nil || errs[2] != nil || errs[3] != nil || errs[4] != nil {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if errs[1] == nil {
		t.Fatal("the unreadable file has no error")
	}
	if got := files[0]; got == nil || len(got.Fns) != 1 || got.Fns[0].Name != "alpha" {
		t.Fatalf("a.ts = %+v", got)
	}
	if got := files[2]; got == nil || len(got.Fns) != 1 || got.Fns[0].Name != "beta" {
		t.Fatalf("b.ts = %+v", got)
	}
	if got := files[3]; got == nil || got.Path != unknown || len(got.Fns) != 0 {
		t.Fatalf("unknown extension = %+v", got)
	}
	if got := files[4]; got == nil || len(got.Fns) != 1 || got.Fns[0].Name != "Exported" {
		t.Fatalf("native.go = %+v", got)
	}
}

// A batch bigger than one helper chunk must still answer every path in order.
func TestParseBatchSpansHelperChunks(t *testing.T) {
	dir := t.TempDir()
	// More files than one cgo-free helper chunk, so the same batch-has-every-file property is
	// exercised even when this test builds the in-process parser.
	paths := make([]string, 71)
	for i := range paths {
		paths[i] = writeBatchSource(t, dir, "unit"+string(rune('A'+i%26))+string(rune('0'+i/26))+".ts",
			"export function fn(x: number) { return x }\n")
	}
	files, errs := ParseBatch(paths)
	for i := range paths {
		if errs[i] != nil {
			t.Fatalf("path %d (%s): %v", i, paths[i], errs[i])
		}
		if files[i] == nil || len(files[i].Fns) != 1 || files[i].Fns[0].Name != "fn" {
			t.Fatalf("path %d (%s) = %+v", i, paths[i], files[i])
		}
	}
}
