package record

import (
	"encoding/json"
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

func TestBashBenchSourceTimesRecordedCalls(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	if b, err := exec.Command("bash", "-c", `test -n "$EPOCHREALTIME"`).CombinedOutput(); err != nil {
		t.Skipf("bash lacks EPOCHREALTIME: %s", b)
	}
	dir := t.TempDir()
	unit := filepath.Join(dir, "text.sh")
	if err := os.WriteFile(unit, []byte("twice() { echo $(( $1 * 2 )); }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "rows.json")
	script := filepath.Join(dir, "bench.sh")
	list := []cases.Case{{Fn: "twice", Args: []any{float64(2)}}, {Fn: "twice", Args: []any{float64(3)}}}
	if err := os.WriteFile(script, []byte(BashBenchSource(unit, list, 5, 2)), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, err := exec.Command("bash", script, out).CombinedOutput(); err != nil {
		t.Fatalf("bash: %v\n%s", err, b)
	}
	var rows []struct {
		Name  string  `json:"name"`
		Cases int     `json:"cases"`
		NS    float64 `json:"ns"`
	}
	raw, _ := os.ReadFile(out)
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatalf("rows JSON: %v: %s", err, raw)
	}
	if len(rows) != 1 || rows[0].Name != "twice" || rows[0].Cases != 2 || rows[0].NS < 0 {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestBashRecorderWritesLineCoverage(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	if b, err := exec.Command("bash", "-c", `[ "${BASH_VERSINFO[0]}" -gt 4 ] || { [ "${BASH_VERSINFO[0]}" -eq 4 ] && [ "${BASH_VERSINFO[1]}" -ge 1 ]; }`).CombinedOutput(); err != nil {
		t.Skipf("bash lacks BASH_XTRACEFD support: %s", b)
	}
	dir := t.TempDir()
	unit := filepath.Join(dir, "text.sh")
	if err := os.WriteFile(unit, []byte("twice() {\n  echo $(( $1 * 2 ))\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out.jsonl")
	trace := filepath.Join(dir, "trace.log")
	plan := map[string]planEntry{"twice": {Types: []string{"any"}}}
	script := filepath.Join(dir, "record.sh")
	if err := os.WriteFile(script, []byte(bashRecorder(plan, unit, nil)), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, err := exec.Command("bash", script, out, trace).CombinedOutput(); err != nil {
		t.Fatalf("bash: %v\n%s", err, b)
	}
	writeBashCoverage(trace, unit, dir)
	raw, err := os.ReadFile(filepath.Join(dir, "coverage.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cov struct {
		Measured bool `json:"measured"`
		Covered  int  `json:"covered"`
	}
	if err := json.Unmarshal(raw, &cov); err != nil {
		t.Fatal(err)
	}
	if !cov.Measured || cov.Covered == 0 {
		t.Fatalf("coverage = %+v (%s)", cov, raw)
	}
}
