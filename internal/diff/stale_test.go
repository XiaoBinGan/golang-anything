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

// A prebuilt driver from an earlier build must not run: the unified cache builds its own
// executable from the current sources and ignores the legacy work/godriver name.
func TestDriverCacheIgnoresPrebuiltLegacyDriver(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a tiny Go driver")
	}
	crate := t.TempDir()
	writeDriverTestFile(t, filepath.Join(crate, "go.mod"), "module example.com/cache\ngo 1.24.0\n", 0o644)
	writeDriverTestFile(t, filepath.Join(crate, "cmd", "godriver", "main.go"), "package main\nimport \"fmt\"\nfunc main() { fmt.Println(\"v1\") }\n", 0o644)
	legacy := filepath.Join(crate, "work", "godriver")
	marker := filepath.Join(crate, "legacy-ran")
	writeDriverTestFile(t, legacy, "#!/bin/sh\ntouch "+marker+"\necho legacy\n", 0o755)

	cmd, err := driverExecutionCommand(crate)
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(cmd.Path).CombinedOutput()
	if err != nil {
		t.Fatalf("running cached driver: %v\n%s", err, out)
	}
	if strings.TrimSpace(string(out)) != "v1" {
		t.Fatalf("cached driver printed %q, want v1", string(out))
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the legacy work/godriver was executed")
	}
}
