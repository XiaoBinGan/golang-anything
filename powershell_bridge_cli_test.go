package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// PowerShell wrappers speak the stdio tab protocol and have no batch class. Accepting --batch would
// write a manifest that promises a bulk entry point the generated wrapper never defines.
func TestBridgeRejectsBatchForPowerShellModule(t *testing.T) {
	root := t.TempDir()
	crate := filepath.Join(root, "port")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"unit":"TextTools.psm1","crate":"example.com/x/port","exports":[{"name":"Get-Total","params":["int"],"returns":"int"}]}`
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	err := runBridge([]string{"--batch", "Get-Total:Value", crate})
	if err == nil || !strings.Contains(err.Error(), "`--batch` is not available for PowerShell units yet") {
		t.Fatalf("bridge --batch for a module = %v", err)
	}
}
