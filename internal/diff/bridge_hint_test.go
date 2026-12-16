package diff

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunDriverNamesTheMissingBridgeStep(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "port.go"), []byte("package port\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := runDriver(dir)
	if err == nil {
		t.Fatal("runDriver succeeded without answer.go")
	}
	if !strings.Contains(err.Error(), "golang-anything bridge") || !strings.Contains(err.Error(), "answer.go") {
		t.Fatalf("error does not name the missing bridge step: %v", err)
	}
	if strings.Contains(err.Error(), "before gate") {
		t.Errorf("the hint is shared by report and fuzz too, so it must not say before gate: %v", err)
	}
}

func TestRunDriverStillNamesTheMissingPort(t *testing.T) {
	_, err := runDriver(t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "has no port.go") {
		t.Fatalf("error = %v, want the missing port.go message", err)
	}
}
