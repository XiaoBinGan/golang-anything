package recording

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSnapshotFilesHashesPathsAndKeepsDigestsByRepositoryPath(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "hello.txt"), "hello\n")
	writeTestFile(t, filepath.Join(root, "src", "b.go"), "package b\n")

	one, err := SnapshotFiles(root, []string{"src/b.go", "hello.txt"})
	if err != nil {
		t.Fatalf("SnapshotFiles: %v", err)
	}
	two, err := SnapshotFiles(root, []string{"hello.txt", "src/b.go"})
	if err != nil {
		t.Fatalf("SnapshotFiles in another order: %v", err)
	}
	if one.Hash != two.Hash || one.Files != 2 || one.Files != two.Files {
		t.Fatalf("file order changed the snapshot: %#v vs %#v", one, two)
	}
	if len(one.Hash) != 16 {
		t.Fatalf("fingerprint %q is not 16 hex digits", one.Hash)
	}
	if got, want := one.Digests["hello.txt"],
		"5891b5b522d5df086d0ff0b110fbd9d21bb4fc7163af34d08286a2e846f6be03"; got != want {
		t.Fatalf("hello.txt digest = %q, want %q", got, want)
	}
	if _, ok := one.Digests["src/b.go"]; !ok {
		t.Fatalf("digest keys = %#v, want src/b.go", one.Digests)
	}
	for file := range one.Digests {
		if strings.Contains(file, root) {
			t.Fatalf("digest key %q carries the machine-local root", file)
		}
	}
	// A file still hashes under the path it was reached by, while its digest key is the
	// normalized path a person writes.
	aliased, err := SnapshotFiles(root, []string{"./hello.txt"})
	if err != nil {
		t.Fatalf("SnapshotFiles with ./-prefixed file: %v", err)
	}
	if aliased.Hash == one.Hash {
		t.Fatal("a differently spelled path hashed the same as the plain path")
	}
	if _, ok := aliased.Digests["hello.txt"]; !ok {
		t.Fatalf("aliased digest keys = %#v, want normalized hello.txt", aliased.Digests)
	}
}

func TestSnapshotFilesChangesWhenContentChangesAndRefusesMissingFiles(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "a.txt"), "one")
	before, err := SnapshotFiles(root, []string{"a.txt"})
	if err != nil {
		t.Fatalf("SnapshotFiles: %v", err)
	}
	writeTestFile(t, filepath.Join(root, "a.txt"), "two")
	after, err := SnapshotFiles(root, []string{"a.txt"})
	if err != nil {
		t.Fatalf("SnapshotFiles after edit: %v", err)
	}
	if before.Hash == after.Hash || before.Digests["a.txt"] == after.Digests["a.txt"] {
		t.Fatalf("an edit left the snapshot unchanged: %#v then %#v", before, after)
	}
	if _, err := SnapshotFiles(root, []string{"missing.txt"}); err == nil {
		t.Fatal("SnapshotFiles accepted a missing file")
	}
}

func TestSavedSnapshotReadsFingerprintFilesAndDigests(t *testing.T) {
	saved := map[string]any{
		"fingerprint":    "0123456789abcdef",
		"files":          float64(2),
		FileDigestsField: map[string]any{"a.ts": "aa", "b.ts": 7},
	}
	snapshot, ok := SavedSnapshot(saved)
	if !ok {
		t.Fatal("SavedSnapshot refused a readable snapshot")
	}
	if snapshot.Hash != "0123456789abcdef" || snapshot.Files != 2 || snapshot.Digests["a.ts"] != "aa" {
		t.Fatalf("SavedSnapshot = %#v", snapshot)
	}
	if _, present := snapshot.Digests["b.ts"]; present {
		t.Fatalf("a non-string digest was kept as a digest: %#v", snapshot.Digests)
	}
	for _, incomplete := range []map[string]any{
		nil,
		{"fingerprint": "x"},
		{"fingerprint": 7, FileDigestsField: map[string]any{}},
	} {
		if _, ok := SavedSnapshot(incomplete); ok {
			t.Fatalf("SavedSnapshot accepted %#v", incomplete)
		}
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
