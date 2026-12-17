package record

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCXXProjectFlagsFindsIncludeAndFmtHeaderOnly(t *testing.T) {
	root := t.TempDir()
	unitDir := filepath.Join(root, "test", "static-export-test")
	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(unitDir, "library.cc")
	if err := os.WriteFile(unit, []byte("int x;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := CXXProjectFlags(unit); len(got) != 0 {
		t.Fatalf("no include dir yet, got %v", got)
	}
	if err := os.MkdirAll(filepath.Join(root, "include", "fmt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "include", "fmt", "base.h"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	got := CXXProjectFlags(unit)
	if len(got) != 2 || got[0] != "-I"+filepath.Join(root, "include") || got[1] != "-DFMT_HEADER_ONLY" {
		t.Errorf("flags = %v, want include path and FMT_HEADER_ONLY", got)
	}
}

func TestCXXProjectFlagsFindsPrivateHeaderDir(t *testing.T) {
	root := t.TempDir()
	unitDir := filepath.Join(root, "library", "src")
	privateDir := filepath.Join(root, "library", "private")
	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(privateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(unitDir, "levenshtein.cxx")
	if err := os.WriteFile(unit, []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(privateDir, "levenshtein.h"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	got := CXXProjectFlags(unit)
	if len(got) != 1 || got[0] != "-I"+privateDir {
		t.Errorf("flags = %v, want -I%s", got, privateDir)
	}
}
