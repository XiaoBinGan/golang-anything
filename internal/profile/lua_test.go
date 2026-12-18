package profile

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestLuaProfilerFindsHotFunction(t *testing.T) {
	interp, err := exec.LookPath("luajit")
	if err != nil {
		t.Skip("luajit is not installed")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hot.lua"), []byte("local function hot(n)\n  local s = 0\n  for i = 1, n do s = s + i end\n  return s\nend\nfor j = 1, 200 do hot(1000) end\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := Run(Options{Repo: dir, Command: []string{interp, "hot.lua"}, Top: 5})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, h := range rep.Hot {
		if h.Function == "hot" {
			found = true
			if h.File != "hot.lua" {
				t.Errorf("hot file = %q, want hot.lua", h.File)
			}
		}
	}
	if !found {
		t.Fatalf("profile did not report hot: %+v", rep.Hot)
	}
}
