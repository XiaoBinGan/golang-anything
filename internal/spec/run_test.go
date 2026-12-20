package spec

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRunCases(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "spec", "cases"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/demo\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nimport \"fmt\"\nfunc main(){ fmt.Println(\"hello\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "spec", "cases", "hello.json"), []byte(`{"name":"hello","args":[],"stdout":"hello\n"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := RunCases(dir)
	if err != nil || !out.OK || out.Passed != 1 {
		t.Fatalf("out=%+v err=%v", out, err)
	}
}
