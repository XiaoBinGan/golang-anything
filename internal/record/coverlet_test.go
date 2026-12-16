package record

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCoverletToolPrefersTheEnvironment(t *testing.T) {
	t.Setenv("GOLANG_ANYTHING_COVERLET", "/custom/coverlet")
	if got := coverletTool(); got != "/custom/coverlet" {
		t.Errorf("coverletTool() = %q, want the env path", got)
	}
}

func TestWriteCSharpCoverageMapsUnitCopyBackToTheRealFile(t *testing.T) {
	dir := t.TempDir()
	unit := filepath.Join(dir, "M.cs")
	if err := os.WriteFile(unit, []byte("public static class M {\n  public static int A() { return 1; }\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(dir, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	fake := filepath.Join(dir, "coverlet")
	// A stand-in coverlet: find --output, write an LCOV whose SF points at the work copy named Unit.cs.
	script := "#!/bin/sh\nout=''\nwhile [ $# -gt 0 ]; do if [ \"$1\" = \"--output\" ]; then out=$2; shift 2; else shift; fi; done\n" +
		"printf 'SF:%s\\nDA:1,1\\nDA:2,0\\nend_of_record\\n' '" + filepath.Join(work, "csproj", "Unit.cs") + "' > \"$out\"\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOLANG_ANYTHING_COVERLET", fake)
	writeCSharpCoverage(filepath.Join(dir, "out"), filepath.Join(dir, "out", "recorder.dll"), work, unit, dir)
	raw, err := os.ReadFile(filepath.Join(dir, "coverage.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"measured": true`) || !strings.Contains(string(raw), `"covered": 1`) {
		t.Fatalf("coverage.json = %s, want measured true and covered 1", raw)
	}
}
