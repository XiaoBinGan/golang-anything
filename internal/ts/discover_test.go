package ts

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverAndClassify(t *testing.T) {
	if k, ok := ClassifyFile("src/a.ts"); !ok || k != FileSource {
		t.Fatalf("k=%v ok=%v", k, ok)
	}
	if k, ok := ClassifyFile("src/a.test.js"); !ok || k != FileTest {
		t.Fatalf("k=%v ok=%v", k, ok)
	}
	if _, ok := ClassifyFile("src/a.d.ts"); ok {
		t.Fatal("decl file accepted")
	}
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "src"), 0o755)
	os.MkdirAll(filepath.Join(dir, "node_modules", "x"), 0o755)
	os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"pkg","dependencies":{"z":"1","a":"1"}}`), 0o644)
	os.WriteFile(filepath.Join(dir, "src", "a.ts"), []byte("export function f(){}"), 0o644)
	os.WriteFile(filepath.Join(dir, "node_modules", "x", "b.js"), []byte("x"), 0o644)
	ws, err := Discover(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ws.Packages) != 1 || ws.Packages[0].Name != "pkg" || len(ws.Files) != 1 || ws.Files[0].Path != "src/a.ts" {
		t.Fatalf("ws=%+v", ws)
	}
}
