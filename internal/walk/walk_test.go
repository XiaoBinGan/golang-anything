package walk

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFileURLsAndRoots(t *testing.T) {
	if !IsLocalFileURL("file:///repo/a.ts") || !IsLocalFileURL("FILE://localhost/repo/a%20b.ts") || IsLocalFileURL("file://server/a.ts") {
		t.Fatal("local file URL classification")
	}
	p, ok := FileURLPath("file:///repo/a%20b.ts", "/repo")
	if !ok || p != "/repo/a b.ts" {
		t.Fatalf("path=%q ok=%v", p, ok)
	}
	if !HasDrive(`C:\repo`) || HasDrive("C:repo") {
		t.Fatal("drive detection")
	}
	dir := t.TempDir()
	got, err := ResolveRoot(dir)
	if err != nil || got == "" {
		t.Fatalf("root=%q err=%v", got, err)
	}
	file := filepath.Join(dir, "f")
	os.WriteFile(file, []byte("x"), 0o644)
	if _, err := ResolveWorkloadRoot(file, "profile"); err == nil {
		t.Fatal("file accepted as workload root")
	}
	if !NeverHoldsSource("node_modules") || NeverHoldsSource("src") {
		t.Fatal("never source")
	}
}
