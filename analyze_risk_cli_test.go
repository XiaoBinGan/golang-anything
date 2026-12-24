package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The text plan has to carry the catalog guidance for the risks it printed, not
// only the per-unit evidence lines.
func TestAnalyzeTextPrintsRiskGuideForReportedRisks(t *testing.T) {
	dir := t.TempDir()
	src := "export function format(n: number): string { return n.toFixed(2) }\n"
	if err := os.WriteFile(filepath.Join(dir, "unit.ts"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	out, errOut := runWith(t, "analyze", dir)
	if strings.TrimSpace(errOut) != "" {
		t.Fatalf("analyze stderr = %q", errOut)
	}
	riskAt := strings.Index(out, "## Risks in `unit.ts`")
	guideAt := strings.Index(out, "## Risk guide")
	if riskAt < 0 || guideAt < 0 || guideAt < riskAt {
		t.Fatalf("risk guide missing or out of order:\n%s", out)
	}
	for _, want := range []string{
		"- **Number semantics** (Low):",
		"JS numbers are f64",
		"toFixed",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("analyze text missing %q:\n%s", want, out)
		}
	}
}

func TestAnalyzeTextOmitsRiskGuideWithoutRisks(t *testing.T) {
	dir := t.TempDir()
	src := "export function add(a: number, b: number): number { return a + b }\n"
	if err := os.WriteFile(filepath.Join(dir, "unit.ts"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	out, errOut := runWith(t, "analyze", dir)
	if strings.TrimSpace(errOut) != "" {
		t.Fatalf("analyze stderr = %q", errOut)
	}
	if strings.Contains(out, "## Risk guide") {
		t.Errorf("risk guide printed for a clean plan:\n%s", out)
	}
}
