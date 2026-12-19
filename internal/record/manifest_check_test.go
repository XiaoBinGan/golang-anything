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
	if err := os.WriteFile(manifest, []byte(`{"unit":"src/unit.lua","crate":"example.com/u","files":["src/unit.lua"],"exports":[{"name":"twice"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	unit := analyze.Unit{ID: "src/unit.lua", Files: []string{"src/unit.lua"}, Exports: []analyze.Export{{Name: "twice"}}}
	if err := manifestMatchesUnit(dir, unit); err != nil {
		t.Errorf("matching manifest rejected: %v", err)
	}
	if err := os.WriteFile(manifest, []byte(`{"unit":"src/other.lua","crate":"example.com/u","files":["src/unit.lua"],"exports":[{"name":"twice"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := manifestMatchesUnit(dir, unit); err == nil || !strings.Contains(err.Error(), "does not match the analyzed unit") {
		t.Errorf("unit mismatch err = %v, want unit mismatch", err)
	}
	if err := os.WriteFile(manifest, []byte(`{"unit":"src/unit.lua","crate":"example.com/u","files":["src/unit.lua"],"exports":[{"name":"twice"},{"name":"hidden"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := manifestMatchesUnit(dir, unit); err == nil || !strings.Contains(err.Error(), "manifest-only: hidden") {
		t.Errorf("export mismatch err = %v, want manifest-only hidden", err)
	}
}

func TestManifestMatchesUnitChecksMetadata(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "golang-anything.json")
	body := `{"unit":"src/unit.lua","crate":"example.com/u","files":["src/unit.lua"],"exports":[{"name":"twice","params":["any"],"returns":"any","blocked":"","receiver":"","throw_lines":[]}]}`
	if err := os.WriteFile(manifest, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	unit := analyze.Unit{ID: "src/unit.lua", Files: []string{"src/unit.lua"}, Exports: []analyze.Export{{Name: "twice", Returns: "any", Params: []ts.Param{{Name: "n", Type: "any"}}}}}
	if err := manifestMatchesUnit(dir, unit); err != nil {
		t.Errorf("matching metadata rejected: %v", err)
	}
	body = `{"unit":"src/unit.lua","crate":"example.com/u","files":["src/unit.lua"],"exports":[{"name":"twice","params":["string"],"returns":"any"}]}`
	if err := os.WriteFile(manifest, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := manifestMatchesUnit(dir, unit); err == nil || !strings.Contains(err.Error(), "export \"twice\" does not match") {
		t.Errorf("metadata mismatch err = %v, want export mismatch", err)
	}
}

func TestManifestMatchesUnitRequiresCrate(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"unit":"src/unit.lua","exports":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	unit := analyze.Unit{ID: "src/unit.lua"}
	if err := manifestMatchesUnit(dir, unit); err == nil || !strings.Contains(err.Error(), "has no crate") {
		t.Errorf("no-crate err = %v, want has no crate", err)
	}
}

func TestManifestMatchesUnitChecksFiles(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "golang-anything.json")
	if err := os.WriteFile(manifest, []byte(`{"unit":"src/unit.lua","crate":"example.com/u","files":["src/other.lua"],"exports":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	unit := analyze.Unit{ID: "src/unit.lua", Files: []string{"src/unit.lua"}}
	if err := manifestMatchesUnit(dir, unit); err == nil || !strings.Contains(err.Error(), "files do not match") {
		t.Errorf("files mismatch err = %v, want files mismatch", err)
	}
}

func TestManifestMatchesUnitRequiresUnit(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"crate":"example.com/u","exports":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := manifestMatchesUnit(dir, analyze.Unit{ID: "src/unit.lua"}); err == nil || !strings.Contains(err.Error(), "has no unit") {
		t.Errorf("no-unit err = %v, want has no unit", err)
	}
}

func TestManifestMatchesUnitCratePath(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/m\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	crate := filepath.Join(root, "go-ports", "u")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(crate, "golang-anything.json")
	body := `{"unit":"src/unit.lua","crate":"example.com/m/go-ports/u","files":["src/unit.lua"],"exports":[]}`
	if err := os.WriteFile(manifest, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	unit := analyze.Unit{ID: "src/unit.lua", Files: []string{"src/unit.lua"}}
	if err := manifestMatchesUnit(crate, unit); err != nil {
		t.Errorf("matching crate path rejected: %v", err)
	}
	body = `{"unit":"src/unit.lua","crate":"example.com/other/u","files":["src/unit.lua"],"exports":[]}`
	if err := os.WriteFile(manifest, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := manifestMatchesUnit(crate, unit); err == nil || !strings.Contains(err.Error(), "does not match module path") {
		t.Errorf("crate path mismatch err = %v, want module path mismatch", err)
	}
}

func TestManifestMatchesUnitRequiresUnitInFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"unit":"src/unit.lua","crate":"example.com/u","files":["src/other.lua"],"exports":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	unit := analyze.Unit{ID: "src/unit.lua", Files: []string{"src/other.lua"}}
	if err := manifestMatchesUnit(dir, unit); err == nil || !strings.Contains(err.Error(), "files do not include its unit") {
		t.Errorf("unit-in-files err = %v, want unit-in-files mismatch", err)
	}
}

func TestManifestMatchesUnitRejectsUnsafeUnit(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"unit":"../u.ts","crate":"example.com/u","files":["u.ts"],"exports":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := manifestMatchesUnit(dir, analyze.Unit{ID: "../u.ts", Files: []string{"u.ts"}}); err == nil || !strings.Contains(err.Error(), "is not relative") {
		t.Errorf("unsafe unit err = %v, want not relative", err)
	}
}

func TestManifestMatchesUnitChecksLine(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"unit":"src/unit.lua","crate":"example.com/u","files":["src/unit.lua"],"exports":[{"name":"twice","params":[],"returns":"","line":9}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	unit := analyze.Unit{ID: "src/unit.lua", Files: []string{"src/unit.lua"}, Exports: []analyze.Export{{Name: "twice", Line: 2}}}
	if err := manifestMatchesUnit(dir, unit); err == nil || !strings.Contains(err.Error(), "export \"twice\" does not match") {
		t.Errorf("line mismatch err = %v, want export mismatch", err)
	}
}

func TestManifestMatchesUnitRejectsUnsafeFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"unit":"u.ts","crate":"example.com/u","files":["../u.ts"],"exports":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	unit := analyze.Unit{ID: "u.ts", Files: []string{"../u.ts"}}
	if err := manifestMatchesUnit(dir, unit); err == nil || !strings.Contains(err.Error(), "unsafe path") {
		t.Errorf("unsafe file err = %v, want unsafe path", err)
	}
}

func TestManifestMatchesUnitRejectsDuplicateFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"unit":"u.ts","crate":"example.com/u","files":["u.ts","u.ts"],"exports":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	unit := analyze.Unit{ID: "u.ts", Files: []string{"u.ts"}}
	if err := manifestMatchesUnit(dir, unit); err == nil || !strings.Contains(err.Error(), "duplicates") {
		t.Errorf("duplicate file err = %v, want duplicates", err)
	}
}

func TestManifestMatchesUnitRejectsDuplicateExport(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"unit":"u.ts","crate":"example.com/u","files":["u.ts"],"exports":[{"name":"twice"},{"name":"twice"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := manifestMatchesUnit(dir, analyze.Unit{ID: "u.ts", Files: []string{"u.ts"}}); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Errorf("duplicate export err = %v, want duplicate", err)
	}
}

func TestManifestMatchesUnitRejectsEmptyExportName(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"unit":"u.ts","crate":"example.com/u","files":["u.ts"],"exports":[{"name":""}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := manifestMatchesUnit(dir, analyze.Unit{ID: "u.ts", Files: []string{"u.ts"}}); err == nil || !strings.Contains(err.Error(), "empty name") {
		t.Errorf("empty export err = %v, want empty name", err)
	}
}

func TestManifestMatchesUnitRejectsWhitespaceExportName(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"unit":"u.ts","crate":"example.com/u","files":["u.ts"],"exports":[{"name":" twice "}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := manifestMatchesUnit(dir, analyze.Unit{ID: "u.ts", Files: []string{"u.ts"}}); err == nil || !strings.Contains(err.Error(), "surrounding whitespace") {
		t.Errorf("whitespace export err = %v, want surrounding whitespace", err)
	}
}
