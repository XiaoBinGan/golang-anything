package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInspectFiltersCases(t *testing.T) {
	repo := t.TempDir()
	dir := filepath.Join(repo, Dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cases.json"), []byte(`[{"name":"help","argv":["--help"],"exit":0},{"name":"bad","argv":["x"],"exit":2}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Inspect(repo, InspectOptions{Name: "h"})
	if err != nil || len(got) != 1 || got[0].Name != "help" {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	two := 2
	got, err = Inspect(repo, InspectOptions{Exit: &two})
	if err != nil || len(got) != 1 || got[0].Name != "bad" {
		t.Fatalf("got=%+v err=%v", got, err)
	}
}
