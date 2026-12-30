package record

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

func requirePythonRecord(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
}

func runPythonSpin(t *testing.T, source string) (Summary, []cases.Case, time.Duration, string) {
	t.Helper()
	requirePythonRecord(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "spin.py"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	crate := filepath.Join(root, "port")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	unit := analyze.Unit{
		ID:    "src/spin.py",
		Files: []string{"src/spin.py"},
		Exports: []analyze.Export{{
			Name:    "spin",
			Params:  []ts.Param{{Name: "n", Type: "int"}},
			Returns: "int",
		}},
	}
	t.Setenv("GOLANG_ANYTHING_CASE_TIMEOUT", "0.3")
	t.Setenv("RUST_ANYTHING_CASE_TIMEOUT", "")
	start := time.Now()
	sum, err := Run(Options{CrateDir: crate, Unit: unit})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	list, err := cases.Read(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatalf("reading cases: %v", err)
	}
	timedOutRaw, readErr := os.ReadFile(filepath.Join(crate, "work", "timed-out.json"))
	if readErr != nil {
		t.Fatalf("reading timed-out.json: %v", readErr)
	}
	var entries []map[string]any
	if json.Unmarshal(timedOutRaw, &entries) != nil {
		t.Fatalf("timed-out.json is not a JSON array: %s", timedOutRaw)
	}
	if got := len(entries); got != sum.TimedOut {
		t.Fatalf("timed-out.json has %d entries, summary says %d", got, sum.TimedOut)
	}
	return sum, list, elapsed, string(timedOutRaw)
}

func TestPythonRecordRetriesAfterALoopingInput(t *testing.T) {
	sum, list, elapsed, timedOut := runPythonSpin(t, `def spin(n: int) -> int:
    if n == 1000000:
        while True:
            pass
    return n + 1
`)
	if elapsed > 30*time.Second {
		t.Fatalf("record waited %s for the looping input", elapsed)
	}
	if sum.TimedOut != 1 {
		t.Fatalf("timed-out inputs = %d, want 1", sum.TimedOut)
	}
	var early, late, loop bool
	for _, c := range list {
		n, ok := c.Args[0].(float64)
		if !ok {
			continue
		}
		switch n {
		case 0:
			early = true
		case 1000000:
			loop = true
		case -1000000:
			late = true
		}
	}
	if loop {
		t.Fatalf("the looping input was recorded: %+v", list)
	}
	if !early || !late {
		t.Fatalf("expected lines before and after the looping input: early=%v late=%v cases=%d", early, late, len(list))
	}
	if !strings.Contains(timedOut, `"index":6`) {
		t.Fatalf("timed-out.json does not name the stopped input: %s", timedOut)
	}
}

// The same recorder without a looping input records every case and reports no timeout. This is
// the positive control for the retry path.
func TestPythonRecordRecordsNormallyWithoutALoop(t *testing.T) {
	sum, list, elapsed, _ := runPythonSpin(t, `def spin(n: int) -> int:
    return n + 1
`)
	if elapsed > 30*time.Second {
		t.Fatalf("normal recording took %s", elapsed)
	}
	if sum.TimedOut != 0 {
		t.Fatalf("timed-out inputs = %d, want 0", sum.TimedOut)
	}
	var early, late bool
	for _, c := range list {
		n, ok := c.Args[0].(float64)
		if !ok {
			continue
		}
		if n == 0 {
			early = true
		}
		if n == -1000000 {
			late = true
		}
	}
	if !early || !late || len(list) < 5 {
		t.Fatalf("normal recording lost cases: early=%v late=%v cases=%d", early, late, len(list))
	}
}

func TestRecordRetriesAfterALoopingInputInScriptRecorders(t *testing.T) {
	tests := []struct {
		name, cmd, file, params, returns, source string
		hang, early, late                        float64
	}{
		{
			name: "node", cmd: "node", file: "spin.ts", params: "number", returns: "number",
			source: "export function spin(n: number): number {\n  if (n === 1000000) { while (true) {} }\n  return n + 1\n}\n",
			hang:   1000000, early: 0, late: -1000000,
		},
		{
			name: "ruby", cmd: "ruby", file: "spin.rb", params: "Integer", returns: "Integer",
			source: "def spin(n)\n  loop {} if n == 1000000\n  n + 1\nend\n",
			hang:   1000000, early: 0, late: -1000000,
		},
		{
			name: "php", cmd: "php", file: "spin.php", params: "int", returns: "int",
			source: "<?php\nfunction spin($n) {\n  if ($n == 1048576) { while (true) { usleep(100000); } }\n  return $n + 1;\n}\n",
			hang:   1048576, early: 0, late: 2147483647,
		},
		{
			name: "powershell", cmd: "pwsh", file: "spin.ps1", params: "int", returns: "int",
			source: "function spin($n) {\n  if ($n -eq 7) { while ($true) {} }\n  return $n + 1\n}\n",
			hang:   7, early: 0, late: 100,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := exec.LookPath(tc.cmd); err != nil {
				t.Skipf("%s is not installed", tc.cmd)
			}
			root := t.TempDir()
			if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "src", tc.file), []byte(tc.source), 0o644); err != nil {
				t.Fatal(err)
			}
			crate := filepath.Join(root, "port")
			if err := os.MkdirAll(crate, 0o755); err != nil {
				t.Fatal(err)
			}
			unit := analyze.Unit{
				ID:    "src/" + tc.file,
				Files: []string{"src/" + tc.file},
				Exports: []analyze.Export{{
					Name:    "spin",
					Params:  []ts.Param{{Name: "n", Type: tc.params}},
					Returns: tc.returns,
				}},
			}
			t.Setenv("GOLANG_ANYTHING_CASE_TIMEOUT", "0.3")
			t.Setenv("RUST_ANYTHING_CASE_TIMEOUT", "")
			start := time.Now()
			sum, err := Run(Options{CrateDir: crate, Unit: unit})
			if err != nil {
				for _, name := range []string{"record-part.jsonl", "record-progress", "record-flags.json"} {
					if raw, readErr := os.ReadFile(filepath.Join(crate, "work", name)); readErr == nil {
						t.Logf("%s: %s", name, raw)
					}
				}
				t.Fatalf("record: %v", err)
			}
			if elapsed := time.Since(start); elapsed > 30*time.Second {
				t.Fatalf("record waited %s for the looping input", elapsed)
			}
			if sum.TimedOut != 1 {
				t.Fatalf("timed-out inputs = %d, want 1", sum.TimedOut)
			}
			list, err := cases.Read(filepath.Join(crate, "cases.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			var early, late, loop bool
			for _, c := range list {
				n, ok := c.Args[0].(float64)
				if !ok {
					continue
				}
				switch n {
				case tc.hang:
					loop = true
				case tc.early:
					early = true
				case tc.late:
					late = true
				}
			}
			if loop {
				t.Fatalf("the looping input was recorded: %+v", list)
			}
			if !early || !late {
				t.Fatalf("expected lines before and after the looping input: early=%v late=%v cases=%d", early, late, len(list))
			}
		})
	}
}
