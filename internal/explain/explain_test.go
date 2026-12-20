package explain

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBriefAndTopics(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"unit":"a.ts","crate":"example.com/a","files":["a.ts"],"exports":[{"name":"f","blocked":""}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte(`{"fn":"f","args":[1],"ok":2}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	b, err := Brief(dir)
	if err != nil || !strings.Contains(b, "Unit: a.ts") || !strings.Contains(b, "Cases: 1") {
		t.Fatalf("brief=%q err=%v", b, err)
	}
	if text, err := Explain(""); err != nil || !strings.Contains(text, "inputs") {
		t.Fatalf("topics=%q err=%v", text, err)
	}
}
