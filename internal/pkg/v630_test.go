package pkg

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPackageCLIBinsAndLibraryFallback(t *testing.T) {
	dir := t.TempDir()
	manifest := `{"unit":"src/a.ts","crate":"example.com/a","exports":[{"name":"f"}]}`
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	cliOut := filepath.Join(dir, "cli")
	if _, err := Run(Options{CrateDir: dir, Out: cliOut, Name: "@scope/tool", Version: "1.2.3", Shape: "cli", Bins: []string{"tool", "tool-rs"}}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(cliOut, "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	var pkg struct {
		Bin map[string]string `json:"bin"`
	}
	if err := json.Unmarshal(raw, &pkg); err != nil {
		t.Fatal(err)
	}
	if pkg.Bin["tool"] != "bin/port.js" || pkg.Bin["tool-rs"] != "bin/port.js" || len(pkg.Bin) != 2 {
		t.Fatalf("bin = %v, want both requested commands", pkg.Bin)
	}

	libOut := filepath.Join(dir, "lib")
	if _, err := Run(Options{CrateDir: dir, Out: libOut, Name: "fallback-port", Version: "1.0.0", Shape: "library", Fallback: "./fallback.js"}); err != nil {
		t.Fatal(err)
	}
	loader, err := os.ReadFile(filepath.Join(libOut, "index.cjs"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(loader), `require("./fallback.js")`) {
		t.Fatalf("loader does not load --fallback:\n%s", loader)
	}
	noFallbackOut := filepath.Join(dir, "nofallback")
	if _, err := Run(Options{CrateDir: dir, Out: noFallbackOut, Name: "nofallback", Version: "1.0.0", Shape: "library"}); err != nil {
		t.Fatal(err)
	}
	plain, err := os.ReadFile(filepath.Join(noFallbackOut, "index.cjs"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(plain), "no port package for") || strings.Contains(string(plain), "require(FALLBACK)") {
		t.Fatalf("default loader should explain the missing platform package:\n%s", plain)
	}
}
