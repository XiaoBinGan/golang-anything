package switched

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBashEnableAndDisableAreByteIdentical(t *testing.T) {
	root := t.TempDir()
	crate := filepath.Join(root, "go-ports", "bash")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"port.sh", "portctl"} {
		if err := os.WriteFile(filepath.Join(crate, name), []byte("# stub\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(root, "src", "text.sh")
	before := "twice() {\n  echo old\n}\n"
	if err := os.WriteFile(unit, []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Enable(Options{CrateDir: crate, Unit: "src/text.sh", Crate: "bash", Exports: []string{"twice"}}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(unit)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "_go_port_call") || !strings.Contains(string(raw), "port.sh") {
		t.Fatalf("Bash enable block missing:\n%s", raw)
	}
	if _, removed, err := Disable(crate, "src/text.sh", "bash"); err != nil || !removed {
		t.Fatalf("Disable: removed=%v err=%v", removed, err)
	}
	after, _ := os.ReadFile(unit)
	if string(after) != before {
		t.Fatalf("disable was not byte-identical:\n%s", after)
	}
}
