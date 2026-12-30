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
	sum, err := Run(Options{CrateDir: crate, Unit: unit, AllowDropped: 1})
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
			sum, err := Run(Options{CrateDir: crate, Unit: unit, AllowDropped: 1})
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

// A recording that loses inputs within its explicit allowance completes and keeps the count in
// its summary and recorded-from.json. With the strict default, or an allowance below the loss,
// the last good recording is left untouched.
func TestHostRecordAllowDroppedAccountsForTimeouts(t *testing.T) {
	requirePythonRecord(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "spin.py"), []byte(`def spin(n: int) -> int:
    if n == 1000000 or n == -1000000:
        while True:
            pass
    return n + 1
`), 0o644); err != nil {
		t.Fatal(err)
	}
	crate := filepath.Join(root, "port")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	unit := analyze.Unit{
		ID: "src/spin.py", Files: []string{"src/spin.py"},
		Exports: []analyze.Export{{Name: "spin", Params: []ts.Param{{Name: "n", Type: "int"}}, Returns: "int"}},
	}
	t.Setenv("GOLANG_ANYTHING_CASE_TIMEOUT", "0.2")
	t.Setenv("RUST_ANYTHING_CASE_TIMEOUT", "")
	old := []byte(`{"fn":"old","args":[7],"ok":8}` + "\n")
	path := filepath.Join(crate, "cases.jsonl")
	if err := os.WriteFile(path, old, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, allowed := range []int{0, 1} {
		if _, err := Run(Options{CrateDir: crate, Unit: unit, AllowDropped: allowed}); err == nil {
			t.Fatalf("record with allowance %d accepted two dropped inputs", allowed)
		} else if !strings.Contains(err.Error(), "2 of ") || !strings.Contains(err.Error(), "The previous cases.jsonl was kept.") {
			t.Fatalf("refusal with allowance %d = %v", allowed, err)
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != string(old) {
			t.Fatalf("failed record changed the old recording: %q, %v", got, err)
		}
	}
	sum, err := Run(Options{CrateDir: crate, Unit: unit, AllowDropped: 2})
	if err != nil {
		t.Fatalf("record with allowance 2: %v", err)
	}
	if sum.Dropped != 2 || sum.TimedOut != 2 || sum.Generated <= sum.Dropped || sum.Cases == 0 {
		t.Fatalf("summary = %+v, want two dropped timeouts and the remaining cases", sum)
	}
	metaRaw, err := os.ReadFile(filepath.Join(crate, "recorded-from.json"))
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if err := json.Unmarshal(metaRaw, &meta); err != nil {
		t.Fatal(err)
	}
	if int(meta["generated"].(float64)) != sum.Generated || int(meta["dropped"].(float64)) != 2 {
		t.Fatalf("recorded-from counts = generated %v dropped %v, summary %+v", meta["generated"], meta["dropped"], sum)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) == string(old) || !strings.Contains(string(got), `"fn": "spin"`) {
		t.Fatalf("accepted record did not install the new cases: %q, %v", got, err)
	}
}

// runNativeSpin records one function through a generated native harness (Rust, C or C++), with a
// short per-case limit, and returns the summary, the recorded cases and the wall time.
func runNativeSpin(t *testing.T, runtime, file, source, paramType, returns string) (Summary, []cases.Case, time.Duration) {
	t.Helper()
	tool := map[string]string{"rust": "rustc", "c": "clang", "cpp": "clang++"}[runtime]
	if _, err := exec.LookPath(tool); err != nil {
		t.Skipf("%s is not installed", tool)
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
			Params:  []ts.Param{{Name: "n", Type: paramType}},
			Returns: returns,
		}},
	}
	t.Setenv("GOLANG_ANYTHING_CASE_TIMEOUT", "0.3")
	t.Setenv("RUST_ANYTHING_CASE_TIMEOUT", "")
	start := time.Now()
	sum, err := Run(Options{CrateDir: crate, Unit: unit, AllowDropped: 1})
	elapsed := time.Since(start)
	if err != nil {
		for _, name := range []string{"record-part.jsonl", "record-progress", "record-flags.json", "cases.jsonl.staged", "timed-out.json"} {
			if raw, readErr := os.ReadFile(filepath.Join(crate, "work", name)); readErr == nil {
				t.Logf("%s: %s", name, raw)
			}
		}
		t.Fatalf("record %s: %v", runtime, err)
	}
	list, err := cases.Read(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatalf("reading cases: %v", err)
	}
	return sum, list, elapsed
}

func TestNativeRecordRetriesAfterALoopingInput(t *testing.T) {
	tests := []struct {
		name, file, source, params, returns string
		hang, early, late                   float64
		wantCases                           int
	}{
		{
			name: "rust", file: "spin.rs", params: "i64", returns: "i64",
			source: "pub fn spin(n: i64) -> i64 {\n    if n == 12345 { loop {} }\n    n + 1\n}\n",
			hang:   12345, early: 0, late: -9223372036854775808, wantCases: 9,
		},
		{
			name: "c", file: "spin.c", params: "int", returns: "int",
			source: "int spin(int n) {\n    if (n == 1048576) { while (1) {} }\n    return n + 1;\n}\n",
			hang:   1048576, early: 0, late: -1048576, wantCases: 16,
		},
		{
			name: "cpp", file: "spin.cpp", params: "int", returns: "int",
			source: "int spin(int n) {\n    if (n == 1048576) { while (1) {} }\n    return n + 1;\n}\n",
			hang:   1048576, early: 0, late: -1048576, wantCases: 16,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sum, list, elapsed := runNativeSpin(t, tc.name, tc.file, tc.source, tc.params, tc.returns)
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
				case tc.early:
					early = true
				case tc.hang:
					loop = true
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
			if len(list) != tc.wantCases {
				t.Fatalf("recorded %d cases, want %d (the earlier lines must survive and only the looping one be left out)", len(list), tc.wantCases)
			}
		})
	}
}

// Without a looping input the native recorders write every case and report no timeout. This is the
// positive control for the retry path.
func TestNativeRecordRecordsNormallyWithoutALoop(t *testing.T) {
	tests := []struct {
		name, file, source, params, returns string
		early, late                         float64
		wantCases                           int
	}{
		{
			name: "rust", file: "spin.rs", params: "i64", returns: "i64",
			source: "pub fn spin(n: i64) -> i64 {\n    n + 1\n}\n",
			early:  0, late: 12345, wantCases: 10,
		},
		{
			name: "c", file: "spin.c", params: "int", returns: "int",
			source: "int spin(int n) {\n    return n + 1;\n}\n",
			early:  0, late: 1048576, wantCases: 17,
		},
		{
			name: "cpp", file: "spin.cpp", params: "int", returns: "int",
			source: "int spin(int n) {\n    return n + 1;\n}\n",
			early:  0, late: 1048576, wantCases: 17,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sum, list, elapsed := runNativeSpin(t, tc.name, tc.file, tc.source, tc.params, tc.returns)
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
				if n == tc.early {
					early = true
				}
				if n == tc.late {
					late = true
				}
			}
			if !early || !late || len(list) != tc.wantCases {
				t.Fatalf("normal recording lost cases: early=%v late=%v cases=%d want=%d", early, late, len(list), tc.wantCases)
			}
		})
	}
}
