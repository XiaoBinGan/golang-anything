package projects

import (
	"os"
	"path/filepath"
	"testing"
)

func TestListScanFindsProject(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "app", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app", "a.ts"), []byte("export function twice(n: number): number { return n * 2 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	list, err := ListScan(Options{Folders: []string{dir}, Depth: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Projects) != 1 || list.Projects[0].Name != "app" || list.Projects[0].Units.Ready == 0 {
		t.Fatalf("projects = %+v", list)
	}
}

func TestListScanRefusesExistingButEmptyAndMissingFolders(t *testing.T) {
	empty := t.TempDir()
	if _, err := ListScan(Options{Folders: []string{empty}, Depth: 3}); err == nil {
		t.Fatal("ListScan reported success for a folder with no projects")
	}
	missing := filepath.Join(t.TempDir(), "not-there")
	if _, err := ListScan(Options{Folders: []string{missing}, Depth: 3}); err == nil {
		t.Fatal("ListScan reported success for a missing folder")
	}
	file := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ListScan(Options{Folders: []string{file}, Depth: 3}); err == nil {
		t.Fatal("ListScan accepted a file as a folder")
	}
}
