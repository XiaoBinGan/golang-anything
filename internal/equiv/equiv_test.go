package equiv

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCopyTreeSkipsWork(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(src, "port.go"), []byte("package port\n"), 0o644)
	_ = os.WriteFile(filepath.Join(src, "work", "x"), []byte("x"), 0o644)
	if err := copyTree(src, dst); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "port.go")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "work", "x")); err == nil {
		t.Fatal("work copied")
	}
}
