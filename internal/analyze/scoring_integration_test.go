//go:build cgo

package analyze

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunWiresParsedLoopsAndDynamicCodeStatus(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	loop := "export function sum(xs: number[]): number {\n  let total = 0\n  for (const x of xs) {\n    total += x\n  }\n  return total\n}\n"
	if err := os.WriteFile(filepath.Join(root, "src", "loops.ts"), []byte(loop), 0o644); err != nil {
		t.Fatal(err)
	}
	dynamic := "export function run(source: string): unknown {\n  return eval(source)\n}\n"
	if err := os.WriteFile(filepath.Join(root, "src", "dynamic.ts"), []byte(dynamic), 0o644); err != nil {
		t.Fatal(err)
	}

	rep, err := Run(root)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]Unit{}
	for _, u := range rep.Units {
		byID[u.ID] = u
	}
	loops := byID["src/loops.ts"]
	if loops.Density <= 0 || loops.loops != 1 {
		t.Fatalf("loops unit did not carry its parsed loop into density: %+v", loops)
	}
	blocked := byID["src/dynamic.ts"]
	if blocked.Status != "blocked" || !strings.Contains(strings.Join(blocked.Notes, " | "), "dynamic code") {
		t.Fatalf("dynamic-code unit = %+v", blocked)
	}
}
