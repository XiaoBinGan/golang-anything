package obligations

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestListReadsExports(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.ts"), []byte("export function twice(n: number): number { return n * 2 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := List(dir)
	if err != nil || r.Exports == 0 || !strings.Contains(r.Text(), "twice") {
		t.Fatalf("report=%+v err=%v", r, err)
	}
}
