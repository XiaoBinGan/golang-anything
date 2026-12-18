package profile

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestBashProfilerFindsHotFunction(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	dir := t.TempDir()
	script := "hot() {\n  local s=0\n  for i in $(seq 1 200); do s=$((s+i)); done\n  echo $s\n}\nhot\n"
	if err := os.WriteFile(filepath.Join(dir, "hot.sh"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := Run(Options{Repo: dir, Command: []string{"bash", "hot.sh"}, Top: 5})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, h := range rep.Hot {
		if h.Function == "hot" && h.File == "hot.sh" {
			found = true
		}
	}
	if !found {
		t.Fatalf("profile did not report hot: %+v", rep.Hot)
	}
}
