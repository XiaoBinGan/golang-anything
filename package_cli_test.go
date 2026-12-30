package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func packagingCrate(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "port-rs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"unit":"src/text.ts","crate":"example.com/x/port-rs","exports":[{"name":"count"},{"name":"pad"},{"name":"generic","blocked":"is generic"}]}`
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestPackageJSONOutput(t *testing.T) {
	dir := packagingCrate(t)
	out := filepath.Join(t.TempDir(), "out")
	stdout, stderr := runWith(t,
		"package", "--json", "--out", out,
		"--name", "@scope/tool", "--version", "1.2.3", "--shape", "cli",
		"--original", "orig@2.0.0", "--bin", "tool", "--bin", "tool-rs",
		dir,
	)
	if strings.TrimSpace(stderr) != "" {
		t.Fatalf("package --json wrote to stderr: %s", stderr)
	}
	var got struct {
		Out       string   `json:"out"`
		Name      string   `json:"name"`
		Version   string   `json:"version"`
		Shape     string   `json:"shape"`
		Platforms []string `json:"platforms"`
		Bins      []string `json:"bin"`
		Original  string   `json:"original"`
		Files     []string `json:"files"`
		DryRun    bool     `json:"dry_run"`
		Notes     []string `json:"notes"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("package --json did not print JSON: %v\n%s", err, stdout)
	}
	if got.Out != out || got.Name != "@scope/tool" || got.Version != "1.2.3" || got.Shape != "cli" {
		t.Errorf("outcome = %+v", got)
	}
	if got.DryRun {
		t.Error("a real package run reported dry_run")
	}
	if len(got.Platforms) != 5 || got.Platforms[0] != "@scope/tool-darwin-arm64" {
		t.Errorf("platforms = %v, want the platform package names", got.Platforms)
	}
	if len(got.Bins) != 2 || got.Bins[0] != "tool" || got.Bins[1] != "tool-rs" {
		t.Errorf("bin = %v", got.Bins)
	}
	if got.Original != "orig@2.0.0" {
		t.Errorf("original = %q", got.Original)
	}
	if !strings.Contains(strings.Join(got.Files, "\n"), "package.json") {
		t.Errorf("files = %v", got.Files)
	}
	if _, err := os.Stat(filepath.Join(out, "package.json")); err != nil {
		t.Errorf("the files named by the JSON were not written: %v", err)
	}
}

func TestPackageJSONOutputMarksDryRun(t *testing.T) {
	dir := packagingCrate(t)
	out := filepath.Join(t.TempDir(), "out")
	stdout, stderr := runWith(t, "package", "--json", "--dry-run", "--out", out, "--version", "1.2.3", dir)
	if strings.TrimSpace(stderr) != "" {
		t.Fatalf("package --json --dry-run wrote to stderr: %s", stderr)
	}
	var got struct {
		DryRun bool     `json:"dry_run"`
		Files  []string `json:"files"`
		Notes  []string `json:"notes"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("package --json --dry-run did not print JSON: %v\n%s", err, stdout)
	}
	if !got.DryRun || len(got.Files) == 0 {
		t.Errorf("outcome = %+v", got)
	}
	if !strings.Contains(strings.Join(got.Notes, "\n"), "dry run: no files were written") {
		t.Errorf("notes = %v", got.Notes)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Error("package --json --dry-run created the output folder")
	}
}

// The human dry-run first line names the count, the package and the output folder, and -o is
// --out, as for analyze, bridge, report and shadow.
func TestPackageDryRunAndShortOut(t *testing.T) {
	dir := packagingCrate(t)
	out := filepath.Join(t.TempDir(), "short-out")
	stdout, stderr := runWith(t, "package", "--dry-run", "-o", out, dir)
	if strings.TrimSpace(stderr) != "" {
		t.Fatalf("package --dry-run --dry-run wrote to stderr: %s", stderr)
	}
	first := strings.SplitN(strings.TrimSpace(stdout), "\n", 2)[0]
	rest, ok := strings.CutPrefix(first, "Would write ")
	if !ok {
		t.Fatalf("first line = %q, want it to start with Would write", first)
	}
	countText, rest, ok := strings.Cut(rest, " ")
	if !ok {
		t.Fatalf("first line = %q", first)
	}
	count, err := strconv.Atoi(countText)
	if err != nil {
		t.Fatalf("first line count = %q: %v", countText, err)
	}
	word := "files"
	if count == 1 {
		word = "file"
	}
	want := fmt.Sprintf("%s for port-rs@0.1.0 in %s:", word, out)
	if !strings.HasPrefix(rest, want) {
		t.Fatalf("first line = %q, want %q after the count", first, want)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Error("package --dry-run created the output folder")
	}
}

func TestPackageRefusesInvalidInputAndFlags(t *testing.T) {
	dir := packagingCrate(t)
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"invalid version", []string{"--dry-run", "--version", "bogus", dir}, "--version bogus"},
		{"unknown shape", []string{"--dry-run", "--shape", "wasm", dir}, "unknown shape"},
		{"bin on a library", []string{"--dry-run", "--bin", "tool", dir}, "--bin is for CLI packages"},
		{"fallback on a service", []string{"--dry-run", "--shape", "service", "--fallback", "./f.js", dir}, "--fallback is for library packages"},
		{"bad original", []string{"--dry-run", "--shape", "cli", "--original", "tool@^1.0.0", dir}, "not an exact version"},
		{"two crate folders", []string{dir, dir}, "at most one crate folder"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := runPackage(tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("runPackage(%v) = %v, want %q", tc.args, err, tc.want)
			}
		})
	}
}
