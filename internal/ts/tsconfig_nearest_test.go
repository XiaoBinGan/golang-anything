package ts

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNearestTsconfigAliases(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "web", "src"), 0o755)
	os.WriteFile(filepath.Join(root, "tsconfig.json"), []byte(`{// base
"compilerOptions":{"baseUrl":"src","paths":{"@/*":["*"]}}}`), 0o644)
	got := (PathAliases{}).Nearest(root, "web/src")
	if len(got.Entries) == 0 || got.Candidates("@/helper")[0] != "src/helper" {
		t.Fatalf("got=%+v candidates=%v", got, got.Candidates("@/helper"))
	}
}
