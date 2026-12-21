package freshmissing

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindNamedPaths(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "data/a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	run := []string{"python3", "bin/tool.py"}
	errs := []string{
		"FileNotFoundError: [Errno 2] No such file or directory: 'data/a.txt'",
		"Error: ENOENT: no such file or directory, open '[CWD]/data/a.txt'",
		"can't read 'my data/a.txt'",
	}
	for _, e := range errs {
		if got := namedPaths(e, run); len(got) == 0 {
			t.Errorf("no paths in %q: %v", e, got)
		}
	}
	if got := Find(repo, run, []Failed{{Name: "one", Error: "data/a.txt: bad"}}); got == nil || len(got.Paths) != 1 {
		t.Fatalf("find=%+v", got)
	}
	if got := Find(repo, run, []Failed{{Name: "one", Error: "data/a.txt: bad", Held: []string{"data"}}}); got != nil {
		t.Fatalf("held find=%+v", got)
	}
	if Warning(&FreshMissing{Cases: []string{"one"}, Paths: []string{"data/a.txt"}, Fresh: []string{"data"}}) == "" {
		t.Fatal("empty warning")
	}
}
