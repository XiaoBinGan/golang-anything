package profile

import (
	"os"
	"os/exec"
	"path/filepath"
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
	src := "#include <stdio.h>\n__attribute__((noinline)) long hot(long n) { long s=0; for (long i=0;i<n;i++) s+=i; return s; }\nint main(void) { long s=0; for (long j=0;j<20000000;j++) s+=hot(100); printf(\"%ld\\n\", s); return 0; }\n"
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
