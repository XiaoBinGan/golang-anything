package cache

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHuman(t *testing.T) {
	for bytes, want := range map[uint64]string{0: "0 B", 1023: "1023 B", 1024: "1.0 KB", 1048575: "1.0 MB", 1073741824: "1.0 GB"} {
		if got := Human(bytes); got != want {
			t.Errorf("Human(%d)=%q want %q", bytes, got, want)
		}
	}
}

func TestTargetOwnership(t *testing.T) {
	root := t.TempDir()
	shared := filepath.Join(root, "shared")
	for _, d := range []string{"a", "b"} {
		dir := filepath.Join(root, d)
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, "Cargo.toml"), []byte("[package]\nname = \"same-pkg\"\nversion = \"0.1.0\"\n"), 0o644)
	}
	a, err := TargetIn(shared, filepath.Join(root, "a"))
	if err != nil {
		t.Fatal(err)
	}
	if !a.Shared || a.Dir != shared {
		t.Fatalf("a=%+v", a)
	}
	b, err := TargetIn(shared, filepath.Join(root, "b"))
	if err != nil {
		t.Fatal(err)
	}
	canonicalB, err := filepath.EvalSymlinks(filepath.Join(root, "b"))
	if err != nil {
		t.Fatal(err)
	}
	if b.Shared || b.Dir != filepath.Join(canonicalB, "target") {
		t.Fatalf("b=%+v", b)
	}
}

func TestPublishArtifacts(t *testing.T) {
	root := t.TempDir()
	crate := filepath.Join(root, "crate")
	release := filepath.Join(root, "release")
	os.MkdirAll(release, 0o755)
	os.WriteFile(filepath.Join(release, "libdemo.so"), []byte("lib"), 0o644)
	got, err := Publish(Target{Dir: filepath.Join(root, "shared"), Shared: true}, crate, "demo", release)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(got, "libdemo.so"))
	if err != nil || string(raw) != "lib" {
		t.Fatalf("got=%q err=%v", raw, err)
	}
}

func TestCleanKeepsOwners(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CARGO_TARGET_DIR", dir)
	os.WriteFile(filepath.Join(dir, "owners.json"), []byte("{}"), 0o644)
	os.MkdirAll(filepath.Join(dir, "build"), 0o755)
	os.WriteFile(filepath.Join(dir, "build", "x"), []byte("x"), 0o644)
	out, err := Clean(false, false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Removed || out.Next == "" {
		t.Fatalf("out=%+v", out)
	}
	out, err = Clean(false, true)
	if err != nil || !out.Removed {
		t.Fatalf("out=%+v err=%v", out, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "owners.json")); err != nil {
		t.Fatal(err)
	}
}

func TestForgetBuildArtifacts(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	os.MkdirAll(filepath.Join(target, "release", "build", "demo"), 0o755)
	os.MkdirAll(filepath.Join(target, "release", "build", "demo-abc123"), 0o755)
	os.MkdirAll(filepath.Join(target, "release", "build", "other-abc123"), 0o755)
	if err := Forget(Target{Dir: target}, []string{"demo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target, "release", "build", "demo")); !os.IsNotExist(err) {
		t.Fatal("demo not forgotten")
	}
	if _, err := os.Stat(filepath.Join(target, "release", "build", "other-abc123")); err != nil {
		t.Fatal(err)
	}
}
