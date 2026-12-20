package analyze

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The fixture is a real repository shape: two packages, an internal helper file, a test file, a
// vendor tree, a testdata tree, a generated crate and build-tagged files. Only the source files the
// Go toolchain would build belong in the plan, and the two package directories are two units.
func TestGoPackagesAggregateByDirectoryAndSkipNonSource(t *testing.T) {
	root := filepath.Join("testdata", "gopkg")
	rep, err := Run(root)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Language != "go" {
		t.Errorf("language = %q, want go", rep.Language)
	}
	units := map[string]Unit{}
	for _, u := range rep.Units {
		units[u.ID] = u
	}
	if len(units) != 2 {
		t.Fatalf("want units for the root and sub packages, got %d: %+v", len(units), rep.Units)
	}
	rootUnit, ok := units["."]
	if !ok {
		t.Fatalf("missing root package unit: %+v", rep.Units)
	}
	if got, want := rootUnit.Files, []string{"extra.go", "root.go"}; !equalStrings(got, want) {
		t.Errorf("root package files = %v, want %v", got, want)
	}
	if rootUnit.Loc == 0 || rootUnit.Bridgeable != 5 {
		t.Errorf("root package loc=%d bridgeable=%d, want a non-zero loc and 5 bridgeable", rootUnit.Loc, rootUnit.Bridgeable)
	}
	if rootUnit.ParseErrors {
		t.Errorf("fixture should parse cleanly: %+v", rootUnit)
	}
	exports := map[string]Export{}
	for _, e := range rootUnit.Exports {
		exports[e.Name] = e
	}
	for _, name := range []string{"Add", "Greet", "Tick", "Fail", "Double", "Sum", "Split", "Generic"} {
		if _, ok := exports[name]; !ok {
			t.Errorf("root package is missing %s: %+v", name, rootUnit.Exports)
		}
	}
	for _, name := range []string{"Hidden", "Counter", "OnlyTooling", "LegacyIgnored", "TestOnly", "VendorOnly", "FixtureOnly", "Generated", "Ignored"} {
		if _, ok := exports[name]; ok {
			t.Errorf("%s must not be exported by the Go reader: %+v", name, exports[name])
		}
	}
	if e := exports["Add"]; e.Blocked != "" || len(e.Params) != 2 || e.Params[0].Type != "int" || e.Returns != "int" {
		t.Errorf("Add: %+v", e)
	}
	if e := exports["Greet"]; e.Blocked != "" || e.Returns != "string" || len(e.Params) != 1 || e.Params[0].Type != "string" {
		t.Errorf("Greet: %+v", e)
	}
	if e := exports["Tick"]; e.Blocked != "" || e.Returns != "" {
		t.Errorf("Tick (no results): %+v", e)
	}
	if e := exports["Fail"]; e.Blocked != "" || e.Returns != "" {
		t.Errorf("Fail (only error): %+v", e)
	}
	if e := exports["Sum"]; !strings.Contains(e.Blocked, "[]int") || !strings.Contains(e.Blocked, "scalar") {
		t.Errorf("Sum should be blocked for its slice parameter: %q", e.Blocked)
	}
	if e := exports["Split"]; !strings.Contains(e.Blocked, "at most one non-error") {
		t.Errorf("Split should be blocked for its result count: %q", e.Blocked)
	}
	if e := exports["Generic"]; !strings.Contains(e.Blocked, "generic") {
		t.Errorf("Generic should be blocked as generic: %q", e.Blocked)
	}

	sub, ok := units["sub"]
	if !ok {
		t.Fatalf("missing sub package unit: %+v", rep.Units)
	}
	if got, want := sub.Files, []string{"sub/math.go"}; !equalStrings(got, want) {
		t.Errorf("sub package files = %v, want %v", got, want)
	}
	if len(sub.Exports) != 1 || sub.Exports[0].Name != "Triple" || sub.Exports[0].Blocked != "" {
		t.Errorf("sub package exports = %+v", sub.Exports)
	}
	if rep.Files != 3 {
		t.Errorf("files = %d, want 3 (two root files and one sub file)", rep.Files)
	}
	reasons := rep.Reasons()
	if reasons[exports["Sum"].Blocked] != 1 || reasons[exports["Split"].Blocked] != 1 || reasons[exports["Generic"].Blocked] != 1 {
		t.Errorf("reasons tally should count each blocked Go export once: %+v", reasons)
	}
}

// Build constraints have to select the same files the Go toolchain would. A file tagged for the
// current platform is read; one tagged for every other platform, and a legacy +build ignore file,
// stay out. The fixture covers the ignore form; this case covers the platform form on any host.
func TestGoBuildTagsMatchTheCurrentPlatform(t *testing.T) {
	root := t.TempDir()
	write := func(name, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("current.go", "//go:build "+runtime.GOOS+"\n\npackage tagfixture\n\nfunc Current(x int) int { return x }\n")
	write("other.go", "//go:build !"+runtime.GOOS+"\n\npackage tagfixture\n\nfunc Other(x int) int { return x }\n")
	write("legacy.go", "// +build ignore\n\npackage tagfixture\n\nfunc Legacy(x int) int { return x }\n")

	rep, err := Run(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Units) != 1 {
		t.Fatalf("units: %+v", rep.Units)
	}
	u := rep.Units[0]
	if got, want := u.Files, []string{"current.go"}; !equalStrings(got, want) {
		t.Errorf("files = %v, want %v", got, want)
	}
	if len(u.Exports) != 1 || u.Exports[0].Name != "Current" {
		t.Errorf("exports = %+v, want only Current", u.Exports)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestGoPackageWithNoExportsIsNotAUnit(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "internal"), 0o755); err != nil {
		t.Fatal(err)
	}
	src := "package internal\n\nfunc helper(x int) int { return x }\n\ntype Thing struct{ N int }\n"
	if err := os.WriteFile(filepath.Join(root, "internal", "helper.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := Run(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Units) != 0 {
		t.Fatalf("a package with no exported free function is not a bridge unit: %+v", rep.Units)
	}
}
