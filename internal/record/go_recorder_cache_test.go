package record

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeRecorderCacheModule(t *testing.T, driverDir, packageDir, value string) {
	t.Helper()
	writeGoFile(t, filepath.Join(driverDir, "go.mod"), "module example.com/recordercache\n\ngo 1.21\n")
	writeGoFile(t, filepath.Join(driverDir, "main.go"), "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Print("+value+") }\n")
	writeGoFile(t, filepath.Join(packageDir, "unit.go"), "package unit\n\nfunc Value() string { return "+value+" }\n")
}

func runRecordCacheModule(t *testing.T, driverDir, work, packageDir string) string {
	t.Helper()
	cmd, err := goRecorderCommand(context.Background(), driverDir, work, packageDir)
	if err != nil {
		t.Fatalf("goRecorderCommand: %v", err)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("generated recorder: %v\n%s", err, out)
	}
	return strings.TrimSpace(string(out))
}

// A changed generated recorder or unit source must rebuild. The same generated module with the
// same inputs is answered from the content-addressed cache instead of invoking `go run` each time.
func TestGoRecorderCacheRebuildsOnSourceChanges(t *testing.T) {
	requireGo(t)
	driverDir := t.TempDir()
	work := t.TempDir()
	packageDir := t.TempDir()
	writeRecorderCacheModule(t, driverDir, packageDir, `"one"`)
	if got := runRecordCacheModule(t, driverDir, work, packageDir); got != "one" {
		t.Fatalf("first recorder output = %q, want one", got)
	}
	if got := runRecordCacheModule(t, driverDir, work, packageDir); got != "one" {
		t.Fatalf("cached recorder output = %q, want one", got)
	}
	writeRecorderCacheModule(t, driverDir, packageDir, `"two"`)
	if got := runRecordCacheModule(t, driverDir, work, packageDir); got != "two" {
		t.Fatalf("recorder output after source change = %q, want two", got)
	}
	entries, err := os.ReadDir(filepath.Join(work, "cache"))
	if err != nil {
		t.Fatal(err)
	}
	built := 0
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "go-recorder-") {
			built++
		}
	}
	if built < 2 {
		t.Fatalf("cache holds %d recorder builds, want one per source state", built)
	}
}

func TestGoRecorderFingerprintUsesUnitAndGeneratedSources(t *testing.T) {
	requireGo(t)
	driverDir := t.TempDir()
	packageDir := t.TempDir()
	writeRecorderCacheModule(t, driverDir, packageDir, `"one"`)
	first, err := goRecorderFingerprint(driverDir, packageDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packageDir, "unit_test.go"), []byte("package unit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packageDir, "ignored.txt"), []byte("not Go"), 0o644); err != nil {
		t.Fatal(err)
	}
	same, err := goRecorderFingerprint(driverDir, packageDir)
	if err != nil {
		t.Fatal(err)
	}
	if same != first {
		t.Fatal("non-build files changed the recorder cache key")
	}
	if err := os.WriteFile(filepath.Join(packageDir, "unit.go"), []byte("package unit\n\nfunc Value() string { return \"changed\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err := goRecorderFingerprint(driverDir, packageDir)
	if err != nil {
		t.Fatal(err)
	}
	if changed == first {
		t.Fatal("a changed unit source produced the same recorder cache key")
	}
}

func BenchmarkGoRecorderFingerprint(b *testing.B) {
	driverDir := b.TempDir()
	packageDir := b.TempDir()
	writeGoFile(b, filepath.Join(driverDir, "go.mod"), "module example.com/recordercache\n\ngo 1.21\n")
	writeGoFile(b, filepath.Join(driverDir, "main.go"), "package main\n\nfunc main() {}\n")
	writeGoFile(b, filepath.Join(packageDir, "unit.go"), "package unit\n\nfunc Value() string { return \"one\" }\n")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := goRecorderFingerprint(driverDir, packageDir); err != nil {
			b.Fatal(err)
		}
	}
}
