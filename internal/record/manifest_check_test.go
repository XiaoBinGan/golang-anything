package record

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

func TestManifestMatchesUnit(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "golang-anything.json")
	if err := os.WriteFile(manifest, []byte(`{"unit":"src/unit.lua","exports":[{"name":"twice"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	unit := analyze.Unit{ID: "src/unit.lua", Exports: []analyze.Export{{Name: "twice"}}}
	if err := manifestMatchesUnit(dir, unit); err != nil {
		t.Errorf("matching manifest rejected: %v", err)
	}
	if err := os.WriteFile(manifest, []byte(`{"unit":"src/other.lua","exports":[{"name":"twice"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := manifestMatchesUnit(dir, unit); err == nil || !strings.Contains(err.Error(), "does not match the analyzed unit") {
		t.Errorf("unit mismatch err = %v, want unit mismatch", err)
	}
	if err := os.WriteFile(manifest, []byte(`{"unit":"src/unit.lua","exports":[{"name":"twice"},{"name":"hidden"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := manifestMatchesUnit(dir, unit); err == nil || !strings.Contains(err.Error(), "manifest-only: hidden") {
		t.Errorf("export mismatch err = %v, want manifest-only hidden", err)
	}
}
