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

type retryMiscCase struct {
	name, cmd, file, source, receiver string
	hang, early, late                 float64
}

func retryMiscCases(loop bool) []retryMiscCase {
	bashSource := `spin() {
  if [ "$1" = "1048576" ]; then while :; do :; done; fi
  echo $(( $1 + 1 ))
}
`
	luaSource := `function spin(n)
  if n == 1048576 then while true do end end
  return n + 1
end
`
	scalaSource := `object Spin {
  def spin(n: Int): Int = {
    if (n == 1048576) { while (true) {} }
    n + 1
  }
}
`
	elixirSource := `defmodule Spin do
  def spin(n) do
    if n == 1048576 do
      spin(n)
    else
      n + 1
    end
  end
end
`
	cases := []retryMiscCase{
		{name: "bash", cmd: "bash", file: "spin.sh", source: bashSource},
		{name: "lua", cmd: "luajit", file: "spin.lua", source: luaSource},
		{name: "scala", cmd: "scala-cli", file: "Spin.scala", source: scalaSource, receiver: "Spin"},
		{name: "elixir", cmd: "elixir", file: "spin.ex", source: elixirSource, receiver: "Spin"},
	}
	for i := range cases {
		cases[i].hang, cases[i].early, cases[i].late = 1048576, 0, 2147483647
		if !loop {
			switch cases[i].name {
			case "bash":
				cases[i].source = "spin() { echo $(( $1 + 1 )); }\n"
			case "lua":
				cases[i].source = "function spin(n)\n  return n + 1\nend\n"
			case "scala":
				cases[i].source = "object Spin {\n  def spin(n: Int): Int = n + 1\n}\n"
			case "elixir":
				cases[i].source = "defmodule Spin do\n  def spin(n), do: n + 1\nend\n"
			}
		}
	}
	return cases
}

func runRetryMisc(t *testing.T, tc retryMiscCase, allowDropped int) (Summary, []cases.Case, time.Duration, string) {
	t.Helper()
	if tc.name == "lua" {
		if _, err := exec.LookPath("luajit"); err != nil {
			if _, err2 := exec.LookPath("lua"); err2 != nil {
				t.Skip("neither luajit nor lua is installed")
			}
		}
	} else if _, err := exec.LookPath(tc.cmd); err != nil {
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
	export := analyze.Export{
		Name:    "spin",
		Params:  []ts.Param{{Name: "n", Type: "int"}},
		Returns: "int",
	}
	if tc.receiver != "" {
		export.Method, export.Receiver = true, tc.receiver
	}
	unit := analyze.Unit{ID: "src/" + tc.file, Files: []string{"src/" + tc.file}, Exports: []analyze.Export{export}}
	// The manifest is what a scaffolded crate carries; recording ends by checking
	// the unit against it and saving the counts beside it.
	manifest := map[string]any{
		"unit": "src/" + tc.file, "crate": "example.com/spin", "files": []string{"src/" + tc.file},
		"exports": []map[string]any{{
			"name": "spin", "params": []string{"int"}, "returns": "int", "line": 0, "blocked": "",
			"receiver": tc.receiver, "extension": false, "throw_lines": []int{},
		}},
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOLANG_ANYTHING_CASE_TIMEOUT", "0.3")
	t.Setenv("RUST_ANYTHING_CASE_TIMEOUT", "")
	start := time.Now()
	sum, err := Run(Options{CrateDir: crate, Unit: unit, AllowDropped: allowDropped})
	elapsed := time.Since(start)
	if err != nil {
		for _, name := range []string{"record-part.jsonl", "record-progress", "record-flags.json", "cases.jsonl.staged", "timed-out.json"} {
			if raw, readErr := os.ReadFile(filepath.Join(crate, "work", name)); readErr == nil {
				t.Logf("%s: %s", name, raw)
			}
		}
		t.Fatalf("record %s: %v", tc.name, err)
	}
	list, err := cases.Read(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatalf("reading %s cases: %v", tc.name, err)
	}
	return sum, list, elapsed, crate
}

// Each recorder stops only the looping input, keeps the lines written before it, records the
// inputs after it and does not leave the recorder hanging.
func TestRemainingRecordRetriesAfterALoopingInput(t *testing.T) {
	for _, tc := range retryMiscCases(true) {
		t.Run(tc.name, func(t *testing.T) {
			sum, list, elapsed, crate := runRetryMisc(t, tc, 1)
			if elapsed > 60*time.Second {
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
			timedOut, err := os.ReadFile(filepath.Join(crate, "work", "timed-out.json"))
			if err != nil {
				t.Fatalf("reading timed-out.json: %v", err)
			}
			if !strings.Contains(string(timedOut), `"index":7`) {
				t.Fatalf("timed-out.json does not name the stopped input: %s", timedOut)
			}
		})
	}
}

// Without a looping input the retry protocol changes nothing: every generated input is
// recorded and no timeout is reported.
func TestRemainingRecordNormallyWithoutALoop(t *testing.T) {
	for _, tc := range retryMiscCases(false) {
		t.Run(tc.name, func(t *testing.T) {
			sum, list, elapsed, _ := runRetryMisc(t, tc, 0)
			if elapsed > 60*time.Second {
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
			if !early || !late || len(list) < 5 {
				t.Fatalf("normal recording lost cases: early=%v late=%v cases=%d", early, late, len(list))
			}
		})
	}
}
