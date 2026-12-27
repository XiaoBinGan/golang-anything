package diff

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeDriverTestFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

// A prebuilt driver from an earlier build answers the port as it was, so a crate that no longer
// compiles used to come back "every case matches". The build key must change when any source or
// module input changes, and work artifacts must not perturb it.
func TestDriverBuildKeyChangesWithSource(t *testing.T) {
	crate := t.TempDir()
	writeDriverTestFile(t, filepath.Join(crate, "go.mod"), "module example.com/key\ngo 1.24.0\n", 0o644)
	writeDriverTestFile(t, filepath.Join(crate, "port.go"), "package port\nfunc Add(a, b int) int { return a + b }\n", 0o644)
	writeDriverTestFile(t, filepath.Join(crate, "cmd", "godriver", "main.go"), "package main\nfunc main() {}\n", 0o644)

	key, err := driverBuildKey(crate)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := driverBuildKey(crate); err != nil || again != key {
		t.Fatalf("driverBuildKey is not stable: %q vs %q (err %v)", key, again, err)
	}

	// Work files and a changed recording are not build inputs. Fuzz replaces cases.jsonl while
	// the driver runs, and rebuilding for that would give back the per-call compile cost.
	writeDriverTestFile(t, filepath.Join(crate, "cases.jsonl"), "{\"fn\":\"add\",\"args\":[1,2]}\n", 0o644)
	writeDriverTestFile(t, filepath.Join(crate, "work", "godriver"), "#!/bin/sh\nexit 0\n", 0o755)
	if same, err := driverBuildKey(crate); err != nil || same != key {
		t.Fatalf("work files changed the build key: %q -> %q (err %v)", key, same, err)
	}

	writeDriverTestFile(t, filepath.Join(crate, "port.go"), "package port\nfunc Add(a, b int) int { return a + b + 1 }\n", 0o644)
	if changed, err := driverBuildKey(crate); err != nil || changed == key {
		t.Fatalf("a changed port.go kept the key %q (err %v)", key, err)
	}
}

// The cached binary is used only when its manifest names the current build key and the binary's
// checksum still matches. A fake work/godriver, a replaced cache binary, and changed source all
// rebuild instead of being trusted.
func TestCachedDriverRebuildsWhenSourceOrBinaryChanges(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a tiny Go driver")
	}
	crate := t.TempDir()
	writeDriverTestFile(t, filepath.Join(crate, "go.mod"), "module example.com/cache\ngo 1.24.0\n", 0o644)
	mainPath := filepath.Join(crate, "cmd", "godriver", "main.go")
	writeDriverTestFile(t, mainPath, "package main\nimport \"fmt\"\nfunc main() { fmt.Println(\"v1\") }\n", 0o644)
	// A legacy prebuilt driver must not run: it is not the verified cache.
	legacy := filepath.Join(crate, "work", "godriver")
	marker := filepath.Join(crate, "legacy-ran")
	writeDriverTestFile(t, legacy, "#!/bin/sh\ntouch "+marker+"\necho legacy\n", 0o755)

	first, err := buildCachedDriver(crate)
	if err != nil {
		t.Fatal(err)
	}
	run := func(binary string) string {
		t.Helper()
		out, err := exec.Command(binary).CombinedOutput()
		if err != nil {
			t.Fatalf("running %s: %v\n%s", binary, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if got := run(first); got != "v1" {
		t.Fatalf("cached driver printed %q, want v1", got)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the legacy work/godriver was executed")
	}

	// Replacing the cached binary without updating its checksum must trigger a rebuild.
	writeDriverTestFile(t, first, "#!/bin/sh\necho tampered\n", 0o755)
	second, err := buildCachedDriver(crate)
	if err != nil {
		t.Fatal(err)
	}
	if got := run(second); got != "v1" {
		t.Fatalf("a tampered cache binary was trusted: printed %q", got)
	}

	// A source change gets a new key and a new binary even though the old cache is intact.
	writeDriverTestFile(t, mainPath, "package main\nimport \"fmt\"\nfunc main() { fmt.Println(\"v2\") }\n", 0o644)
	third, err := buildCachedDriver(crate)
	if err != nil {
		t.Fatal(err)
	}
	if got := run(third); got != "v2" {
		t.Fatalf("a stale cached driver ran after the source changed: printed %q", got)
	}

	cmd, err := driverCommand(crate)
	if err != nil {
		t.Fatal(err)
	}
	if len(cmd.Args) == 0 || cmd.Args[0] != third {
		t.Fatalf("driverCommand runs %v, want the verified cache binary %s", cmd.Args, third)
	}
}
