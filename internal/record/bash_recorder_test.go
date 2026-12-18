package record

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
)

func TestBashRecorderRunsFunctionAndInputs(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	dir := t.TempDir()
	unit := filepath.Join(dir, "text.sh")
	if err := os.WriteFile(unit, []byte("twice() {\n  echo $(( $1 * 2 ))\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out.jsonl")
	plan := map[string]planEntry{"twice": {Types: []string{"any"}}}
	script := filepath.Join(dir, "record.sh")
	if err := os.WriteFile(script, []byte(bashRecorder(plan, unit, nil, []inputCall{{Fn: "twice", Args: []any{float64(21)}}})), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, err := exec.Command("bash", script, out).CombinedOutput(); err != nil {
		t.Fatalf("bash: %v\n%s", err, b)
	}
	list, err := cases.Read(out)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range list {
		if c.Fn == "twice" && len(c.Args) == 1 && c.Args[0] == float64(21) && c.Ok == "42" {
			found = true
		}
	}
	if !found {
		t.Fatalf("did not record twice(21)=42 in %+v", list)
	}
}

func TestBashAnswersSourceRunsSuppliedCalls(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	dir := t.TempDir()
	unit := filepath.Join(dir, "text.sh")
	if err := os.WriteFile(unit, []byte("twice() { echo $(( $1 * 2 )); }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "answers.jsonl")
	script := filepath.Join(dir, "answers.sh")
	if err := os.WriteFile(script, []byte(BashAnswersSource(unit, []BashCall{{Fn: "twice", Args: []any{float64(21)}, Types: []string{"any"}}})), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, err := exec.Command("bash", script, out).CombinedOutput(); err != nil {
		t.Fatalf("bash: %v\n%s", err, b)
	}
	list, err := cases.Read(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Fn != "twice" || list[0].Ok != "42" {
		t.Fatalf("answers = %+v", list)
	}
}
