package profile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSummariseMapsGeneratedFrameThroughSourceMap(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	ts := filepath.Join(dir, "src", "a.ts")
	if err := os.WriteFile(ts, []byte("export function f() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	js := filepath.Join(dir, "dist.js")
	// mappings: line 1 col 0 -> src/a.ts line 0 col 0
	if err := os.WriteFile(js, []byte("//# sourceMappingURL=data:application/json;base64,eyJ2ZXJzaW9uIjozLCJzb3VyY2VzIjpbInNyYy9hLnRzIl0sIm1hcHBpbmdzIjoiQUFBQSJ9"), 0o644); err != nil {
		t.Fatal(err)
	}
	raw := `{"nodes":[{"id":1,"callFrame":{"functionName":"f","url":` + `"` + filepath.ToSlash(js) + `"` + `,"lineNumber":0}}],"samples":[1]}`
	var prof cpuProfile
	if err := json.Unmarshal([]byte(raw), &prof); err != nil {
		t.Fatal(err)
	}
	hot, total := summarise(prof, dir)
	if total != 1 || len(hot) != 1 || hot[0].File != "src/a.ts" || hot[0].Line != 1 {
		t.Fatalf("hot=%+v total=%d", hot, total)
	}
}
