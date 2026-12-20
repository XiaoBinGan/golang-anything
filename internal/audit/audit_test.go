package audit

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAppendAndRead(t *testing.T) {
	dir := t.TempDir()
	if err := Append(dir, "enable", "ok", "calc.ex"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "work", "audit.jsonl")); err != nil {
		t.Fatal(err)
	}
	entries, err := Read(dir)
	if err != nil || len(entries) != 1 || entries[0].Command != "enable" {
		t.Fatalf("entries=%+v err=%v", entries, err)
	}
}
