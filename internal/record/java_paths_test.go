package record

import (
	"os"
	"path/filepath"
	"testing"
)

// TestJavaSourceRootAndPackage: a unit copied out of a real project lives in a package, and both the javac
// sourcepath and the recorder's `import` line are derived from that declaration. `commons-lang` answered
// "找不到符号 ArrayUtils" and "找不到符号 CharUtils" before either existed, and the sample units in testdata
// cannot catch a regression: they are all in the default package.
func TestJavaSourceRootAndPackage(t *testing.T) {
	dir := t.TempDir()
	pkgDir := filepath.Join(dir, "src", "main", "java", "org", "example", "pkg")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(pkgDir, "Thing.java")
	if err := os.WriteFile(unit, []byte("package org.example.pkg;\n\npublic final class Thing {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, want := javaSourceRoot(unit), filepath.Join(dir, "src", "main", "java"); got != want {
		t.Errorf("javaSourceRoot = %q, want %q", got, want)
	}
	if got, want := javaPackage(unit), "org.example.pkg"; got != want {
		t.Errorf("javaPackage = %q, want %q", got, want)
	}

	plain := filepath.Join(dir, "Plain.java")
	if err := os.WriteFile(plain, []byte("public final class Plain {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := javaSourceRoot(plain); got != "" {
		t.Errorf("javaSourceRoot on the default package = %q, want empty", got)
	}
	if got := javaPackage(plain); got != "" {
		t.Errorf("javaPackage on the default package = %q, want empty", got)
	}
}
