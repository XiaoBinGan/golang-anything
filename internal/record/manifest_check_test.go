package record

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/ts"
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

func TestManifestMatchesUnitChecksMetadata(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "golang-anything.json")
	body := `{"unit":"src/unit.lua","exports":[{"name":"twice","params":["any"],"returns":"any","blocked":"","receiver":"","throw_lines":[]}]}`
	if err := os.WriteFile(manifest, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	unit := analyze.Unit{ID: "src/unit.lua", Exports: []analyze.Export{{Name: "twice", Returns: "any", Params: []ts.Param{{Name: "n", Type: "any"}}}}}
	if err := manifestMatchesUnit(dir, unit); err != nil {
		t.Errorf("matching metadata rejected: %v", err)
	}
	body = `{"unit":"src/unit.lua","exports":[{"name":"twice","params":["string"],"returns":"any"}]}`
	if err := os.WriteFile(manifest, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := manifestMatchesUnit(dir, unit); err == nil || !strings.Contains(err.Error(), "export \"twice\" does not match") {
		t.Errorf("metadata mismatch err = %v, want export mismatch", err)
	}
}
