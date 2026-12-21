package contract

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFingerprintPresenceAndContent(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty")
	os.WriteFile(empty, nil, 0o644)
	os.WriteFile(filepath.Join(dir, "a"), []byte("a"), 0o644)
	os.WriteFile(filepath.Join(dir, "b"), []byte("b"), 0o644)
	f1, err := Fingerprint(dir, []string{"a", "missing"})
	if err != nil {
		t.Fatal(err)
	}
	f2, err := Fingerprint(dir, []string{"a", "empty"})
	if err != nil {
		t.Fatal(err)
	}
	if f1 == f2 {
		t.Fatal("missing and empty collide")
	}
	f3, _ := Fingerprint(dir, []string{"b"})
	if f3 == f1 {
		t.Fatal("content ignored")
	}
}
