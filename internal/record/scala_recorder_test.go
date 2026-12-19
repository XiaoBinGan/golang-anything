package record

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

func TestScalaRecorderRunsObjectMethod(t *testing.T) {
	if _, err := exec.LookPath("scala-cli"); err != nil {
		t.Skip("scala-cli is not installed")
	}
	dir := t.TempDir()
	unit := "object Calc {\n  def twice(n: Int): Int = n * 2\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "Calc.scala"), []byte(unit), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := `{"unit":"Calc.scala","crate":"example.com/calc","files":["Calc.scala"],"exports":[{"name":"twice","params":["Int"],"returns":"Int","line":2,"blocked":"","receiver":"Calc"}]}`
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	u := analyze.Unit{ID: "Calc.scala", Files: []string{"Calc.scala"}, Exports: []analyze.Export{{Name: "twice", Method: true, Receiver: "Calc", Params: []ts.Param{{Name: "n", Type: "Int"}}, Returns: "Int", Line: 2}}}
	sum, err := Run(Options{CrateDir: dir, Unit: u})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if sum.Cases == 0 {
		t.Fatalf("no cases recorded")
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "cases.jsonl"))
	if !strings.Contains(string(raw), `"fn":"twice"`) || !strings.Contains(string(raw), `"ok":`) {
		t.Fatalf("unexpected cases: %s", raw)
	}
	cov, err := os.ReadFile(filepath.Join(dir, "coverage.json"))
	if err != nil {
		t.Fatalf("coverage: %v", err)
	}
	if !strings.Contains(string(cov), `"measured": true`) {
		t.Fatalf("unexpected coverage: %s", cov)
	}
}
