package next

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSuggestNext(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"unit":"a.ts","exports":[{"name":"f","blocked":""}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Suggest(dir)
	if err != nil || !strings.HasPrefix(s.Command, "record") {
		t.Fatalf("suggestion=%+v err=%v", s, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte(`{"fn":"f","args":[1],"ok":2}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err = Suggest(dir)
	if err != nil || !strings.HasPrefix(s.Command, "gate") {
		t.Fatalf("suggestion=%+v err=%v", s, err)
	}
}
