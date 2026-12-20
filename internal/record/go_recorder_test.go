package record

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/scaffold"
)

func requireGo(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain is not installed")
	}
}

func writeGoFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func findGoUnit(t *testing.T, root, id string) analyze.Unit {
	t.Helper()
	rep, err := analyze.Run(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range rep.Units {
		if u.ID == id {
			return u
		}
	}
	t.Fatalf("Go unit %q not found; units: %+v", id, rep.Units)
	return analyze.Unit{}
}

// The package unit is a directory: the driver must import it through an independent module with a
// require/replace pair, copy go.sum, set GOWORK=off, call trailing-error functions directly, and write
// one case per call. scaffold must preserve the native signatures and their optional manifest fields.
func TestGoRecordNativeScalarPackageModule(t *testing.T) {
	requireGo(t)
	root := t.TempDir()
	writeGoFile(t, filepath.Join(root, "go.mod"), "module example.com/gofix\n\ngo 1.21\n")
	writeGoFile(t, filepath.Join(root, "go.sum"),
		"example.com/unused v1.0.0 h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\n"+
			"example.com/unused v1.0.0/go.mod h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\n")
	writeGoFile(t, filepath.Join(root, "calc", "calc.go"), `package calc

import "fmt"

func Add(a int8, b int8) int8 { return a + b }

func Fail(n uint8) (uint8, error) {
	if n == 0 {
		return 0, fmt.Errorf("zero")
	}
	return n + 1, nil
}

func OnlyError(n int) error { return fmt.Errorf("bad %d", n) }

func Tick(n int) { _ = n }

func Scale(x float64, f float32) float64 { return x * float64(f) }

func Low(n uint64) byte { return byte(n) }
`)
	writeGoFile(t, filepath.Join(root, "calc", "extra.go"), `package calc

func Twice(n uint16) uint16 { return n * 2 }
`)
	// A broken workspace above the module must not be consulted. GOWORK=off in the driver environment
	// is what makes the recording use exactly the replaced source module.
	writeGoFile(t, filepath.Join(root, "go.work"), "go 1.21\n\nuse ./does-not-exist\n")

	unit := findGoUnit(t, root, "calc")
	crate := filepath.Join(root, "port-go")
	cratePath := "example.com/gofix/port-go"
	if _, err := scaffold.Run(scaffold.Options{CrateDir: crate, Unit: unit, Crate: cratePath}); err != nil {
		t.Fatalf("scaffold: %v", err)
	}

	portSource, err := os.ReadFile(filepath.Join(crate, "port.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"func Add(a int8, b int8) int8 {",
		"func Fail(n uint8) (uint8, error) {",
		"func OnlyError(n int) error {",
		"func Tick(n int) {",
		"func Scale(x float64, f float32) float64 {",
		"func Low(n uint64) byte {",
		"func portAdd(args []any) (any, error) {",
		`"Add":       portAdd,`,
	} {
		if !strings.Contains(string(portSource), want) {
			t.Errorf("port.go lacks %q:\n%s", want, portSource)
		}
	}

	manifestRaw, err := os.ReadFile(filepath.Join(crate, "golang-anything.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Exports []struct {
			Name         string   `json:"name"`
			Params       []string `json:"params"`
			ParamNames   []string `json:"param_names"`
			ReturnsError *bool    `json:"returns_error"`
		} `json:"exports"`
	}
	if err := json.Unmarshal(manifestRaw, &manifest); err != nil {
		t.Fatal(err)
	}
	byName := map[string]int{}
	for i, e := range manifest.Exports {
		byName[e.Name] = i
	}
	if e := manifest.Exports[byName["Add"]]; e.ReturnsError == nil || *e.ReturnsError || strings.Join(e.ParamNames, ",") != "a,b" || len(e.Params) != 2 || e.Params[0] != "int8" {
		t.Errorf("Add manifest signature fields = %+v", e)
	}
	if e := manifest.Exports[byName["Fail"]]; e.ReturnsError == nil || !*e.ReturnsError {
		t.Errorf("Fail manifest did not record the trailing error: %+v", e)
	}
	if e := manifest.Exports[byName["OnlyError"]]; e.ReturnsError == nil || !*e.ReturnsError {
		t.Errorf("OnlyError manifest did not record its bare error result: %+v", e)
	}

	// The generated port package must compile before the recording is requested: the native stubs and
	// the generic Registry wrappers coexist under different names.
	build := exec.Command("go", "build", ".")
	build.Dir = crate
	build.Env = append(os.Environ(), "GOWORK=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build after scaffold: %v\n%s", err, out)
	}

	inputsPath := filepath.Join(root, "inputs.jsonl")
	writeGoFile(t, inputsPath, "{\"fn\":\"Fail\",\"args\":[0]}\n{\"fn\":\"Scale\",\"args\":[2.5,2]}\n")
	sum, err := Run(Options{CrateDir: crate, Unit: unit, Inputs: inputsPath})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if sum.Cases == 0 || sum.Functions != len(unit.Exports) {
		t.Fatalf("summary = %+v, want cases for every export", sum)
	}
	list, err := cases.Read(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	byFn := map[string][]cases.Case{}
	for _, c := range list {
		byFn[c.Fn] = append(byFn[c.Fn], c)
	}
	for _, name := range []string{"Add", "Fail", "OnlyError", "Tick", "Twice", "Scale", "Low"} {
		if len(byFn[name]) == 0 {
			t.Errorf("no cases recorded for %s", name)
		}
	}
	foundFailError := false
	for _, c := range byFn["Fail"] {
		if c.Err == "zero" {
			foundFailError = true
		}
	}
	if !foundFailError {
		t.Errorf("Fail has no recorded error case: %+v", byFn["Fail"])
	}
	if len(byFn["OnlyError"]) == 0 {
		t.Fatal("OnlyError has no cases")
	}
	for _, c := range byFn["OnlyError"] {
		if c.Err == "" {
			t.Errorf("OnlyError recorded a successful case: %+v", c)
		}
	}
	if len(byFn["Tick"]) == 0 || byFn["Tick"][0].Ok != nil || byFn["Tick"][0].Err != "" {
		t.Errorf("Tick should record no answer and no error: %+v", byFn["Tick"])
	}
	foundInput := false
	for _, c := range byFn["Scale"] {
		if len(c.Args) == 2 && c.Args[0] == 2.5 && c.Args[1] == float64(2) && c.Ok == float64(5) {
			foundInput = true
		}
	}
	if !foundInput {
		t.Errorf("the supplied Scale(2.5, 2) call was not recorded: %+v", byFn["Scale"])
	}

	metaRaw, err := os.ReadFile(filepath.Join(crate, "recorded-from.json"))
	if err != nil {
		t.Fatal(err)
	}
	var meta struct {
		Fingerprint string              `json:"sha256"`
		SourceFiles []SourceFingerprint `json:"source_files"`
	}
	if err := json.Unmarshal(metaRaw, &meta); err != nil {
		t.Fatal(err)
	}
	if len(meta.SourceFiles) != 2 || meta.Fingerprint == "" {
		t.Fatalf("recorded-from.json lacks the multi-file fingerprint: %s", metaRaw)
	}
	if meta.SourceFiles[0].Path != "calc/calc.go" || meta.SourceFiles[1].Path != "calc/extra.go" {
		t.Errorf("source_files = %+v", meta.SourceFiles)
	}
	for _, f := range meta.SourceFiles {
		if len(f.SHA256) != 16 {
			t.Errorf("source file %s hash = %q", f.Path, f.SHA256)
		}
	}

	driverModule, err := os.ReadFile(filepath.Join(crate, "work", "go-recorder", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	driverText := string(driverModule)
	if !strings.Contains(driverText, "module example.com/gofix/garecord-driver-") ||
		!strings.Contains(driverText, "require example.com/gofix v0.0.0") ||
		!strings.Contains(driverText, "replace example.com/gofix => "+filepath.ToSlash(root)) {
		t.Errorf("driver go.mod = %s", driverText)
	}
	driverSum, err := os.ReadFile(filepath.Join(crate, "work", "go-recorder", "go.sum"))
	if err != nil {
		t.Fatalf("the original go.sum was not copied: %v", err)
	}
	if !strings.Contains(string(driverSum), "example.com/unused v1.0.0") {
		t.Errorf("copied go.sum = %s", driverSum)
	}
}

// A package outside any module still records: its source is copied into the driver module as a local
// unit package, so the generated main can call the same exported functions without a require/replace.
func TestGoRecordStandalonePackageCopiesSources(t *testing.T) {
	requireGo(t)
	root := t.TempDir()
	writeGoFile(t, filepath.Join(root, "pkg", "a.go"), "package pkg\n\nfunc Echo(s string) string { return \"[\" + s + \"]\" }\n")
	writeGoFile(t, filepath.Join(root, "pkg", "b.go"), "package pkg\n\nfunc IsZero(n uint32) bool { return n == 0 }\n")
	unit := findGoUnit(t, root, "pkg")
	crate := filepath.Join(root, "port-go")
	if _, err := scaffold.Run(scaffold.Options{CrateDir: crate, Unit: unit, Crate: "example.com/standalone/port-go"}); err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	sum, err := Run(Options{CrateDir: crate, Unit: unit})
	if err != nil {
		t.Fatalf("record standalone: %v", err)
	}
	if sum.Functions != 2 || sum.Cases == 0 {
		t.Fatalf("summary = %+v", sum)
	}
	driverDir := filepath.Join(crate, "work", "go-recorder")
	gomod, err := os.ReadFile(filepath.Join(driverDir, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(gomod), "require ") || strings.Contains(string(gomod), "replace ") {
		t.Errorf("standalone driver go.mod has module dependencies: %s", gomod)
	}
	for _, name := range []string{"a.go", "b.go"} {
		if _, err := os.Stat(filepath.Join(driverDir, "unit", name)); err != nil {
			t.Errorf("standalone unit did not copy %s: %v", name, err)
		}
	}
}

// FingerprintSources is the freshness primitive behind recorded-from.json: every file is listed and
// the combined hash changes when any file changes.
func TestGoFingerprintSourcesCoversEveryFile(t *testing.T) {
	root := t.TempDir()
	writeGoFile(t, filepath.Join(root, "pkg", "a.go"), "package pkg\n\nfunc A() {}\n")
	writeGoFile(t, filepath.Join(root, "pkg", "b.go"), "package pkg\n\nfunc B() {}\n")
	files := []string{"pkg/b.go", "pkg/a.go"}
	before, combinedBefore, err := FingerprintSources(root, files)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != 2 || before[0].Path != "pkg/a.go" || before[1].Path != "pkg/b.go" {
		t.Fatalf("fingerprints = %+v", before)
	}
	firstHash := before[0].SHA256
	if len(combinedBefore) != 16 || len(before[1].SHA256) != 16 {
		t.Fatalf("fingerprints are not the stable short ids: %+v / %q", before, combinedBefore)
	}
	writeGoFile(t, filepath.Join(root, "pkg", "b.go"), "package pkg\n\nfunc B() {}\n// changed\n")
	after, combinedAfter, err := FingerprintSources(root, files)
	if err != nil {
		t.Fatal(err)
	}
	if after[0].SHA256 != firstHash {
		t.Errorf("changing b.go changed a.go's fingerprint")
	}
	if combinedAfter == combinedBefore {
		t.Errorf("the combined hash did not change after a second file changed")
	}
	if _, _, err := FingerprintSources(root, []string{"../outside.go"}); err == nil {
		t.Errorf("an escaping path was accepted")
	}
}

// The driver module path must share the prefix of any internal package it imports, otherwise go
// rejects the generated package before the first call.
func TestGoDriverModulePathKeepsInternalImportable(t *testing.T) {
	got := goDriverModulePath("example.com/mod", "example.com/mod/sub/internal/tool", "/tmp/tool")
	if !strings.HasPrefix(got, "example.com/mod/sub/garecord-driver-") {
		t.Errorf("driver module path = %q, want example.com/mod/sub/garecord-driver-*", got)
	}
	root := goDriverModulePath("example.com/mod", "example.com/mod", "/tmp/mod")
	if !strings.HasPrefix(root, "example.com/mod/garecord-driver-") {
		t.Errorf("root driver module path = %q", root)
	}
}
