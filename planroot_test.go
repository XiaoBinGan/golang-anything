package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPlanRootSkipsGeneratedCrate(t *testing.T) {
	repo := t.TempDir()
	crate := filepath.Join(repo, "port")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"), []byte(`{"unit":"."}`), 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := planRoot(crate, ".")
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.Abs(repo)
	if root != want {
		t.Fatalf("planRoot = %q, want %q", root, want)
	}
}
