package profile

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestNativeProfilerFindsCHotFunction(t *testing.T) {
	if _, err := os.Stat("/usr/bin/sample"); err != nil {
		t.Skip("macOS sample is not available")
	}
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("clang is not installed")
	}
	dir := t.TempDir()
	src := "#include <stdio.h>\n__attribute__((noinline)) long hot(long n) { long s=0; for (long i=0;i<n;i++) s+=i; return s; }\nint main(void) { long s=0; for (long j=0;j<50000000;j++) s+=hot(100); printf(\"%ld\\n\", s); return 0; }\n"
	if err := os.WriteFile(filepath.Join(dir, "hotc.c"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "hotc")
	if b, err := exec.Command(clang, "-g", "-O0", "-o", bin, filepath.Join(dir, "hotc.c")).CombinedOutput(); err != nil {
		t.Fatalf("clang: %v\n%s", err, b)
	}
	rep, err := Run(Options{Repo: dir, Command: []string{bin}, Top: 5})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, h := range rep.Hot {
		if h.Function == "hot" && h.File == "hotc.c" {
			found = true
		}
	}
	if !found {
		t.Fatalf("profile did not report hot in hotc.c: %+v", rep.Hot)
	}
}

func TestNativeProfilerFindsRustHotFunction(t *testing.T) {
	if _, err := os.Stat("/usr/bin/sample"); err != nil {
		t.Skip("macOS sample is not available")
	}
	rustc, err := exec.LookPath("rustc")
	if err != nil {
		t.Skip("rustc is not installed")
	}
	dir := t.TempDir()
	src := `#[inline(never)]
fn hot(n: u64) -> u64 { let mut s: u64 = 0; for i in 0..n { s = s.wrapping_add(i); } s }
fn main() { let mut s = 0u64; for _ in 0..5000000 { s = s.wrapping_add(hot(100)); } println!("{}", s); }
`
	if err := os.WriteFile(filepath.Join(dir, "hot.rs"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "hotr")
	if b, err := exec.Command(rustc, "-g", "-C", "opt-level=0", "-o", bin, filepath.Join(dir, "hot.rs")).CombinedOutput(); err != nil {
		t.Fatalf("rustc: %v\n%s", err, b)
	}
	rep, err := Run(Options{Repo: dir, Command: []string{bin}, Top: 10})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, h := range rep.Hot {
		if h.File == "hot.rs" && strings.Contains(h.Function, "hot") {
			found = true
		}
	}
	if !found {
		t.Fatalf("profile did not report a Rust hot frame in hot.rs: %+v", rep.Hot)
	}
}

func TestNativeProfilerFindsCXXHotFunction(t *testing.T) {
	if _, err := os.Stat("/usr/bin/sample"); err != nil {
		t.Skip("macOS sample is not available")
	}
	clangxx, err := exec.LookPath("clang++")
	if err != nil {
		t.Skip("clang++ is not installed")
	}
	dir := t.TempDir()
	src := "#include <cstdio>\n__attribute__((noinline)) long hot(long n) { long s=0; for (long i=0;i<n;i++) s+=i; return s; }\nint main() { long s=0; for (long j=0;j<50000000;j++) s+=hot(100); std::printf(\"%ld\\n\", s); return 0; }\n"
	if err := os.WriteFile(filepath.Join(dir, "hot.cpp"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "hotcpp")
	if b, err := exec.Command(clangxx, "-g", "-O0", "-o", bin, filepath.Join(dir, "hot.cpp")).CombinedOutput(); err != nil {
		t.Fatalf("clang++: %v\n%s", err, b)
	}
	rep, err := Run(Options{Repo: dir, Command: []string{bin}, Top: 5})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, h := range rep.Hot {
		if h.File == "hot.cpp" && h.Function == "hot" {
			found = true
		}
	}
	if !found {
		t.Fatalf("profile did not map C++ hot to hot.cpp: %+v", rep.Hot)
	}
}

func TestNativeWorkloadRejectsInterpreterBasenames(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("native sample profiling is darwin only")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "node")
	if err := os.WriteFile(file, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if isNativeWorkload([]string{file}) {
		t.Fatalf("absolute node path was treated as a native workload")
	}
}
