package cache

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"
)

func scratch(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func mustMkdirAll(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func mustWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeCrate(t *testing.T, dir, name, extra string) {
	t.Helper()
	manifest := "[package]\nname = \"" + name + "\"\nversion = \"0.1.0\"\n" + extra
	mustWriteFile(t, filepath.Join(dir, "Cargo.toml"), manifest)
}

func readOwners(t *testing.T, shared string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(shared, ownersFile))
	if err != nil {
		t.Fatal(err)
	}
	owners := map[string]string{}
	if err := json.Unmarshal(raw, &owners); err != nil {
		t.Fatal(err)
	}
	return owners
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	return names
}

func requireModTime(t *testing.T, path string, want time.Time) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	got := info.ModTime()
	if diff := got.Sub(want); diff < -2*time.Second || diff > 2*time.Second {
		t.Fatalf("%s modified at %v, want %v (diff %v)", path, got, want, diff)
	}
}
