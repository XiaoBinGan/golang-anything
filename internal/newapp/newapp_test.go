package newapp

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNewCreatesSkeleton(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "my-tool")
	out, err := New(dir, "")
	if err != nil || out.Name != "my-tool" || len(out.Files) != 4 {
		t.Fatalf("outcome=%+v err=%v", out, err)
	}
	for _, f := range []string{"go.mod", "main.go", "spec/SPEC.md", "spec/cases/hello.json"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f))); err != nil {
			t.Fatalf("missing %s: %v", f, err)
		}
	}
	if _, err := New(dir, ""); err == nil {
		t.Fatal("non-empty directory accepted")
	}
}
