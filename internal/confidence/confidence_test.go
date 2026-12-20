package confidence

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckSummarizesEvidence(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"exports":[{"name":"f","blocked":""},{"name":"g","blocked":"state"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte(`{"fn":"f","args":[1],"ok":2}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := Check(dir)
	if err != nil || r.Exports != 1 || r.ExportsWithCases != 1 || r.Cases != 1 {
		t.Fatalf("report=%+v err=%v", r, err)
	}
}
