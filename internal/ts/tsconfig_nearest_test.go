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

func TestPackageExtends(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "node_modules", "shared-config"), 0o755)
	os.MkdirAll(filepath.Join(root, "web"), 0o755)
	os.WriteFile(filepath.Join(root, "node_modules", "shared-config", "tsconfig.json"), []byte(`{"compilerOptions":{"baseUrl":".","paths":{"@/*":["src/*"]}}}`), 0o644)
	os.WriteFile(filepath.Join(root, "web", "tsconfig.json"), []byte(`{"extends":"shared-config/tsconfig"}`), 0o644)
	got := (PathAliases{}).Nearest(root, "web")
	if got.Candidates("@/x")[0] != "node_modules/shared-config/src/x" {
		t.Fatalf("got=%+v cand=%v", got, got.Candidates("@/x"))
	}
}
