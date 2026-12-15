package diff

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheatGuardReportsSpawnAndReading(t *testing.T) {
	dir := t.TempDir()
	src := `package port

import "os/exec"

var _ = "cases.jsonl"

func look() {
	_, _ = exec.Command("node", "orig.js").Run()
}
`
	if err := os.WriteFile(filepath.Join(dir, "port.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(CheatGuard(dir), "\n")
	for _, want := range []string{"imports os/exec", "reads the recording"} {
		if !strings.Contains(got, want) {
			t.Errorf("CheatGuard did not report %q:\n%s", want, got)
		}
	}
}

func TestCheatGuardAllowsTheDriverAndACleanPort(t *testing.T) {
	dir := t.TempDir()
	port := `package port

func f(x string) string { return x }
`
	answer := `package port

const _ = "cases.jsonl" // the generated answer.go may name the file
`
	if err := os.WriteFile(filepath.Join(dir, "port.go"), []byte(port), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "answer.go"), []byte(answer), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := CheatGuard(dir); len(got) != 0 {
		t.Errorf("CheatGuard flagged a clean port or the generated answer.go: %v", got)
	}
}
