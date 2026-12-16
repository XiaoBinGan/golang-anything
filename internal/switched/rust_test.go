package switched

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRustEnableWrapsTopLevelAndDisableRestores(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "crate")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "portctl"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(root, "lib.rs")
	original := "pub fn twice(n: i64) -> i64 { n * 2 }\n"
	if err := os.WriteFile(unit, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := Options{
		CrateDir: dir, Unit: "lib.rs", Crate: "example.com/x/crate", Exports: []string{"twice"},
		Params: map[string][]string{"twice": {"i64"}}, Returns: map[string]string{"twice": "i64"},
	}
	if _, err := Enable(opts); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	raw, _ := os.ReadFile(unit)
	got := string(raw)
	for _, want := range []string{
		"pub fn __go_anything_original_twice(n: i64) -> i64",
		`__go_anything_port::call("twice", &[format!("{}", n)])`,
		"pub fn twice(n: i64) -> i64",
		`s.parse::<i64>().unwrap()`,
		"mod __go_anything_port",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("enabled file does not contain %q:\n%s", want, got)
		}
	}
	if _, _, err := Disable(dir, "lib.rs", "example.com/x/crate"); err != nil {
		t.Fatalf("Disable: %v", err)
	}
	raw, _ = os.ReadFile(unit)
	if string(raw) != original {
		t.Errorf("disable did not restore the file:\n%s", raw)
	}
}

func TestRustEnableRefusesUnformattableParameter(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "crate")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "portctl"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(root, "lib.rs")
	src := "pub fn names(v: Vec<i64>) -> i64 { 0 }\n"
	if err := os.WriteFile(unit, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Enable(Options{
		CrateDir: dir, Unit: "lib.rs", Crate: "example.com/x/crate", Exports: []string{"names"},
		Params: map[string][]string{"names": {"Vec"}}, Returns: map[string]string{"names": "i64"},
	})
	if err == nil || !strings.Contains(err.Error(), "nothing among") {
		t.Fatalf("Enable on an unformattable parameter: %v", err)
	}
	raw, _ := os.ReadFile(unit)
	if string(raw) != src {
		t.Errorf("a refused enable changed the file:\n%s", raw)
	}
}
