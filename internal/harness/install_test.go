package harness

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestInstallCopiesContentModeAndDatesNow(t *testing.T) {
	dir := t.TempDir()
	built := filepath.Join(dir, "built.node")
	if err := os.WriteFile(built, []byte("built library"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-72 * time.Hour)
	if err := os.Chtimes(built, old, old); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "installed", "index.node")
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte("previous library"), 0o600); err != nil {
		t.Fatal(err)
	}

	before := time.Now().Add(-2 * time.Second)
	if err := Install(built, dest); err != nil {
		t.Fatalf("Install: %v", err)
	}
	after := time.Now().Add(2 * time.Second)
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "built library" {
		t.Fatalf("installed content = %q", got)
	}
	info, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if info.Mode().Perm() != 0o755 {
			t.Fatalf("installed mode = %v, want 0755", info.Mode().Perm())
		}
	}
	if info.ModTime().Before(before) || info.ModTime().After(after) {
		t.Fatalf("installed mtime = %v, want between %v and %v", info.ModTime(), before, after)
	}
	entries, err := os.ReadDir(filepath.Dir(dest))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "index.node" {
		t.Fatalf("install left temporary files: %v", entries)
	}
}

func TestInstallMissingSourceKeepsDestination(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "index.node")
	if err := os.WriteFile(dest, []byte("previous library"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := Install(filepath.Join(dir, "missing.node"), dest)
	if err == nil {
		t.Fatal("Install succeeded with no source")
	}
	if !strings.Contains(err.Error(), "copying") {
		t.Fatalf("Install error = %v, want a copying explanation", err)
	}
	got, readErr := os.ReadFile(dest)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(got) != "previous library" {
		t.Fatalf("destination after failed install = %q", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("failed install left temporary files: %v", entries)
	}
}
