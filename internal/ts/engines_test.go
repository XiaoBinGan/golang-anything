package ts

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWantedFor(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"engines":{"node":">=18 <21"}}`), 0o644)
	os.WriteFile(filepath.Join(dir, ".nvmrc"), []byte("20.11.0\n"), 0o644)
	os.WriteFile(filepath.Join(dir, ".tool-versions"), []byte("nodejs 18.19.0 20.11.0\n"), 0o644)
	got := WantedFor(dir)
	if len(got) != 3 || got[0].Range != ">=18 <21" || got[1].Range != "20.11.0" || got[2].Range != "18.19.0 || 20.11.0" {
		t.Fatalf("got=%+v", got)
	}
	if !isAlias("lts/iron") || isAlias("20") {
		t.Fatal("alias classification")
	}
}
