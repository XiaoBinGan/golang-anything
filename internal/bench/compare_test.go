package bench

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCompareFiles(t *testing.T) {
	dir := t.TempDir()
	before := `{"rows":[{"name":"f","port_ns":10,"speedup":1.2}]}`
	after := `{"rows":[{"name":"f","port_ns":5,"speedup":2.4}]}`
	if err := os.WriteFile(filepath.Join(dir, "before.json"), []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "after.json"), []byte(after), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := CompareFiles(filepath.Join(dir, "before.json"), filepath.Join(dir, "after.json"))
	if err != nil || len(c.Rows) != 1 || c.Rows[0].AfterSpeedup != 2.4 {
		t.Fatalf("comparison=%+v err=%v", c, err)
	}
}
