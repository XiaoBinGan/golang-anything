package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMapPlanDryRunPrintsLifecycleWithoutWriting(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "util.ts"), []byte("export function add(a: number, b: number) { return a + b }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, errOut := runWith(t, "map", "--plan", "--dry-run", root)
	for _, want := range []string{
		"# Port map: ",
		"| Stage | Done | Progress |",
		"**Next:**",
		"## Ports",
		"## Not ported yet",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("map --plan misses %q:\n%s", want, out)
		}
	}
	if !strings.Contains(errOut, "Nothing written: --dry-run.") {
		t.Errorf("stderr = %q", errOut)
	}
	if _, err := os.Stat(filepath.Join(root, "PORT-MAP.md")); !os.IsNotExist(err) {
		t.Fatalf("dry run wrote PORT-MAP.md: %v", err)
	}
}
