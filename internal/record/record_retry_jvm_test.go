package record

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

// recordSpin runs the real recording path for one generated source. The int
// table contains 1<<20, so a source that loops on that value exercises the
// per-case timeout; the same source without the loop is the positive control.
func recordSpin(t *testing.T, runtime, runtimeName, file, source, param, returns string, maxWait time.Duration) (Summary, []cases.Case, time.Duration) {
	t.Helper()
	if _, err := exec.LookPath(runtime); err != nil {
		t.Skipf("%s is not installed", runtime)
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", file), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	crate := filepath.Join(root, "port")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	unit := analyze.Unit{
		ID:    "src/" + file,
		Files: []string{"src/" + file},
		Exports: []analyze.Export{{
			Name:    "spin",
			Params:  []ts.Param{{Name: "n", Type: param}},
			Returns: returns,
		}},
	}
	t.Setenv("GOLANG_ANYTHING_CASE_TIMEOUT", "2")
	t.Setenv("RUST_ANYTHING_CASE_TIMEOUT", "")
	start := time.Now()
	sum, err := Run(Options{CrateDir: crate, Unit: unit, AllowDropped: 1})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("record %s: %v", runtimeName, err)
	}
	if elapsed > maxWait {
		t.Fatalf("record waited %s for a looping input (limit %s)", elapsed, maxWait)
	}
	list, err := cases.Read(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatalf("reading cases: %v", err)
	}
	return sum, list, elapsed
}

func spinValues(list []cases.Case) (early, loop, late bool) {
	for _, c := range list {
		if len(c.Args) == 0 {
			continue
		}
		n, ok := c.Args[0].(float64)
		if !ok {
			continue
		}
		switch n {
		case 0:
			early = true
		case 1048576:
			loop = true
		case -1048576:
			late = true
		}
	}
	return
}

func TestCompiledRecordersRetryAfterALoopingInput(t *testing.T) {
	tests := []struct {
		name, runtime, file, param, source string
	}{
		{
			name: "java", runtime: "java", file: "Spin.java", param: "int",
			source: "public class Spin {\n  public static int spin(int n) {\n    if (n == 1048576) { while (true) {} }\n    return n + 1;\n  }\n}\n",
		},
		{
			name: "kotlin", runtime: "kotlinc", file: "Spin.kt", param: "int",
			source: "fun spin(n: Int): Int {\n  if (n == 1048576) { while (true) {} }\n  return n + 1\n}\n",
		},
		{
			name: "csharp", runtime: "dotnet", file: "Spin.cs", param: "int",
			source: "public static class Spin {\n  public static int spin(int n) {\n    if (n == 1048576) { while (true) {} }\n    return n + 1;\n  }\n}\n",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sum, list, _ := recordSpin(t, tc.runtime, tc.name, tc.file, tc.source, tc.param, "int", 120*time.Second)
			if sum.TimedOut != 1 {
				t.Fatalf("timed-out inputs = %d, want 1", sum.TimedOut)
			}
			early, loop, late := spinValues(list)
			if loop {
				t.Fatalf("the looping input was recorded: %+v", list)
			}
			if !early || !late {
				t.Fatalf("expected lines before and after the looping input: early=%v late=%v cases=%d", early, late, len(list))
			}
			if len(list) < 15 {
				t.Fatalf("earlier lines did not survive: only %d cases recorded", len(list))
			}
		})
	}
}

func TestCompiledRecordersRecordNormallyWithoutALoop(t *testing.T) {
	tests := []struct {
		name, runtime, file, param, source string
	}{
		{
			name: "java", runtime: "java", file: "Spin.java", param: "int",
			source: "public class Spin {\n  public static int spin(int n) { return n + 1; }\n}\n",
		},
		{
			name: "kotlin", runtime: "kotlinc", file: "Spin.kt", param: "int",
			source: "fun spin(n: Int): Int { return n + 1 }\n",
		},
		{
			name: "csharp", runtime: "dotnet", file: "Spin.cs", param: "int",
			source: "public static class Spin {\n  public static int spin(int n) { return n + 1; }\n}\n",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sum, list, _ := recordSpin(t, tc.runtime, tc.name, tc.file, tc.source, tc.param, "int", 120*time.Second)
			if sum.TimedOut != 0 {
				t.Fatalf("timed-out inputs = %d, want 0", sum.TimedOut)
			}
			early, loop, late := spinValues(list)
			if !early || !loop || !late || len(list) < 15 {
				t.Fatalf("normal recording lost cases: early=%v loop=%v late=%v cases=%d", early, loop, late, len(list))
			}
		})
	}
}
