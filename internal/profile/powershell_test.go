package profile

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestPowerShellProfilerFindsHotFunction(t *testing.T) {
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh is not installed")
	}
	dir := t.TempDir()
	src := "function hot($n) { $s = 0; for ($i = 0; $i -lt $n; $i++) { $s += $i }; return $s }\n$s = 0\nfor ($j = 0; $j -lt 20000; $j++) { $s += hot(100) }\nWrite-Output $s\n"
	script := filepath.Join(dir, "hot.ps1")
	if err := os.WriteFile(script, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := Run(Options{Repo: dir, Command: []string{pwsh, "-NoLogo", "-File", script}, Top: 5})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range rep.Hot {
		if h.Function == "hot" && h.File == "hot.ps1" {
			return
		}
	}
	t.Fatalf("profile did not report hot in hot.ps1: %+v", rep.Hot)
}
