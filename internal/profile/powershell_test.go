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

func TestPowerShellFunctionsFindsFilterAndGlobal(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "f.ps1")
	if err := os.WriteFile(script, []byte("filter Double($n) { $n * 2 }\nfunction global:Hot($n) { $n }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := powershellFunctions(script)
	want := map[string]bool{"Double": true, "Hot": true}
	for _, n := range got {
		delete(want, n)
	}
	if len(want) != 0 {
		t.Fatalf("missing PowerShell functions: %v (got %v)", want, got)
	}
}

func TestIsPowerShellWorkload(t *testing.T) {
	cases := []struct {
		cmd  []string
		ok   bool
		file string
	}{
		{[]string{"pwsh", "-NoLogo", "-File", "x.ps1", "a"}, true, "x.ps1"},
		{[]string{"powershell", "x.ps1", "a"}, true, "x.ps1"},
		{[]string{"node", "x.ps1"}, false, ""},
		{[]string{"pwsh", "-Command", "1"}, false, ""},
	}
	for _, c := range cases {
		file, _, ok := isPowerShellWorkload(c.cmd)
		if ok != c.ok || file != c.file {
			t.Errorf("isPowerShellWorkload(%v) = (%q, %v), want (%q, %v)", c.cmd, file, ok, c.file, c.ok)
		}
	}
}
