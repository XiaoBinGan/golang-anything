package frontdoor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDrift(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	bin := filepath.Join(dir, "go-app")
	for _, p := range []string{src, bin} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-time.Hour)
	now := time.Now()
	_ = os.Chtimes(bin, old, old)
	_ = os.Chtimes(src, now, now)
	d, err := Drift(dir, bin)
	if err != nil || !d.Stale {
		t.Fatalf("drift=%+v err=%v", d, err)
	}
}

func TestDriftRefusesLibraryFrontDoors(t *testing.T) {
	repo := t.TempDir()
	writeLibrarySource(t, repo, "src/text.ts", "export function twice(x: number) { return x * 2 }\n")
	out, err := ScaffoldLibrary(LibraryFrontDoorOptions{Repo: repo, Name: "Text Kit"})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{out.Dir, repo} {
		_, err := Drift(path, "")
		if err == nil || !strings.Contains(err.Error(), "Text Kit is a library") ||
			!strings.Contains(err.Error(), "map --check") {
			t.Fatalf("Drift(%s) error = %v", path, err)
		}
	}
}
