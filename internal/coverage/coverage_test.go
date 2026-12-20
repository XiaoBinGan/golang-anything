package coverage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadReportsLinesAndFunctions(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "coverage.json"), []byte(`{"covered":2,"total":3,"percent":66.7,"measured":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte(`{"fn":"f","args":[1],"ok":2}`+"\n"+`{"fn":"f","args":[2],"ok":4}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Lines.Measured || len(r.Functions) != 1 || r.Functions[0].Cases != 2 {
		t.Fatalf("report = %+v", r)
	}
}
