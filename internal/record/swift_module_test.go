package record

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func TestSwiftModuleSourcesCollectsSupportFiles(t *testing.T) {
	root := t.TempDir()
	core := filepath.Join(root, "Sources", "TextDiff", "Core")
	support := filepath.Join(root, "Sources", "TextDiff", "Support")
	if err := os.MkdirAll(core, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(support, 0o755); err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(core, "JaroWinkler.swift")
	if err := os.WriteFile(unit, []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	helper := filepath.Join(support, "JaroWinklerScoring.swift")
	if err := os.WriteFile(helper, []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(core, "Other.swift"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	got := SwiftModuleSources(unit)
	sort.Strings(got)
	want := []string{helper, filepath.Join(core, "Other.swift")}
	sort.Strings(want)
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got %v, want %v", got, want)
		}
	}
	if s := SwiftModuleSources(filepath.Join(t.TempDir(), "plain.swift")); len(s) != 0 {
		t.Errorf("plain unit outside Sources should have no module siblings, got %v", s)
	}
}
