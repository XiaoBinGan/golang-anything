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
	if rootUnit.Loc == 0 || rootUnit.Bridgeable != 6 {
		t.Errorf("root package loc=%d bridgeable=%d, want a non-zero loc and 6 bridgeable", rootUnit.Loc, rootUnit.Bridgeable)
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
	if e := exports["Sum"]; e.Blocked != "" || len(e.Params) != 1 || e.Params[0].Type != "[]int" || e.Returns != "int" {
		t.Errorf("Sum([]int) int should be bridgeable: %+v", e)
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
	if reasons[exports["Split"].Blocked] != 1 || reasons[exports["Generic"].Blocked] != 1 || reasons[""] != 0 {
		t.Errorf("reasons tally should count each blocked Go export once and none for Sum: %+v", reasons)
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

// One package is one unit even when the exported function and the types it uses are split across
// files, as upstream's two-file Go package case requires: api.go may name the ID and Point that
// types.go declares. A codec method in a third file blocks that type for the package.
func TestGoPackageSiblingTypesResolveInsideOneUnit(t *testing.T) {
	root := t.TempDir()
	write := func(name, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/demo\n\ngo 1.22\n")
	write("types.go", "package demo\n\ntype ID string\n\ntype Point struct {\n\tX int `json:\"x\"`\n\tY int `json:\"y\"`\n}\n")
	write("api.go", "package demo\n\nfunc Echo(id ID) ID { return id }\n\nfunc Move(p Point, dx int) Point {\n\tp.X += dx\n\treturn p\n}\n")

	rep, err := Run(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Units) != 1 || rep.Units[0].ID != "." {
		t.Fatalf("units = %+v, want one package unit at the root", rep.Units)
	}
	unit := rep.Units[0]
	if got, want := unit.Files, []string{"api.go", "types.go"}; !equalStrings(got, want) {
		t.Errorf("files = %v, want %v", got, want)
	}
	if unit.Bridgeable != 2 || unit.ParseErrors {
		t.Fatalf("unit = %+v, want two bridgeable functions over the sibling types", unit)
	}
	exports := map[string]Export{}
	for _, e := range unit.Exports {
		exports[e.Name] = e
	}
	if e := exports["Echo"]; e.Blocked != "" || len(e.Params) != 1 || e.Params[0].Type != "ID" || e.Returns != "ID" {
		t.Errorf("Echo = %+v, want bridgeable (ID) ID", e)
	}
	if e := exports["Move"]; e.Blocked != "" || len(e.Params) != 2 || e.Params[0].Type != "Point" || e.Returns != "Point" {
		t.Errorf("Move = %+v, want bridgeable (Point, int) Point", e)
	}

	// A JSON codec on ID in another file now blocks ID for Echo, matching Go's package scope.
	write("codec.go", "package demo\n\nfunc (ID) MarshalJSON() ([]byte, error) { return []byte(\"x\"), nil }\n")
	rep, err = Run(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Units) != 1 {
		t.Fatalf("units after codec = %+v", rep.Units)
	}
	blocked := map[string]string{}
	for _, e := range rep.Units[0].Exports {
		blocked[e.Name] = e.Blocked
	}
	if blocked["Echo"] == "" || !strings.Contains(blocked["Echo"], "ID") {
		t.Errorf("Echo after sibling codec = %q, want a blocked reason naming ID", blocked["Echo"])
	}
	if blocked["Move"] != "" {
		t.Errorf("Move after sibling codec = %q, want Point still bridgeable", blocked["Move"])
	}
}
