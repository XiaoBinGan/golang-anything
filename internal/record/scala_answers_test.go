package record

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestScalaAnswersSourceRunsSuppliedCalls(t *testing.T) {
	if _, err := exec.LookPath("scala-cli"); err != nil {
		t.Skip("scala-cli is not installed")
	}
	dir := t.TempDir()
	unit := filepath.Join(dir, "Calc.scala")
	if err := os.WriteFile(unit, []byte("object Calc { def twice(n: Int): Int = n * 2 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out.jsonl")
	script := filepath.Join(dir, "answers.scala")
	src := ScalaAnswersSource([]ScalaCall{{Fn: "twice", Path: "Calc.twice", Args: []any{float64(3)}, Types: []string{"Int"}}})
	if err := os.WriteFile(script, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("scala-cli", "run", "--server=false", script, unit, "--", out)
	cmd.Env = append(os.Environ(), ScalaEnv()...)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("scala-cli: %v\n%s", err, b)
	}
	raw, _ := os.ReadFile(out)
	if !strings.Contains(string(raw), `"ok":6`) {
		t.Fatalf("answers = %s", raw)
	}
}
