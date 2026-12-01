package mapdoc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// crateFolder builds a throwaway repository with one crate in it.
func crateFolder(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	// The layout the tool produces: the unit sits at the repository root, the crate under go-ports/. `map` joins them by the unit id, so a crate whose unit is
	// somewhere else would show as unported — that is the shape of my own test fixture, not of a real repository.
	dir := filepath.Join(root, "go-ports", "port-rs")
	if err := os.MkdirAll(filepath.Join(dir, "cmd"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"unit":"src/text.ts","exports":[{"throw_lines":[1],"blocked":""},{"throw_lines":[],"blocked":""}]}`
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := "{\"fn\":\"pad\",\"args\":[]}\n{\"fn\":\"count\",\"args\":[],\"error\":\"x\"}\n"
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte(cases), 0o644); err != nil {
		t.Fatal(err)
	}
	// The unit source sits above the crate, which is how the real layout looks.
	src := filepath.Join(root, "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "text.ts"), []byte("export function pad() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// TestRenderOnARepositoryCountsWhatItFinds: the map is a document people read, so the numbers in it are claims. A crate with two cases and one throw path has to say so.
func TestRenderOnARepositoryCountsWhatItFinds(t *testing.T) {
	text, err := Render(crateFolder(t))
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	for _, want := range []string{"1 of 1 units have a Go port", "| `src/text.ts` |", "| 2 |"} {
		if !strings.Contains(text, want) {
			t.Errorf("the map does not hold %q:\n%s", want, text)
		}
	}
}

// TestRenderOnACrateFolderSaysWhereTheUnitsAre covers the shape that used to print "1 of 0": run on the crate folder itself the walk finds the crate but not the unit source, and a
// broken fraction at the top reads like a broken tool.
func TestRenderOnACrateFolderSaysWhereTheUnitsAre(t *testing.T) {
	root := crateFolder(t)
	text, err := Render(filepath.Join(root, "go-ports", "port-rs"))
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if strings.Contains(text, "of 0 units") {
		t.Errorf("a broken fraction is back:\n%s", text)
	}
	if !strings.Contains(text, "their unit sources are above it") {
		t.Errorf("the map does not say where the units are:\n%s", text)
	}
}
