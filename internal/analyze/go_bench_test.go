package analyze

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeGoBenchFixture(t testing.TB, root string, packages, filesPerPackage int) {
	t.Helper()
	for p := 0; p < packages; p++ {
		dir := filepath.Join(root, fmt.Sprintf("pkg%02d", p))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for f := 0; f < filesPerPackage; f++ {
			name := fmt.Sprintf("file%02d.go", f)
			src := fmt.Sprintf("package pkg%02d\n\n// Fn%02d_%02d is exported so this file belongs to a bridge unit.\nfunc Fn%02d_%02d(x int) int { return x + %d }\n", p, p, f, p, f, f)
			if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestGoPackagesAreDeterministicAcrossWorkers(t *testing.T) {
	root := t.TempDir()
	writeGoBenchFixture(t, root, 6, 6)
	var first []Unit
	for run := 0; run < 4; run++ {
		report, err := Run(root)
		if err != nil {
			t.Fatal(err)
		}
		if run == 0 {
			first = report.Units
			continue
		}
		if !reflect.DeepEqual(report.Units, first) {
			t.Fatalf("run %d produced different units:\nfirst: %+v\nnow:   %+v", run, first, report.Units)
		}
	}
	if len(first) != 6 {
		t.Fatalf("units = %d, want 6 packages", len(first))
	}
	for _, unit := range first {
		if len(unit.Files) != 6 || len(unit.Exports) != 6 {
			t.Fatalf("unit %s has %d files and %d exports, want 6 of each", unit.ID, len(unit.Files), len(unit.Exports))
		}
	}
}

func BenchmarkGoUnitsByPackage(b *testing.B) {
	root := b.TempDir()
	writeGoBenchFixture(b, root, 12, 12)
	var files []string
	if err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || filepath.Ext(path) != ".go" {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	}); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		units, err := goUnitsByPackage(root, files)
		if err != nil {
			b.Fatal(err)
		}
		if len(units) != 12 {
			b.Fatalf("units = %d, want 12", len(units))
		}
	}
}
