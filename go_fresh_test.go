package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/record"
)

func TestCheckRecordingFreshGoSources(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "strkit", "a.go")
	crate := filepath.Join(root, "port")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("package strkit\nfunc F() int { return 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	files := []string{"strkit/a.go"}
	metas, combined, err := record.FingerprintSources(root, files)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"unit": "strkit", "sha256": combined, "source_files": metas})
	if err := os.WriteFile(filepath.Join(crate, "recorded-from.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkRecordingFresh(crate); err != nil {
		t.Fatalf("fresh: %v", err)
	}
	if err := os.WriteFile(src, []byte("package strkit\nfunc F() int { return 2 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkRecordingFresh(crate); err == nil {
		t.Fatal("stale Go package accepted")
	}
}
