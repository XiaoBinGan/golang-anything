//go:build cgo

package analyze

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The decorator helper has to reach the report a person reads: the AlreadyCompiled
// risk and its catalog guidance belong to the Python unit that holds those defs.
func TestAnalyzeReportsAlreadyCompiledPythonRisks(t *testing.T) {
	root := t.TempDir()
	src := "import numba\n\n@numba.njit(\n    cache=True,\n)\ndef step(x, dt):\n    return x + dt\n\n@staticmethod\ndef plain():\n    pass\n\n@property\n@njit\ndef energy(s):\n    return s\n\ndef plain_export(x):\n    return x\n"
	if err := os.WriteFile(filepath.Join(root, "steps.py"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := Run(root)
	if err != nil {
		t.Fatal(err)
	}
	var unit *Unit
	for i := range rep.Units {
		if rep.Units[i].ID == "steps.py" {
			unit = &rep.Units[i]
		}
	}
	if unit == nil {
		t.Fatalf("steps.py missing from report: %+v", rep.Units)
	}
	var lines []string
	for _, risk := range unit.Risks {
		if risk.Kind == "already-compiled" {
			lines = risk.Lines
			if risk.Weight != 3 {
				t.Errorf("already-compiled weight = %g, want 3", risk.Weight)
			}
		}
	}
	joined := strings.Join(lines, "\n")
	for _, want := range []string{
		"steps.py:6 numba compiles `step` to machine code",
		"steps.py:15 numba compiles `energy` to machine code",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("compiled risk lines missing %q:\n%s", want, joined)
		}
	}
	guide := rep.RiskGuide()
	found := false
	for _, entry := range guide {
		if entry.ID == "already-compiled" {
			found = true
			if !strings.Contains(entry.Guidance, "numba") || !strings.Contains(entry.Guidance, "Go port") {
				t.Errorf("already-compiled guidance = %q", entry.Guidance)
			}
		}
	}
	if !found {
		t.Errorf("risk guide lacks already-compiled: %+v", guide)
	}
}
