package diff

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/toolchain"
)

func writeDriverCacheFixture(t testing.TB, crate, value string) {
	t.Helper()
	files := map[string]string{
		"go.mod":               "module example.com/drivercache\n\ngo 1.21\n",
		"port/port.go":         "package port\n\nfunc Value() string { return " + value + " }\n",
		"cmd/godriver/main.go": "package main\n\nimport (\n\t\"fmt\"\n\n\t\"example.com/drivercache/port\"\n)\n\nfunc main() { fmt.Print(port.Value()) }\n",
	}
	for name, body := range files {
		path := filepath.Join(crate, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func runCachedDriver(t *testing.T, crate string) (string, string) {
	t.Helper()
	cmd, err := driverExecutionCommand(crate)
	if err != nil {
		t.Fatalf("driverExecutionCommand: %v", err)
	}
	path := cmd.Path
	cmd.Dir = crate
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("cached driver: %v\n%s", err, out)
	}
	return strings.TrimSpace(string(out)), path
}

// A source edit must change the content-addressed cache key: otherwise the first answer would be
// returned for the new port. The old work/godriver name is present as a decoy and is never used.
func TestDriverCacheRebuildsWhenPortSourceChanges(t *testing.T) {
	if _, err := exec.LookPath(toolchain.Go()); err != nil {
		t.Skip("go toolchain is not installed")
	}
	crate := t.TempDir()
	writeDriverCacheFixture(t, crate, `"one"`)
	if err := os.MkdirAll(filepath.Join(crate, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	decoy := filepath.Join(crate, "work", "godriver")
	if err := os.WriteFile(decoy, []byte("#!/bin/sh\nprintf stale\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, path := runCachedDriver(t, crate)
	if got != "one" {
		t.Fatalf("first driver answer = %q, want one", got)
	}
	// The second comparison with unchanged sources executes the same cached executable rather
	// than compiling or running `go run`.
	got, again := runCachedDriver(t, crate)
	if got != "one" || again != path {
		t.Fatalf("second driver answer = %q from %s, want one from %s", got, again, path)
	}
	writeDriverCacheFixture(t, crate, `"two"`)
	if got, _ := runCachedDriver(t, crate); got != "two" {
		t.Fatalf("driver answer after source edit = %q, want two", got)
	}
	entries, err := os.ReadDir(filepath.Join(crate, "work", "cache"))
	if err != nil {
		t.Fatal(err)
	}
	built := 0
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "godriver-") {
			built++
		}
	}
	if built < 2 {
		t.Fatalf("cache holds %d driver builds, want one per source state", built)
	}
	if info, err := os.Stat(decoy); err != nil || info.Mode()&0o111 == 0 {
		t.Fatalf("decoy prebuilt driver was changed: %v", err)
	}
}

func TestDriverFingerprintIgnoresWorkAndTestFiles(t *testing.T) {
	if _, err := exec.LookPath(toolchain.Go()); err != nil {
		t.Skip("go toolchain is not installed")
	}
	crate := t.TempDir()
	writeDriverCacheFixture(t, crate, `"one"`)
	before, err := driverFingerprint(crate)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(crate, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "work", "scratch.go"), []byte("package scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "port", "port_test.go"), []byte("package port\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	after, err := driverFingerprint(crate)
	if err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatal("work/ and _test.go files are not inputs to the driver build")
	}
	if err := os.WriteFile(filepath.Join(crate, "port", "port.go"), []byte("package port\n\nfunc Value() string { return \"changed\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err := driverFingerprint(crate)
	if err != nil {
		t.Fatal(err)
	}
	if changed == before {
		t.Fatal("a changed port source produced the same driver cache key")
	}
}

func BenchmarkDriverFingerprint(b *testing.B) {
	if runtime.GOOS == "windows" {
		b.Skip("shell decoy is Unix-specific")
	}
	crate := b.TempDir()
	writeDriverCacheFixture(b, crate, `"one"`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := driverFingerprint(crate); err != nil {
			b.Fatal(err)
		}
	}
}
