package record

import (
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/bridge"
	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/diff"
	"github.com/XiaoBinGan/golang-anything/internal/gotypes"
	"github.com/XiaoBinGan/golang-anything/internal/scaffold"
	"github.com/XiaoBinGan/golang-anything/internal/synth"
)

func requireGo(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain is not installed")
	}
}

func writeGoFile(t testing.TB, path, content string) {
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

// goValues must produce values goLiteral can spell for every supported slice spelling, and
// goInputLiteral must accept JSON-decoded arrays while rejecting a wrong element, an overflow or
// null. A single bad element rejects the call rather than dropping or truncating it.
func TestGoRecorderScalarSliceLiteralsAndInputs(t *testing.T) {
	cases := []struct {
		typ    string
		values []any
		want   string
		bad    any
	}{
		{"[]int", []any{float64(1), float64(-2)}, "[]int{1, -2}", []any{"1"}},
		{"[]int64", []any{float64(1), float64(-2)}, "[]int64{1, -2}", []any{nil}},
		{"[]uint8", []any{float64(0), float64(255)}, "[]uint8{0, 255}", []any{float64(256)}},
		{"[]byte", []any{float64(0), float64(255)}, "[]byte{0, 255}", []any{float64(256)}},
		{"[]string", []any{"a", "a\nb"}, `[]string{"a", "a\nb"}`, []any{float64(1)}},
		{"[]bool", []any{true, false}, "[]bool{true, false}", []any{"true"}},
		{"[]float32", []any{float64(1), float64(-2.5)}, "[]float32{float32(1), float32(-2.5)}", []any{float64(1e39)}},
		{"[]float64", []any{float64(1), float64(-2.5)}, "[]float64{float64(1), float64(-2.5)}", []any{"1"}},
	}
	for _, c := range cases {
		got, ok := goInputLiteral(c.values, c.typ)
		if !ok || got != c.want {
			t.Errorf("goInputLiteral(%v, %q) = %q, %v; want %q, true", c.values, c.typ, got, ok, c.want)
		}
		if _, ok := goInputLiteral(c.bad, c.typ); ok {
			t.Errorf("goInputLiteral(%v, %q) accepted a bad element", c.bad, c.typ)
		}
		if _, ok := goInputLiteral(nil, c.typ); ok {
			t.Errorf("goInputLiteral(nil, %q) accepted null", c.typ)
		}
		for _, value := range goValues(c.typ) {
			if _, ok := goLiteral(value, c.typ); !ok {
				t.Errorf("goLiteral(%#v, %q) rejected a generated sample", value, c.typ)
			}
		}
	}
	if goAllScalarTypes([]string{"[]int", "[]int64", "[]uint8", "[]byte", "[]string", "[]bool", "[]float32", "[]float64"}, goSignature{HasResult: true, Returns: "int"}) != true {
		t.Error("all supported scalar slice parameters and a scalar result should be recordable")
	}
	if goAllScalarTypes([]string{"[]complex128"}, goSignature{}) {
		t.Error("an unsupported slice parameter was accepted")
	}
	if !goAllScalarTypes(nil, goSignature{HasResult: true, Returns: "[]int"}) {
		t.Error("a supported slice result was rejected")
	}
	if goAllScalarTypes(nil, goSignature{HasResult: true, Returns: "[]complex128"}) {
		t.Error("an unsupported slice result was accepted")
	}
	if got, ok := goLiteral([]int{1, 2}, "[]int64"); ok {
		t.Errorf("goLiteral accepted the wrong slice type: %q", got)
	}
}

// Fixed arrays are typed composite literals with exactly the declared length. Generated samples
// and JSON-decoded inputs both go through the scalar element writer, so a wrong length, wrong
// element kind, out-of-range value or null is refused instead of being padded or truncated.
func TestGoRecorderFixedArrayLiteralsAndInputs(t *testing.T) {
	cases := []struct {
		typ    string
		values []any
		want   string
		bad    any
	}{
		{"[3]int", []any{float64(1), float64(-2), float64(3)}, "[3]int{1, -2, 3}", []any{float64(1), float64(2)}},
		{"[2]int64", []any{float64(1), float64(-2)}, "[2]int64{1, -2}", []any{float64(1), float64(2), float64(3)}},
		{"[2]uint8", []any{float64(0), float64(255)}, "[2]uint8{0, 255}", []any{float64(256), float64(0)}},
		{"[2]byte", []any{float64(0), float64(255)}, "[2]byte{0, 255}", []any{float64(1)}},
		{"[2]string", []any{"a", "a\nb"}, `[2]string{"a", "a\nb"}`, []any{float64(1), "b"}},
		{"[3]bool", []any{true, false, true}, "[3]bool{true, false, true}", []any{true, false}},
		{"[0]int", []any{}, "[0]int{}", []any{float64(1)}},
		{"[2]float32", []any{float64(1), float64(-2.5)}, "[2]float32{float32(1), float32(-2.5)}", []any{float64(1e39), float64(0)}},
		{"[2]float64", []any{float64(1), float64(-2.5)}, "[2]float64{float64(1), float64(-2.5)}", []any{"1", float64(0)}},
	}
	for _, c := range cases {
		got, ok := goInputLiteral(c.values, c.typ)
		if !ok || got != c.want {
			t.Errorf("goInputLiteral(%v, %q) = %q, %v; want %q, true", c.values, c.typ, got, ok, c.want)
		}
		if _, ok := goInputLiteral(c.bad, c.typ); ok {
			t.Errorf("goInputLiteral(%v, %q) accepted a bad array", c.bad, c.typ)
		}
		if _, ok := goInputLiteral(nil, c.typ); ok {
			t.Errorf("goInputLiteral(nil, %q) accepted null", c.typ)
		}
		values := goValues(c.typ)
		if len(values) == 0 {
			t.Fatalf("goValues(%q) produced no samples", c.typ)
		}
		for _, value := range values {
			if _, ok := goLiteral(value, c.typ); !ok {
				t.Errorf("goLiteral(%#v, %q) rejected a generated sample", value, c.typ)
			}
		}
	}
	if !goAllScalarTypes([]string{"[3]int", "[2]string", "[5]byte", "[2]float32", "[3]float64"}, goSignature{HasResult: true, Returns: "[3]bool"}) {
		t.Error("supported fixed array parameters and result should be recordable")
	}
	for _, typ := range []string{"[9]int", "[2]complex128", "[N]int", "[0x3]int", "[2][3]int"} {
		if goAllScalarTypes([]string{typ}, goSignature{}) {
			t.Errorf("unsupported fixed array %q was accepted", typ)
		}
	}
}

func copyGoTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, raw, 0o644)
	})
	if err != nil {
		t.Fatalf("copying fixture %s: %v", src, err)
	}
}

func goBuildTest(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go %s in %s: %v\n%s", strings.Join(args, " "), dir, err, out)
	}
}

// The fixture's Sum([]int) int has to cross the whole chain, not just the parser: analyze reports
// it bridgeable, scaffold writes its native stub, record calls it with slices, synth tables it,
// bridge supplies the driver helpers, build compiles both binaries, and gate matches every case.
func TestGoFixtureSumAnalyzeScaffoldRecordSynthBuildGate(t *testing.T) {
	requireGo(t)
	root := t.TempDir()
	copyGoTree(t, filepath.Join("..", "analyze", "testdata", "gopkg"), root)
	writeGoFile(t, filepath.Join(root, "go.mod"), "module example.com/gopkgfixture\n\ngo 1.24\n")

	rep, err := analyze.Run(root)
	if err != nil {
		t.Fatal(err)
	}
	var unit analyze.Unit
	for _, u := range rep.Units {
		if u.ID == "." {
			unit = u
		}
	}
	if unit.ID == "" {
		t.Fatalf("analyze did not find the root package: %+v", rep.Units)
	}
	var sum analyze.Export
	for _, e := range unit.Exports {
		if e.Name == "Sum" {
			sum = e
		}
	}
	if sum.Blocked != "" || len(sum.Params) != 1 || sum.Params[0].Type != "[]int" || sum.Returns != "int" {
		t.Fatalf("analyze Sum = %+v, want bridgeable ([]int) int", sum)
	}

	crate := filepath.Join(root, "go-ports", "gopkg-go")
	cratePath := "example.com/gopkgfixture/go-ports/gopkg-go"
	if _, err := scaffold.Run(scaffold.Options{CrateDir: crate, Unit: unit, Crate: cratePath}); err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	portSource, err := os.ReadFile(filepath.Join(crate, "port.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"func Sum(xs []int) int {", "func portSum(args []any) (any, error) {"} {
		if !strings.Contains(string(portSource), want) {
			t.Errorf("scaffold port.go is missing %q:\n%s", want, portSource)
		}
	}
	goBuildTest(t, crate, "build", ".")

	sumRecord, err := Run(Options{CrateDir: crate, Unit: unit})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if sumRecord.Functions != unit.Bridgeable || sumRecord.Cases == 0 {
		t.Fatalf("record summary = %+v, want %d bridgeable functions and cases", sumRecord, unit.Bridgeable)
	}
	list, err := cases.Read(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	foundEmpty, foundSum := false, false
	for _, c := range list {
		if c.Fn != "Sum" {
			continue
		}
		if args, _ := json.Marshal(c.Args); string(args) == "[[]]" && c.Err == "" && c.Ok == float64(0) {
			foundEmpty = true
		}
		if args, _ := json.Marshal(c.Args); string(args) == "[[1,2,3]]" && c.Err == "" && c.Ok == float64(6) {
			foundSum = true
		}
	}
	if !foundEmpty || !foundSum {
		t.Fatalf("Sum cases lack the empty and [1,2,3] calls: %+v", list)
	}

	synthResult, err := synth.Generate(synth.Options{CrateDir: crate})
	if err != nil {
		t.Fatalf("synth: %v", err)
	}
	generated := map[string]bool{}
	for _, name := range synthResult.Generated {
		generated[name] = true
	}
	if !generated["Sum"] {
		t.Fatalf("synth did not generate Sum: generated=%v skipped=%+v", synthResult.Generated, synthResult.Skipped)
	}
	synthSource, err := os.ReadFile(filepath.Join(crate, "port.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(synthSource), `"Sum":`) {
		t.Errorf("synth port.go has no Sum registry entry:\n%s", synthSource)
	}

	var exports []string
	for _, e := range unit.Exports {
		if e.Blocked == "" {
			exports = append(exports, e.Name)
		}
	}
	if _, err := bridge.Run(bridge.Options{CrateDir: crate, Crate: cratePath, Unit: unit.ID, Exports: exports}); err != nil {
		t.Fatalf("bridge: %v", err)
	}
	goBuildTest(t, crate, "build", "-o", filepath.Join(crate, "portctl"), "./cmd/portctl")
	if err := os.MkdirAll(filepath.Join(crate, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	goBuildTest(t, crate, "build", "-o", filepath.Join(crate, "work", "godriver"), "./cmd/godriver")

	out, err := diff.Run(diff.Options{CrateDir: crate})
	if err != nil {
		t.Fatalf("gate driver: %v", err)
	}
	blocked := map[string]string{}
	for _, e := range unit.Exports {
		if e.Blocked == "" {
			blocked[e.Name] = ""
		}
	}
	checks := diff.Check(out, nil, blocked)
	if !out.Passed() || !checks.Passed(out.Matched, out.Cases) {
		t.Fatalf("gate: matched %d/%d, missing=%v mismatches=%+v checks=%+v failed=%v",
			out.Matched, out.Cases, out.Missing, out.Mismatch, checks, checks.Failed(out.Matched, out.Cases))
	}
}

// All five scalar slice parameter spellings, including --inputs arrays and a trailing error, have
// to survive scaffold -> record -> synth -> bridge -> build -> gate together.
func TestGoRecordScalarSlicesAndTrailingErrorEndToEnd(t *testing.T) {
	requireGo(t)
	root := t.TempDir()
	writeGoFile(t, filepath.Join(root, "go.mod"), "module example.com/goslices\n\ngo 1.24\n")
	writeGoFile(t, filepath.Join(root, "slices", "slices.go"), `package slices

import "errors"

func Sum(xs []int) int {
	total := 0
	for _, x := range xs {
		total += x
	}
	return total
}

func Sum64(xs []int64) (int64, error) {
	if len(xs) == 0 {
		return 0, errors.New("empty")
	}
	var total int64
	for _, x := range xs {
		total += x
	}
	return total, nil
}

func ByteCount(xs []uint8) int {
	total := 0
	for _, x := range xs {
		total += int(x)
	}
	return total
}

func ByteAlias(xs []byte) int { return len(xs) }

func Join(xs []string) string {
	out := ""
	for _, x := range xs {
		if out != "" {
			out += ","
		}
		out += x
	}
	return out
}

func All(xs []bool) bool {
	for _, x := range xs {
		if !x {
			return false
		}
	}
	return true
}

func ClampSum(xs []int, limit int) (int, error) {
	if limit < 0 {
		return 0, errors.New("negative limit")
	}
	total := 0
	for _, x := range xs {
		total += x
	}
	if total > limit {
		return limit, nil
	}
	return total, nil
}
`)
	unit := findGoUnit(t, root, "slices")
	if unit.Bridgeable != 7 {
		t.Fatalf("slice fixture bridgeable = %d, want 7: %+v", unit.Bridgeable, unit.Exports)
	}
	for _, e := range unit.Exports {
		if e.Blocked != "" {
			t.Fatalf("slice function %s is blocked: %s", e.Name, e.Blocked)
		}
	}

	crate := filepath.Join(root, "go-ports", "slices-go")
	cratePath := "example.com/goslices/go-ports/slices-go"
	if _, err := scaffold.Run(scaffold.Options{CrateDir: crate, Unit: unit, Crate: cratePath}); err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	portSource, err := os.ReadFile(filepath.Join(crate, "port.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"func Sum(xs []int) int {",
		"func Sum64(xs []int64) (int64, error) {",
		"func ByteCount(xs []uint8) int {",
		"func ByteAlias(xs []byte) int {",
		"func Join(xs []string) string {",
		"func All(xs []bool) bool {",
		"func ClampSum(xs []int, limit int) (int, error) {",
	} {
		if !strings.Contains(string(portSource), want) {
			t.Errorf("scaffold port.go is missing %q:\n%s", want, portSource)
		}
	}
	goBuildTest(t, crate, "build", ".")

	inputs := filepath.Join(root, "inputs.jsonl")
	writeGoFile(t, inputs, strings.Join([]string{
		`{"fn":"Sum","args":[[4,5,-2]]}`,
		`{"fn":"Sum64","args":[[10,20]]}`,
		`{"fn":"ByteCount","args":[[1,2,255]]}`,
		`{"fn":"ByteAlias","args":[[1,2,3]]}`,
		`{"fn":"Join","args":[["a","b"]]}`,
		`{"fn":"All","args":[[true,false]]}`,
		`{"fn":"ClampSum","args":[[1,2,3],4]}`,
	}, "\n")+"\n")
	summary, err := Run(Options{CrateDir: crate, Unit: unit, Inputs: inputs})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if summary.Functions != 7 || summary.Cases == 0 {
		t.Fatalf("record summary = %+v", summary)
	}
	list, err := cases.Read(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range list {
		if c.Fn == "Sum64" && c.Err == "empty" {
			seen["Sum64-empty-error"] = true
		}
		args, _ := json.Marshal(c.Args)
		switch {
		case c.Fn == "Sum" && string(args) == "[[4,5,-2]]" && c.Err == "" && c.Ok == float64(7):
			seen["Sum-input"] = true
		case c.Fn == "Sum64" && string(args) == "[[10,20]]" && c.Err == "" && c.Ok == float64(30):
			seen["Sum64-input"] = true
		case c.Fn == "ByteCount" && string(args) == "[[1,2,255]]" && c.Err == "" && c.Ok == float64(258):
			seen["ByteCount-input"] = true
		case c.Fn == "ByteAlias" && string(args) == "[[1,2,3]]" && c.Err == "" && c.Ok == float64(3):
			seen["ByteAlias-input"] = true
		case c.Fn == "Join" && string(args) == `[["a","b"]]` && c.Err == "" && c.Ok == "a,b":
			seen["Join-input"] = true
		case c.Fn == "All" && string(args) == "[[true,false]]" && c.Err == "" && c.Ok == false:
			seen["All-input"] = true
		case c.Fn == "ClampSum" && string(args) == "[[1,2,3],4]" && c.Err == "" && c.Ok == float64(4):
			seen["ClampSum-input"] = true
		}
	}
	for _, want := range []string{"Sum-input", "Sum64-input", "Sum64-empty-error", "ByteCount-input", "ByteAlias-input", "Join-input", "All-input", "ClampSum-input"} {
		if !seen[want] {
			t.Errorf("recorded cases lack %s; cases=%+v", want, list)
		}
	}

	synthResult, err := synth.Generate(synth.Options{CrateDir: crate})
	if err != nil {
		t.Fatalf("synth: %v", err)
	}
	if len(synthResult.Generated) != 7 {
		t.Fatalf("synth generated %v, skipped %+v", synthResult.Generated, synthResult.Skipped)
	}
	var exports []string
	for _, e := range unit.Exports {
		exports = append(exports, e.Name)
	}
	if _, err := bridge.Run(bridge.Options{CrateDir: crate, Crate: cratePath, Unit: unit.ID, Exports: exports}); err != nil {
		t.Fatalf("bridge: %v", err)
	}
	goBuildTest(t, crate, "build", "-o", filepath.Join(crate, "portctl"), "./cmd/portctl")
	if err := os.MkdirAll(filepath.Join(crate, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	goBuildTest(t, crate, "build", "-o", filepath.Join(crate, "work", "godriver"), "./cmd/godriver")

	out, err := diff.Run(diff.Options{CrateDir: crate})
	if err != nil {
		t.Fatalf("gate driver: %v", err)
	}
	blocked := map[string]string{}
	for _, e := range unit.Exports {
		blocked[e.Name] = ""
	}
	checks := diff.Check(out, nil, blocked)
	if !out.Passed() || !checks.Passed(out.Matched, out.Cases) {
		t.Fatalf("gate: matched %d/%d, missing=%v mismatches=%+v checks=%+v failed=%v",
			out.Matched, out.Cases, out.Missing, out.Mismatch, checks, checks.Failed(out.Matched, out.Cases))
	}
}

// Fixed scalar arrays survive scaffold -> record -> synth -> bridge -> build -> gate together,
// including an array result with a trailing error, byte elements and the zero-length array.
func TestGoRecordFixedArraysEndToEnd(t *testing.T) {
	requireGo(t)
	root := t.TempDir()
	writeGoFile(t, filepath.Join(root, "go.mod"), "module example.com/goarrays\n\ngo 1.24\n")
	writeGoFile(t, filepath.Join(root, "arrays", "arrays.go"), `package arrays

import "errors"

func SumFixed(xs [3]int) int {
	return xs[0] + xs[1] + xs[2]
}

func Labels(xs [2]string) ([2]string, error) {
	if xs[0] == "" {
		return xs, errors.New("empty label")
	}
	return [2]string{xs[1], xs[0]}, nil
}

func Flags(seed [3]bool) [3]bool {
	return [3]bool{seed[0], false, true}
}

func Reverse(xs [3]byte) [3]byte {
	return [3]byte{xs[2], xs[1], xs[0]}
}

func Empty(seed [0]int) [0]int {
	return seed
}
`)
	unit := findGoUnit(t, root, "arrays")
	if unit.Bridgeable != 5 {
		t.Fatalf("array fixture bridgeable = %d, want 5: %+v", unit.Bridgeable, unit.Exports)
	}
	for _, e := range unit.Exports {
		if e.Blocked != "" {
			t.Fatalf("array function %s is blocked: %s", e.Name, e.Blocked)
		}
	}

	crate := filepath.Join(root, "go-ports", "arrays-go")
	cratePath := "example.com/goarrays/go-ports/arrays-go"
	if _, err := scaffold.Run(scaffold.Options{CrateDir: crate, Unit: unit, Crate: cratePath}); err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	portSource, err := os.ReadFile(filepath.Join(crate, "port.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"func SumFixed(xs [3]int) int {",
		"func Labels(xs [2]string) ([2]string, error) {",
		"func Flags(seed [3]bool) [3]bool {",
		"func Reverse(xs [3]byte) [3]byte {",
		"func Empty(seed [0]int) [0]int {",
	} {
		if !strings.Contains(string(portSource), want) {
			t.Errorf("scaffold port.go is missing %q:\n%s", want, portSource)
		}
	}
	goBuildTest(t, crate, "build", ".")

	inputs := filepath.Join(root, "inputs.jsonl")
	writeGoFile(t, inputs, strings.Join([]string{
		`{"fn":"SumFixed","args":[[4,5,-2]]}`,
		`{"fn":"Labels","args":[["a","b"]]}`,
		`{"fn":"Labels","args":[["","b"]]}`,
		`{"fn":"Reverse","args":[[1,2,255]]}`,
	}, "\n")+"\n")
	summary, err := Run(Options{CrateDir: crate, Unit: unit, Inputs: inputs})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if summary.Functions != 5 || summary.Cases == 0 {
		t.Fatalf("record summary = %+v", summary)
	}
	list, err := cases.Read(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range list {
		args, _ := json.Marshal(c.Args)
		ok, _ := json.Marshal(c.Ok)
		switch {
		case c.Fn == "SumFixed" && string(args) == "[[4,5,-2]]" && c.Err == "" && string(ok) == "7":
			seen["SumFixed-input"] = true
		case c.Fn == "Labels" && string(args) == `[["a","b"]]` && c.Err == "" && string(ok) == `["b","a"]`:
			seen["Labels-input"] = true
		case c.Fn == "Labels" && string(args) == `[["","b"]]` && c.Err == "empty label":
			seen["Labels-error"] = true
		case c.Fn == "Reverse" && string(args) == "[[1,2,255]]" && c.Err == "" && string(ok) == "[255,2,1]":
			seen["Reverse-input"] = true
		case c.Fn == "Flags" && c.Err == "" && string(ok) != "":
			seen["Flags-result"] = true
		case c.Fn == "Empty" && c.Err == "" && string(ok) == "[]":
			seen["Empty-result"] = true
		}
	}
	for _, want := range []string{"SumFixed-input", "Labels-input", "Labels-error", "Reverse-input", "Flags-result", "Empty-result"} {
		if !seen[want] {
			t.Errorf("recorded cases lack %s; cases=%+v", want, list)
		}
	}

	synthResult, err := synth.Generate(synth.Options{CrateDir: crate})
	if err != nil {
		t.Fatalf("synth: %v", err)
	}
	if len(synthResult.Generated) != 5 {
		t.Fatalf("synth generated %v, skipped %+v", synthResult.Generated, synthResult.Skipped)
	}
	synthSource, err := os.ReadFile(filepath.Join(crate, "port.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`return [3]bool{true, false, true}, nil`,
		`return [3]byte{255, 2, 1}, nil`,
		`return [2]string{"b", "a"}, nil`,
		`return [0]int{}, nil`,
	} {
		if !strings.Contains(string(synthSource), want) {
			t.Errorf("synth port.go is missing %q:\n%s", want, synthSource)
		}
	}
	var exports []string
	for _, e := range unit.Exports {
		exports = append(exports, e.Name)
	}
	if _, err := bridge.Run(bridge.Options{CrateDir: crate, Crate: cratePath, Unit: unit.ID, Exports: exports}); err != nil {
		t.Fatalf("bridge: %v", err)
	}
	goBuildTest(t, crate, "build", "-o", filepath.Join(crate, "portctl"), "./cmd/portctl")
	if err := os.MkdirAll(filepath.Join(crate, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	goBuildTest(t, crate, "build", "-o", filepath.Join(crate, "work", "godriver"), "./cmd/godriver")

	out, err := diff.Run(diff.Options{CrateDir: crate})
	if err != nil {
		t.Fatalf("gate driver: %v", err)
	}
	blocked := map[string]string{}
	for _, e := range unit.Exports {
		blocked[e.Name] = ""
	}
	checks := diff.Check(out, nil, blocked)
	if !out.Passed() || !checks.Passed(out.Matched, out.Cases) {
		t.Fatalf("gate: matched %d/%d, missing=%v mismatches=%+v checks=%+v failed=%v",
			out.Matched, out.Cases, out.Missing, out.Mismatch, checks, checks.Failed(out.Matched, out.Cases))
	}
}

// Float slices and small fixed float arrays survive scaffold -> record -> synth -> bridge -> build
// -> gate together. Non-finite elements and negative zero use the wire's $number markers inside
// collections, so generated samples, recorded inputs and gate answers all compare by value.
func TestGoRecordFloatCollectionsEndToEnd(t *testing.T) {
	requireGo(t)
	root := t.TempDir()
	writeGoFile(t, filepath.Join(root, "go.mod"), "module example.com/gofloats\n\ngo 1.24\n")
	writeGoFile(t, filepath.Join(root, "floats", "floats.go"), `package floats

import (
	"errors"
	"math"
)

func Scale(xs []float64) []float64 {
	out := make([]float64, len(xs))
	for i, v := range xs {
		out[i] = v * 2
	}
	return out
}

func Half32(xs []float32) ([]float32, error) {
	if len(xs) == 0 {
		return nil, errors.New("empty float slice")
	}
	out := make([]float32, len(xs))
	for i, v := range xs {
		out[i] = v / 2
	}
	return out, nil
}

func NonFinite() []float64 {
	return []float64{math.NaN(), math.Inf(1), math.Inf(-1), math.Copysign(0, -1), math.SmallestNonzeroFloat64}
}

func Fixed(xs [3]float64) [3]float64 {
	return [3]float64{xs[2], xs[1], xs[0]}
}

func Fixed32(xs [2]float32) [2]float32 {
	return [2]float32{xs[1] + 0.5, xs[0]}
}
`)
	unit := findGoUnit(t, root, "floats")
	if unit.Bridgeable != 5 {
		t.Fatalf("float fixture bridgeable = %d, want 5: %+v", unit.Bridgeable, unit.Exports)
	}
	for _, e := range unit.Exports {
		if e.Blocked != "" {
			t.Fatalf("float function %s is blocked: %s", e.Name, e.Blocked)
		}
	}

	crate := filepath.Join(root, "go-ports", "floats-go")
	cratePath := "example.com/gofloats/go-ports/floats-go"
	if _, err := scaffold.Run(scaffold.Options{CrateDir: crate, Unit: unit, Crate: cratePath}); err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	portSource, err := os.ReadFile(filepath.Join(crate, "port.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"func Scale(xs []float64) []float64 {",
		"func Half32(xs []float32) ([]float32, error) {",
		"func NonFinite() []float64 {",
		"func Fixed(xs [3]float64) [3]float64 {",
		"func Fixed32(xs [2]float32) [2]float32 {",
	} {
		if !strings.Contains(string(portSource), want) {
			t.Errorf("scaffold port.go is missing %q:\n%s", want, portSource)
		}
	}
	goBuildTest(t, crate, "build", ".")

	inputs := filepath.Join(root, "inputs.jsonl")
	writeGoFile(t, inputs, strings.Join([]string{
		`{"fn":"Scale","args":[[1.5,-2.25]]}`,
		`{"fn":"Half32","args":[[2,4]]}`,
		`{"fn":"Half32","args":[[]]}`,
		`{"fn":"Fixed","args":[[1.5,-2.5,3.25]]}`,
		`{"fn":"Fixed32","args":[[1.25,-0.5]]}`,
	}, "\n")+"\n")
	summary, err := Run(Options{CrateDir: crate, Unit: unit, Inputs: inputs})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if summary.Functions != 5 || summary.Cases == 0 {
		t.Fatalf("record summary = %+v", summary)
	}
	list, err := cases.Read(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range list {
		args, _ := json.Marshal(c.Args)
		ok, _ := json.Marshal(c.Ok)
		switch {
		case c.Fn == "Scale" && string(args) == "[[1.5,-2.25]]" && c.Err == "" && string(ok) == "[3,-4.5]":
			seen["Scale-input"] = true
		case c.Fn == "Half32" && string(args) == "[[2,4]]" && c.Err == "" && string(ok) == "[1,2]":
			seen["Half32-input"] = true
		case c.Fn == "Half32" && string(args) == "[[]]" && c.Err == "empty float slice":
			seen["Half32-error"] = true
		case c.Fn == "Fixed" && string(args) == "[[1.5,-2.5,3.25]]" && c.Err == "" && string(ok) == "[3.25,-2.5,1.5]":
			seen["Fixed-input"] = true
		case c.Fn == "Fixed32" && string(args) == "[[1.25,-0.5]]" && c.Err == "" && string(ok) == "[0,1.25]":
			seen["Fixed32-input"] = true
		case c.Fn == "NonFinite" && c.Err == "" && string(ok) == `[{"$number":"NaN"},{"$number":"Infinity"},{"$number":"-Infinity"},{"$number":"-0"},5e-324]`:
			seen["NonFinite-result"] = true
		}
	}
	for _, want := range []string{"Scale-input", "Half32-input", "Half32-error", "Fixed-input", "Fixed32-input", "NonFinite-result"} {
		if !seen[want] {
			t.Errorf("recorded cases lack %s; cases=%+v", want, list)
		}
	}

	synthResult, err := synth.Generate(synth.Options{CrateDir: crate})
	if err != nil {
		t.Fatalf("synth: %v", err)
	}
	if len(synthResult.Generated) != 5 {
		t.Fatalf("synth generated %v, skipped %+v", synthResult.Generated, synthResult.Skipped)
	}
	synthSource, err := os.ReadFile(filepath.Join(crate, "port.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`return []float64{float64(3), float64(-4.5)}, nil`,
		`return []float32{float32(1), float32(2)}, nil`,
		`return []float64{float64(math.NaN()), float64(math.Inf(1)), float64(math.Inf(-1)), float64(math.Copysign(0, -1)), float64(5e-324)}, nil`,
		`return [3]float64{float64(3.25), float64(-2.5), float64(1.5)}, nil`,
		`return [2]float32{float32(0), float32(1.25)}, nil`,
	} {
		if !strings.Contains(string(synthSource), want) {
			t.Errorf("synth port.go is missing %q:\n%s", want, synthSource)
		}
	}
	var exports []string
	for _, e := range unit.Exports {
		exports = append(exports, e.Name)
	}
	if _, err := bridge.Run(bridge.Options{CrateDir: crate, Crate: cratePath, Unit: unit.ID, Exports: exports}); err != nil {
		t.Fatalf("bridge: %v", err)
	}
	goBuildTest(t, crate, "build", "-o", filepath.Join(crate, "portctl"), "./cmd/portctl")
	if err := os.MkdirAll(filepath.Join(crate, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	goBuildTest(t, crate, "build", "-o", filepath.Join(crate, "work", "godriver"), "./cmd/godriver")

	out, err := diff.Run(diff.Options{CrateDir: crate})
	if err != nil {
		t.Fatalf("gate driver: %v", err)
	}
	blocked := map[string]string{}
	for _, e := range unit.Exports {
		blocked[e.Name] = ""
	}
	checks := diff.Check(out, nil, blocked)
	if !out.Passed() || !checks.Passed(out.Matched, out.Cases) {
		t.Fatalf("gate: matched %d/%d, missing=%v mismatches=%+v checks=%+v failed=%v",
			out.Matched, out.Cases, out.Missing, out.Mismatch, checks, checks.Failed(out.Matched, out.Cases))
	}
}

// Same-file defined scalar types use the underlying scalar for sample values and JSON range
// checks, then cast generated literals to the package-qualified original type.
func TestGoRecorderNamedScalarLiteralsAndInputs(t *testing.T) {
	sig := goSignature{
		Params: []goSignatureParam{
			{Name: "id", Type: "ID", Underlying: "string"},
			{Name: "count", Type: "Count", Underlying: "int64"},
			{Name: "flag", Type: "Flag", Underlying: "bool"},
		},
		HasResult:         true,
		Returns:           "ID",
		ReturnsUnderlying: "string",
		Valid:             true,
	}
	if !goAllSignatureTypes(sig) {
		t.Fatal("defined scalar parameters and result should be recordable")
	}
	lits, ok := goSignatureLiterals([]any{"a\nb", int64(-2), true}, sig.Params)
	if !ok {
		t.Fatal("goSignatureLiterals rejected defined scalar samples")
	}
	for i, want := range []string{`unit.ID("a\nb")`, "unit.Count(int64(-2))", "unit.Flag(true)"} {
		if lits[i] != want {
			t.Errorf("literal %d = %q, want %q", i, lits[i], want)
		}
	}
	input, ok := goSignatureInputLiteral(float64(255), goSignatureParam{Type: "Small", Underlying: "uint8"})
	if !ok || input != "unit.Small(uint8(255))" {
		t.Errorf("small input literal = %q, %v", input, ok)
	}
	if _, ok := goSignatureInputLiteral(float64(256), goSignatureParam{Type: "Small", Underlying: "uint8"}); ok {
		t.Error("defined uint8 input accepted 256")
	}
	if _, ok := goSignatureInputLiteral("wrong", goSignatureParam{Type: "Count", Underlying: "int64"}); ok {
		t.Error("defined int64 input accepted a string")
	}
	bad := goSignature{Params: []goSignatureParam{{Type: "Ratio", Underlying: "float64"}}, HasResult: true, Returns: "Ratio", ReturnsUnderlying: "float64", Valid: true}
	if goAllSignatureTypes(bad) {
		t.Error("a defined float type was accepted as recordable")
	}
}

// Bounded map inputs are JSON objects, so the recorder validates every scalar value against the
// map's Go element type and emits a typed composite literal. Generated samples must round-trip
// through goValues -> goLiteral for every accepted spelling, including byte/uint8 aliases.
func TestGoRecorderMapLiteralsAndInputs(t *testing.T) {
	good := []struct {
		typ  string
		in   any
		want string
	}{
		{"map[string]int", map[string]any{"b": float64(-2), "a": float64(1)}, `map[string]int{"a": int(1), "b": int(-2)}`},
		{"map[string]int64", map[string]any{"n": float64(1048576)}, `map[string]int64{"n": int64(1048576)}`},
		{"map[string]uint8", map[string]any{"max": float64(255)}, `map[string]uint8{"max": uint8(255)}`},
		{"map[string]byte", map[string]any{"z": float64(0)}, `map[string]byte{"z": byte(0)}`},
		{"map[string]string", map[string]any{"k": "a\nb"}, `map[string]string{"k": "a\nb"}`},
		{"map[string]bool", map[string]any{}, `map[string]bool{}`},
	}
	for _, c := range good {
		got, ok := goInputLiteral(c.in, c.typ)
		if !ok || got != c.want {
			t.Errorf("goInputLiteral(%v, %q) = %q, %v; want %q, true", c.in, c.typ, got, ok, c.want)
		}
	}
	bad := []struct {
		typ string
		in  any
	}{
		{"map[string]int", map[string]any{"a": "1"}},
		{"map[string]uint8", map[string]any{"a": float64(256)}},
		{"map[string]int", []any{float64(1)}},
		{"map[string]int", nil},
		{"map[string]int", map[string]any{"a": nil}},
		{"map[string]string", map[string]any{"a": map[string]any{}}},
	}
	for _, c := range bad {
		if got, ok := goInputLiteral(c.in, c.typ); ok {
			t.Errorf("goInputLiteral(%v, %q) accepted a bad map as %q", c.in, c.typ, got)
		}
	}
	for _, typ := range goRecorderMapTypes {
		for _, value := range goValues(typ) {
			if _, ok := goLiteral(value, typ); !ok {
				t.Errorf("goLiteral(%#v, %q) rejected a generated map sample", value, typ)
			}
		}
	}
	if !goAllScalarTypes([]string{"map[string]int"}, goSignature{HasResult: true, Returns: "map[string]int"}) {
		t.Error("supported map parameters and result should be recordable")
	}
	if goAllScalarTypes([]string{"map[string]float64"}, goSignature{}) {
		t.Error("an unsupported map parameter was accepted")
	}
	if goAllScalarTypes(nil, goSignature{HasResult: true, Returns: "map[string][][]int"}) {
		t.Error("a deeper map result was accepted")
	}
	if !goAllScalarTypes(nil, goSignature{HasResult: true, Returns: "[]int"}) {
		t.Error("a supported scalar slice result should be recordable")
	}
	for _, returns := range []string{"[]int", "[]int64", "[]uint8", "[]byte", "[]string", "[]bool", "[]float32", "[]float64"} {
		if !goAllScalarTypes(nil, goSignature{HasResult: true, Returns: returns}) {
			t.Errorf("supported slice result %q was rejected", returns)
		}
	}
	for _, returns := range []string{"[][]int", "map[string][]string", "[]map[string]bool", "map[string]map[string]int64"} {
		if !goAllScalarTypes(nil, goSignature{HasResult: true, Returns: returns}) {
			t.Errorf("supported nested collection result %q was rejected", returns)
		}
	}
	for _, returns := range []string{"[][]byte", "[][]float64", "[][][]int", "[]complex128", "[]complex64", "[9]int", "[]MyInt"} {
		if goAllScalarTypes(nil, goSignature{HasResult: true, Returns: returns}) {
			t.Errorf("unsupported slice result %q was accepted", returns)
		}
	}
}

// The bounded map shape crosses analyze -> scaffold -> record -> synth -> bridge -> build -> gate.
// Typed entry points also have to return concrete maps, which the synth table now emits.
func TestGoMapsAnalyzeScaffoldRecordSynthBuildGate(t *testing.T) {
	requireGo(t)
	root := t.TempDir()
	writeGoFile(t, filepath.Join(root, "go.mod"), "module example.com/gomaps\n\ngo 1.24\n")
	writeGoFile(t, filepath.Join(root, "maps", "maps.go"), `package maps

import (
	"errors"
	"sort"
	"strings"
)

func Count(m map[string]int) int {
	total := 0
	for k, v := range m {
		total += len(k) + v
	}
	return total
}

func Copy(m map[string]int) map[string]int {
	out := make(map[string]int, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func Maybe(n int) map[string]int {
	if n < 0 {
		return nil
	}
	return map[string]int{"n": n}
}

func Labels(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + "=" + m[k]
	}
	return strings.Join(parts, ",")
}

func Flags(m map[string]bool) bool {
	for _, v := range m {
		if !v {
			return false
		}
	}
	return true
}

func Offset(m map[string]int64, base int64) int64 {
	total := base
	for _, v := range m {
		total += v
	}
	return total
}

func ByteSum(m map[string]byte) int {
	total := 0
	for _, v := range m {
		total += int(v)
	}
	return total
}

func FromUint8(m map[string]uint8) int {
	total := 0
	for _, v := range m {
		total += int(v)
	}
	return total
}

func Make(n int) (map[string]int, error) {
	if n < 0 {
		return nil, errors.New("negative")
	}
	return map[string]int{"n": n, "double": 2 * n}, nil
}
`)
	unit := findGoUnit(t, root, "maps")
	if unit.Bridgeable != 9 {
		t.Fatalf("map fixture bridgeable = %d, want 9: %+v", unit.Bridgeable, unit.Exports)
	}
	for _, e := range unit.Exports {
		if e.Blocked != "" {
			t.Fatalf("map function %s is blocked: %s", e.Name, e.Blocked)
		}
	}

	crate := filepath.Join(root, "go-ports", "maps-go")
	cratePath := "example.com/gomaps/go-ports/maps-go"
	if _, err := scaffold.Run(scaffold.Options{CrateDir: crate, Unit: unit, Crate: cratePath}); err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	portSource, err := os.ReadFile(filepath.Join(crate, "port.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"func Count(m map[string]int) int {",
		"func Copy(m map[string]int) map[string]int {",
		"func Labels(m map[string]string) string {",
		"func Offset(m map[string]int64, base int64) int64 {",
		"func ByteSum(m map[string]byte) int {",
		"func Make(n int) (map[string]int, error) {",
		"return nil, err",
	} {
		if !strings.Contains(string(portSource), want) {
			t.Errorf("scaffold port.go is missing %q:\n%s", want, portSource)
		}
	}
	goBuildTest(t, crate, "build", ".")
	writeGoFile(t, filepath.Join(crate, "typed_maps_compile_test.go"), `package port

import "testing"

// The scaffold's native entry points keep concrete map signatures. synth later replaces them with
// the generic decision-table registry, which is what build/gate drive.
func TestTypedMapSignaturesCompile(t *testing.T) {
	var _ func(map[string]int) map[string]int = Copy
	var _ func(map[string]int) int = Count
	var _ func(map[string]string) string = Labels
	var _ func(map[string]bool) bool = Flags
	var _ func(map[string]int64, int64) int64 = Offset
	var _ func(map[string]byte) int = ByteSum
	var _ func(map[string]uint8) int = FromUint8
	var _ func(int) (map[string]int, error) = Make
	var _ func(int) map[string]int = Maybe
}
`)
	goBuildTest(t, crate, "test", ".")

	inputs := filepath.Join(root, "inputs.jsonl")
	writeGoFile(t, inputs, strings.Join([]string{
		`{"fn":"Count","args":[{"a":1,"b":2}]}`,
		`{"fn":"Copy","args":[{"a":1,"b":2}]}`,
		`{"fn":"Labels","args":[{"b":"x","a":"y"}]}`,
		`{"fn":"Flags","args":[{"yes":true,"no":false}]}`,
		`{"fn":"Offset","args":[{"a":1000000,"b":-2},5]}`,
		`{"fn":"ByteSum","args":[{"a":1,"b":255}]}`,
		`{"fn":"FromUint8","args":[{"x":7}]}`,
		`{"fn":"Make","args":[3]}`,
		`{"fn":"Make","args":[-1]}`,
		`{"fn":"Maybe","args":[4]}`,
		`{"fn":"Maybe","args":[-1]}`,
	}, "\n")+"\n")
	summary, err := Run(Options{CrateDir: crate, Unit: unit, Inputs: inputs})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if summary.Functions != 9 || summary.Cases == 0 {
		t.Fatalf("record summary = %+v", summary)
	}
	list, err := cases.Read(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range list {
		args, _ := json.Marshal(c.Args)
		switch {
		case c.Fn == "Count" && string(args) == `[{"a":1,"b":2}]` && c.Err == "" && c.Ok == float64(5):
			seen["Count-input"] = true
		case c.Fn == "Copy" && string(args) == `[{"a":1,"b":2}]` && c.Err == "":
			if m, ok := c.Ok.(map[string]any); ok && m["a"] == float64(1) && m["b"] == float64(2) {
				seen["Copy-input"] = true
			}
		case c.Fn == "Labels" && string(args) == `[{"a":"y","b":"x"}]` && c.Err == "" && c.Ok == "a=y,b=x":
			seen["Labels-input"] = true
		case c.Fn == "Flags" && string(args) == `[{"no":false,"yes":true}]` && c.Err == "" && c.Ok == false:
			seen["Flags-input"] = true
		case c.Fn == "Offset" && string(args) == `[{"a":1000000,"b":-2},5]` && c.Err == "" && c.Ok == float64(1000003):
			seen["Offset-input"] = true
		case c.Fn == "ByteSum" && string(args) == `[{"a":1,"b":255}]` && c.Err == "" && c.Ok == float64(256):
			seen["ByteSum-input"] = true
		case c.Fn == "FromUint8" && string(args) == `[{"x":7}]` && c.Err == "" && c.Ok == float64(7):
			seen["FromUint8-input"] = true
		case c.Fn == "Make" && string(args) == `[3]` && c.Err == "":
			if m, ok := c.Ok.(map[string]any); ok && m["n"] == float64(3) && m["double"] == float64(6) {
				seen["Make-input"] = true
			}
		case c.Fn == "Make" && string(args) == `[-1]` && c.Err == "negative":
			seen["Make-error"] = true
		case c.Fn == "Maybe" && string(args) == `[4]` && c.Err == "":
			if m, ok := c.Ok.(map[string]any); ok && m["n"] == float64(4) {
				seen["Maybe-value"] = true
			}
		case c.Fn == "Maybe" && string(args) == `[-1]` && c.Err == "" && c.Ok == nil:
			seen["Maybe-nil"] = true
		}
	}
	for _, want := range []string{"Count-input", "Copy-input", "Labels-input", "Flags-input", "Offset-input", "ByteSum-input", "FromUint8-input", "Make-input", "Make-error", "Maybe-value", "Maybe-nil"} {
		if !seen[want] {
			t.Errorf("recorded cases lack %s; cases=%+v", want, list)
		}
	}

	synthResult, err := synth.Generate(synth.Options{CrateDir: crate})
	if err != nil {
		t.Fatalf("synth: %v", err)
	}
	if len(synthResult.Generated) != 9 {
		t.Fatalf("synth generated %v, skipped %+v", synthResult.Generated, synthResult.Skipped)
	}
	synthSource, err := os.ReadFile(filepath.Join(crate, "port.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(synthSource), `return map[string]int{"double": 6, "n": 3}, nil`) {
		t.Errorf("synth did not emit a concrete map result for Make(3):\n%s", synthSource)
	}
	if !strings.Contains(string(synthSource), `return map[string]int(nil), nil`) {
		t.Errorf("synth did not emit a nil map result for Maybe(-1):\n%s", synthSource)
	}

	var exports []string
	for _, e := range unit.Exports {
		exports = append(exports, e.Name)
	}
	if _, err := bridge.Run(bridge.Options{CrateDir: crate, Crate: cratePath, Unit: unit.ID, Exports: exports}); err != nil {
		t.Fatalf("bridge: %v", err)
	}
	goBuildTest(t, crate, "build", "-o", filepath.Join(crate, "portctl"), "./cmd/portctl")
	if err := os.MkdirAll(filepath.Join(crate, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	goBuildTest(t, crate, "build", "-o", filepath.Join(crate, "work", "godriver"), "./cmd/godriver")

	out, err := diff.Run(diff.Options{CrateDir: crate})
	if err != nil {
		t.Fatalf("gate driver: %v", err)
	}
	blocked := map[string]string{}
	for _, e := range unit.Exports {
		blocked[e.Name] = ""
	}
	checks := diff.Check(out, nil, blocked)
	if !out.Passed() || !checks.Passed(out.Matched, out.Cases) {
		t.Fatalf("gate: matched %d/%d, missing=%v mismatches=%+v checks=%+v failed=%v",
			out.Matched, out.Cases, out.Missing, out.Mismatch, checks, checks.Failed(out.Matched, out.Cases))
	}
}

// Two-layer collection parameters and results cross analyze -> scaffold -> record -> synth ->
// bridge -> build -> gate. The generated native stubs keep concrete nested signatures, the
// recorder samples and --inputs literals preserve typed nil collections, and synth emits concrete
// nested literals so the gate compares the recorded answers exactly.
func TestGoNestedCollectionsAnalyzeScaffoldRecordSynthBuildGate(t *testing.T) {
	requireGo(t)
	root := t.TempDir()
	writeGoFile(t, filepath.Join(root, "go.mod"), "module example.com/gonested\n\ngo 1.24\n")
	writeGoFile(t, filepath.Join(root, "nested", "nested.go"), `package nested

import "errors"

func Matrix(rows [][]int) [][]int { return rows }

func Group(m map[string][]int) map[string][]int { return m }

func Rows(rows []map[string]int) []map[string]int { return rows }

func Lookup(m map[string]map[string]bool) map[string]map[string]bool { return m }

func Total(rows [][]int) int {
	total := 0
	for _, row := range rows {
		for _, v := range row {
			total += v
		}
	}
	return total
}

func Maybe(n int) [][]string {
	if n < 0 {
		return nil
	}
	if n == 0 {
		return [][]string{}
	}
	return [][]string{{"n"}, {}}
}

func Fail(n int) (map[string][]int, error) {
	if n < 0 {
		return nil, errors.New("negative")
	}
	return map[string][]int{"n": {n}}, nil
}

func Count(m map[string][]string) int {
	total := 0
	for _, xs := range m {
		total += len(xs)
	}
	return total
}
`)
	unit := findGoUnit(t, root, "nested")
	if unit.Bridgeable != 8 {
		t.Fatalf("nested collection fixture bridgeable = %d, want 8: %+v", unit.Bridgeable, unit.Exports)
	}
	for _, e := range unit.Exports {
		if e.Blocked != "" {
			t.Fatalf("nested collection function %s is blocked: %s", e.Name, e.Blocked)
		}
	}

	crate := filepath.Join(root, "go-ports", "nested-go")
	cratePath := "example.com/gonested/go-ports/nested-go"
	if _, err := scaffold.Run(scaffold.Options{CrateDir: crate, Unit: unit, Crate: cratePath}); err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	portSource, err := os.ReadFile(filepath.Join(crate, "port.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"func Matrix(rows [][]int) [][]int {",
		"func Group(m map[string][]int) map[string][]int {",
		"func Rows(rows []map[string]int) []map[string]int {",
		"func Lookup(m map[string]map[string]bool) map[string]map[string]bool {",
		"func Total(rows [][]int) int {",
		"func Maybe(n int) [][]string {",
		"func Fail(n int) (map[string][]int, error) {",
		"func Count(m map[string][]string) int {",
		"return nil, err",
	} {
		if !strings.Contains(string(portSource), want) {
			t.Errorf("scaffold port.go is missing %q:\n%s", want, portSource)
		}
	}
	goBuildTest(t, crate, "build", ".")
	writeGoFile(t, filepath.Join(crate, "typed_nested_compile_test.go"), `package port

import "testing"

func TestTypedNestedCollectionSignaturesCompile(t *testing.T) {
	var _ func([][]int) [][]int = Matrix
	var _ func(map[string][]int) map[string][]int = Group
	var _ func([]map[string]int) []map[string]int = Rows
	var _ func(map[string]map[string]bool) map[string]map[string]bool = Lookup
	var _ func([][]int) int = Total
	var _ func(int) [][]string = Maybe
	var _ func(int) (map[string][]int, error) = Fail
	var _ func(map[string][]string) int = Count
}
`)
	goBuildTest(t, crate, "test", ".")

	inputs := filepath.Join(root, "inputs.jsonl")
	writeGoFile(t, inputs, strings.Join([]string{
		`{"fn":"Matrix","args":[[[1,2],[],null]]}`,
		`{"fn":"Group","args":[{"a":[1,2],"none":null}]}`,
		`{"fn":"Rows","args":[[{"ok":1},null]]}`,
		`{"fn":"Lookup","args":[{"a":{"n":true},"b":null}]}`,
		`{"fn":"Total","args":[[[1,2],[3]]]}`,
		`{"fn":"Maybe","args":[0]}`,
		`{"fn":"Maybe","args":[-1]}`,
		`{"fn":"Fail","args":[-1]}`,
		`{"fn":"Fail","args":[4]}`,
		`{"fn":"Count","args":[{"a":["x","y"],"b":[]}]}`,
	}, "\n")+"\n")
	summary, err := Run(Options{CrateDir: crate, Unit: unit, Inputs: inputs})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if summary.Functions != 8 || summary.Cases == 0 {
		t.Fatalf("record summary = %+v", summary)
	}
	list, err := cases.Read(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range list {
		args, _ := json.Marshal(c.Args)
		switch {
		case c.Fn == "Matrix" && string(args) == `[[[1,2],[],null]]` && c.Err == "":
			rows, ok := c.Ok.([]any)
			if ok && len(rows) == 3 {
				first, _ := rows[0].([]any)
				second, _ := rows[1].([]any)
				if len(first) == 2 && first[0] == float64(1) && first[1] == float64(2) && len(second) == 0 && rows[2] == nil {
					seen["Matrix-input"] = true
				}
			}
		case c.Fn == "Group" && string(args) == `[{"a":[1,2],"none":null}]` && c.Err == "":
			m, ok := c.Ok.(map[string]any)
			if ok && m["none"] == nil {
				a, okA := m["a"].([]any)
				seen["Group-input"] = okA && len(a) == 2
			}
		case c.Fn == "Rows" && string(args) == `[[{"ok":1},null]]` && c.Err == "":
			rows, ok := c.Ok.([]any)
			if ok && len(rows) == 2 && rows[1] == nil {
				first, _ := rows[0].(map[string]any)
				seen["Rows-input"] = first["ok"] == float64(1)
			}
		case c.Fn == "Lookup" && string(args) == `[{"a":{"n":true},"b":null}]` && c.Err == "":
			m, ok := c.Ok.(map[string]any)
			if ok && m["b"] == nil {
				a, _ := m["a"].(map[string]any)
				seen["Lookup-input"] = a["n"] == true
			}
		case c.Fn == "Total" && string(args) == `[[[1,2],[3]]]` && c.Err == "" && c.Ok == float64(6):
			seen["Total-input"] = true
		case c.Fn == "Maybe" && string(args) == `[0]` && c.Err == "":
			rows, ok := c.Ok.([]any)
			seen["Maybe-empty"] = ok && len(rows) == 0
		case c.Fn == "Maybe" && string(args) == `[-1]` && c.Err == "" && c.Ok == nil:
			seen["Maybe-nil"] = true
		case c.Fn == "Fail" && string(args) == `[-1]` && c.Err == "negative":
			seen["Fail-error"] = true
		case c.Fn == "Fail" && string(args) == `[4]` && c.Err == "":
			m, ok := c.Ok.(map[string]any)
			if ok {
				n, _ := m["n"].([]any)
				seen["Fail-value"] = len(n) == 1 && n[0] == float64(4)
			}
		case c.Fn == "Count" && string(args) == `[{"a":["x","y"],"b":[]}]` && c.Err == "" && c.Ok == float64(2):
			seen["Count-input"] = true
		}
	}
	for _, want := range []string{"Matrix-input", "Group-input", "Rows-input", "Lookup-input", "Total-input", "Maybe-empty", "Maybe-nil", "Fail-error", "Fail-value", "Count-input"} {
		if !seen[want] {
			t.Errorf("recorded cases lack %s; cases=%+v", want, list)
		}
	}

	synthResult, err := synth.Generate(synth.Options{CrateDir: crate})
	if err != nil {
		t.Fatalf("synth: %v", err)
	}
	if len(synthResult.Generated) != 8 {
		t.Fatalf("synth generated %v, skipped %+v", synthResult.Generated, synthResult.Skipped)
	}
	synthSource, err := os.ReadFile(filepath.Join(crate, "port.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`return [][]int{[]int{1, 2}, []int{}, []int(nil)}, nil`,
		`return map[string][]int{"a": []int{1, 2}, "none": []int(nil)}, nil`,
		`return []map[string]int{map[string]int{"ok": 1}, map[string]int(nil)}, nil`,
		`return map[string]map[string]bool{"a": map[string]bool{"n": true}, "b": map[string]bool(nil)}, nil`,
		`return [][]string{}, nil`,
		`return [][]string(nil), nil`,
		`return nil, fmt.Errorf("%s", "negative")`,
	} {
		if !strings.Contains(string(synthSource), want) {
			t.Errorf("synth did not emit %q:\n%s", want, synthSource)
		}
	}

	var exports []string
	for _, e := range unit.Exports {
		exports = append(exports, e.Name)
	}
	if _, err := bridge.Run(bridge.Options{CrateDir: crate, Crate: cratePath, Unit: unit.ID, Exports: exports}); err != nil {
		t.Fatalf("bridge: %v", err)
	}
	goBuildTest(t, crate, "build", "-o", filepath.Join(crate, "portctl"), "./cmd/portctl")
	if err := os.MkdirAll(filepath.Join(crate, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	goBuildTest(t, crate, "build", "-o", filepath.Join(crate, "work", "godriver"), "./cmd/godriver")

	out, err := diff.Run(diff.Options{CrateDir: crate})
	if err != nil {
		t.Fatalf("gate driver: %v", err)
	}
	blocked := map[string]string{}
	for _, e := range unit.Exports {
		blocked[e.Name] = ""
	}
	checks := diff.Check(out, nil, blocked)
	if !out.Passed() || !checks.Passed(out.Matched, out.Cases) {
		t.Fatalf("gate: matched %d/%d, missing=%v mismatches=%+v checks=%+v failed=%v",
			out.Matched, out.Cases, out.Missing, out.Mismatch, checks, checks.Failed(out.Matched, out.Cases))
	}
}

// Bounded scalar slice results cross analyze -> scaffold -> record -> synth -> bridge -> build ->
// gate. The typed native scaffold carries nilable slice zeros, and the synth table emits concrete
// slice literals (including nil and empty) so the gate compares the recorded answers exactly.
func TestGoSliceResultsAnalyzeScaffoldRecordSynthBuildGate(t *testing.T) {
	requireGo(t)
	root := t.TempDir()
	writeGoFile(t, filepath.Join(root, "go.mod"), "module example.com/goslices\n\ngo 1.24\n")
	writeGoFile(t, filepath.Join(root, "slices", "slices.go"), `package slices

import (
	"errors"
	"strings"
)

func bounded(n int) int {
	if n < 0 {
		return 0
	}
	if n > 8 {
		return 8
	}
	return n
}

func Grow(xs []int, n int) ([]int, error) {
	if n < 0 {
		return nil, errors.New("negative")
	}
	out := append([]int(nil), xs...)
	for i := 0; i < bounded(n); i++ {
		out = append(out, i)
	}
	return out, nil
}

func Maybe(n int) []int {
	if n < 0 {
		return nil
	}
	return []int{n, n + 1}
}

func Squares(n int) []int64 {
	out := make([]int64, bounded(n))
	for i := range out {
		out[i] = int64(i * i)
	}
	return out
}

func Encode(s string) []byte {
	return []byte(s)
}

func Raw(n int) []uint8 {
	out := make([]uint8, bounded(n))
	for i := range out {
		out[i] = uint8(i)
	}
	return out
}

func Split(s string) []string {
	return strings.Split(s, "|")
}

func Flags(n int) []bool {
	if n < 0 {
		return nil
	}
	out := make([]bool, bounded(n))
	for i := range out {
		out[i] = i%2 == 0
	}
	return out
}
`)
	unit := findGoUnit(t, root, "slices")
	if unit.Bridgeable != 7 {
		t.Fatalf("slice fixture bridgeable = %d, want 7: %+v", unit.Bridgeable, unit.Exports)
	}
	for _, e := range unit.Exports {
		if e.Blocked != "" {
			t.Fatalf("slice-return function %s is blocked: %s", e.Name, e.Blocked)
		}
	}

	crate := filepath.Join(root, "go-ports", "slices-go")
	cratePath := "example.com/goslices/go-ports/slices-go"
	if _, err := scaffold.Run(scaffold.Options{CrateDir: crate, Unit: unit, Crate: cratePath}); err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	portSource, err := os.ReadFile(filepath.Join(crate, "port.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"func Grow(xs []int, n int) ([]int, error) {",
		"func Maybe(n int) []int {",
		"func Squares(n int) []int64 {",
		"func Encode(s string) []byte {",
		"func Raw(n int) []uint8 {",
		"func Split(s string) []string {",
		"func Flags(n int) []bool {",
		"return nil, err",
	} {
		if !strings.Contains(string(portSource), want) {
			t.Errorf("scaffold port.go is missing %q:\n%s", want, portSource)
		}
	}
	goBuildTest(t, crate, "build", ".")
	writeGoFile(t, filepath.Join(crate, "typed_slices_compile_test.go"), `package port

import "testing"

// The scaffold's native entry points keep concrete slice signatures. synth later replaces them
// with the generic decision-table registry, which is what build/gate drive.
func TestTypedSliceSignaturesCompile(t *testing.T) {
	var _ func([]int, int) ([]int, error) = Grow
	var _ func(int) []int = Maybe
	var _ func(int) []int64 = Squares
	var _ func(string) []byte = Encode
	var _ func(int) []uint8 = Raw
	var _ func(string) []string = Split
	var _ func(int) []bool = Flags
}
`)
	goBuildTest(t, crate, "test", ".")

	inputs := filepath.Join(root, "inputs.jsonl")
	writeGoFile(t, inputs, strings.Join([]string{
		`{"fn":"Grow","args":[[1,2],2]}`,
		`{"fn":"Grow","args":[[], -1]}`,
		`{"fn":"Maybe","args":[-1]}`,
		`{"fn":"Squares","args":[4]}`,
		`{"fn":"Encode","args":["hé"]}`,
		`{"fn":"Raw","args":[3]}`,
		`{"fn":"Split","args":["a|b"]}`,
		`{"fn":"Flags","args":[3]}`,
		`{"fn":"Flags","args":[-1]}`,
	}, "\n")+"\n")
	summary, err := Run(Options{CrateDir: crate, Unit: unit, Inputs: inputs})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if summary.Functions != 7 || summary.Cases == 0 {
		t.Fatalf("record summary = %+v", summary)
	}
	list, err := cases.Read(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	ints := func(v any, want ...float64) bool {
		items, ok := v.([]any)
		if !ok || len(items) != len(want) {
			return false
		}
		for i, w := range want {
			if items[i] != w {
				return false
			}
		}
		return true
	}
	seen := map[string]bool{}
	for _, c := range list {
		switch {
		case c.Fn == "Grow" && c.Err == "" && ints(c.Ok, 1, 2, 0, 1):
			seen["Grow-value"] = true
		case c.Fn == "Grow" && c.Err == "negative":
			seen["Grow-error"] = true
		case c.Fn == "Maybe" && c.Err == "" && c.Ok == nil:
			seen["Maybe-nil"] = true
		case c.Fn == "Squares" && c.Err == "" && ints(c.Ok, 0, 1, 4, 9):
			seen["Squares-value"] = true
		case c.Fn == "Encode" && c.Err == "" && ints(c.Ok, 104, 195, 169):
			seen["Encode-value"] = true
		case c.Fn == "Raw" && c.Err == "" && ints(c.Ok, 0, 1, 2):
			seen["Raw-value"] = true
		case c.Fn == "Split" && c.Err == "":
			if items, ok := c.Ok.([]any); ok && len(items) == 2 && items[0] == "a" && items[1] == "b" {
				seen["Split-value"] = true
			}
		case c.Fn == "Flags" && c.Err == "" && c.Ok == nil:
			seen["Flags-nil"] = true
		case c.Fn == "Flags" && c.Err == "":
			if items, ok := c.Ok.([]any); ok && len(items) == 3 && items[0] == true && items[1] == false && items[2] == true {
				seen["Flags-value"] = true
			}
		}
	}
	for _, want := range []string{"Grow-value", "Grow-error", "Maybe-nil", "Squares-value", "Encode-value", "Raw-value", "Split-value", "Flags-value", "Flags-nil"} {
		if !seen[want] {
			t.Errorf("recorded cases lack %s; cases=%+v", want, list)
		}
	}

	synthResult, err := synth.Generate(synth.Options{CrateDir: crate})
	if err != nil {
		t.Fatalf("synth: %v", err)
	}
	if len(synthResult.Generated) != 7 {
		t.Fatalf("synth generated %v, skipped %+v", synthResult.Generated, synthResult.Skipped)
	}
	synthSource, err := os.ReadFile(filepath.Join(crate, "port.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`return []int{1, 2, 0, 1}, nil`,
		`return []int(nil), nil`,
		`return []int64{0, 1, 4, 9}, nil`,
		`return []byte{104, 195, 169}, nil`,
		`return []uint8{0, 1, 2}, nil`,
		`return []string{"a", "b"}, nil`,
		`return []bool{true, false, true}, nil`,
	} {
		if !strings.Contains(string(synthSource), want) {
			t.Errorf("synth did not emit %q:\n%s", want, synthSource)
		}
	}

	var exports []string
	for _, e := range unit.Exports {
		exports = append(exports, e.Name)
	}
	if _, err := bridge.Run(bridge.Options{CrateDir: crate, Crate: cratePath, Unit: unit.ID, Exports: exports}); err != nil {
		t.Fatalf("bridge: %v", err)
	}
	goBuildTest(t, crate, "build", "-o", filepath.Join(crate, "portctl"), "./cmd/portctl")
	if err := os.MkdirAll(filepath.Join(crate, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	goBuildTest(t, crate, "build", "-o", filepath.Join(crate, "work", "godriver"), "./cmd/godriver")

	out, err := diff.Run(diff.Options{CrateDir: crate})
	if err != nil {
		t.Fatalf("gate driver: %v", err)
	}
	blocked := map[string]string{}
	for _, e := range unit.Exports {
		blocked[e.Name] = ""
	}
	checks := diff.Check(out, nil, blocked)
	if !out.Passed() || !checks.Passed(out.Matched, out.Cases) {
		t.Fatalf("gate: matched %d/%d, missing=%v mismatches=%+v checks=%+v failed=%v",
			out.Matched, out.Cases, out.Missing, out.Mismatch, checks, checks.Failed(out.Matched, out.Cases))
	}
}

// Same-file defined scalar types cross analyze -> scaffold -> record -> synth -> bridge -> build
// -> gate. Their source spelling stays in native signatures and driver literals, while JSON keeps
// the plain scalar wire shape. Aliases, chains and nested named collections remain blocked.
func TestGoNamedScalarsAnalyzeScaffoldRecordSynthBuildGate(t *testing.T) {
	requireGo(t)
	root := t.TempDir()
	writeGoFile(t, filepath.Join(root, "go.mod"), "module example.com/gonamed\n\ngo 1.24\n")
	writeGoFile(t, filepath.Join(root, "named", "named.go"), `package named

import (
	"errors"
	"strconv"
)

type ID string
type Count int64
type Small uint8
type Raw byte
type Flag bool
type Num int

func Echo(id ID) ID { return id }

func AddID(id ID, suffix string) ID { return ID(string(id) + suffix) }

func Total(a Count, b Count) Count { return a + b }

func Next(s Small) Small { return s + 1 }

func RawNext(b Raw) Raw { return b + 1 }

func Toggle(f Flag) Flag { return !f }

func Double(n Num) Num { return n * 2 }

func SplitID(id ID) (ID, error) {
	if id == "" {
		return "", errors.New("empty")
	}
	return ID(strconv.Itoa(len(id)) + ":" + string(id)), nil
}
`)
	unit := findGoUnit(t, root, "named")
	if unit.Bridgeable != 8 {
		t.Fatalf("named fixture bridgeable = %d, want 8: %+v", unit.Bridgeable, unit.Exports)
	}
	for _, e := range unit.Exports {
		if e.Blocked != "" {
			t.Fatalf("named function %s is blocked: %s", e.Name, e.Blocked)
		}
	}

	crate := filepath.Join(root, "go-ports", "named-go")
	cratePath := "example.com/gonamed/go-ports/named-go"
	if _, err := scaffold.Run(scaffold.Options{CrateDir: crate, Unit: unit, Crate: cratePath}); err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	portSource, err := os.ReadFile(filepath.Join(crate, "port.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"type ID string",
		"type Count int64",
		"type Small uint8",
		"type Raw byte",
		"type Flag bool",
		"type Num int",
		"func Echo(id ID) ID {",
		"func AddID(id ID, suffix string) ID {",
		"func Total(a Count, b Count) Count {",
		"func Toggle(f Flag) Flag {",
		"func SplitID(id ID) (ID, error) {",
		`return ID(""), err`,
	} {
		if !strings.Contains(string(portSource), want) {
			t.Errorf("scaffold port.go is missing %q:\n%s", want, portSource)
		}
	}
	manifest, err := os.ReadFile(filepath.Join(crate, "golang-anything.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(manifest), `"go_types": {"Count":"int64","Flag":"bool","ID":"string","Num":"int","Raw":"byte","Small":"uint8"}`) {
		t.Errorf("manifest is missing deterministic go_types:\n%s", manifest)
	}
	goBuildTest(t, crate, "build", ".")
	writeGoFile(t, filepath.Join(crate, "typed_named_compile_test.go"), `package port

import "testing"

// The scaffold's native entry points keep concrete defined-type signatures. synth later replaces
// them with the generic decision-table registry, which is what build/gate drive.
func TestTypedNamedSignaturesCompile(t *testing.T) {
	var _ func(ID) ID = Echo
	var _ func(ID, string) ID = AddID
	var _ func(Count, Count) Count = Total
	var _ func(Small) Small = Next
	var _ func(Raw) Raw = RawNext
	var _ func(Flag) Flag = Toggle
	var _ func(Num) Num = Double
	var _ func(ID) (ID, error) = SplitID
}
`)
	goBuildTest(t, crate, "test", ".")

	inputs := filepath.Join(root, "inputs.jsonl")
	writeGoFile(t, inputs, strings.Join([]string{
		`{"fn":"Echo","args":["abc"]}`,
		`{"fn":"Echo","args":[""]}`,
		`{"fn":"AddID","args":["a","b"]}`,
		`{"fn":"Total","args":[4,5]}`,
		`{"fn":"Next","args":[7]}`,
		`{"fn":"RawNext","args":[7]}`,
		`{"fn":"Toggle","args":[true]}`,
		`{"fn":"Double","args":[7]}`,
		`{"fn":"SplitID","args":["abcd"]}`,
		`{"fn":"SplitID","args":[""]}`,
	}, "\n")+"\n")
	summary, err := Run(Options{CrateDir: crate, Unit: unit, Inputs: inputs})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if summary.Functions != 8 || summary.Cases == 0 {
		t.Fatalf("record summary = %+v", summary)
	}
	list, err := cases.Read(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range list {
		args, _ := json.Marshal(c.Args)
		switch {
		case c.Fn == "Echo" && string(args) == `["abc"]` && c.Err == "" && c.Ok == "abc":
			seen["Echo-value"] = true
		case c.Fn == "Echo" && string(args) == `[""]` && c.Err == "" && c.Ok == "":
			seen["Echo-empty"] = true
		case c.Fn == "AddID" && string(args) == `["a","b"]` && c.Err == "" && c.Ok == "ab":
			seen["AddID-value"] = true
		case c.Fn == "Total" && string(args) == `[4,5]` && c.Err == "" && c.Ok == float64(9):
			seen["Total-value"] = true
		case c.Fn == "Next" && string(args) == `[7]` && c.Err == "" && c.Ok == float64(8):
			seen["Next-value"] = true
		case c.Fn == "RawNext" && string(args) == `[7]` && c.Err == "" && c.Ok == float64(8):
			seen["RawNext-value"] = true
		case c.Fn == "Toggle" && string(args) == `[true]` && c.Err == "" && c.Ok == false:
			seen["Toggle-value"] = true
		case c.Fn == "Double" && string(args) == `[7]` && c.Err == "" && c.Ok == float64(14):
			seen["Double-value"] = true
		case c.Fn == "SplitID" && string(args) == `["abcd"]` && c.Err == "" && c.Ok == "4:abcd":
			seen["SplitID-value"] = true
		case c.Fn == "SplitID" && string(args) == `[""]` && c.Err == "empty":
			seen["SplitID-error"] = true
		}
	}
	for _, want := range []string{"Echo-value", "Echo-empty", "AddID-value", "Total-value", "Next-value", "RawNext-value", "Toggle-value", "Double-value", "SplitID-value", "SplitID-error"} {
		if !seen[want] {
			t.Errorf("recorded cases lack %s; cases=%+v", want, list)
		}
	}

	synthResult, err := synth.Generate(synth.Options{CrateDir: crate})
	if err != nil {
		t.Fatalf("synth: %v", err)
	}
	if len(synthResult.Generated) != 8 {
		t.Fatalf("synth generated %v, skipped %+v", synthResult.Generated, synthResult.Skipped)
	}
	synthSource, err := os.ReadFile(filepath.Join(crate, "port.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"type ID string",
		"type Count int64",
		`return ID("abc"), nil`,
		`return ID("ab"), nil`,
		`return ID("4:abcd"), nil`,
		"return Count(9), nil",
		"return Small(8), nil",
		"return Raw(8), nil",
		"return Flag(false), nil",
		"return Num(14), nil",
	} {
		if !strings.Contains(string(synthSource), want) {
			t.Errorf("synth did not emit %q:\n%s", want, synthSource)
		}
	}

	var exports []string
	for _, e := range unit.Exports {
		exports = append(exports, e.Name)
	}
	if _, err := bridge.Run(bridge.Options{CrateDir: crate, Crate: cratePath, Unit: unit.ID, Exports: exports}); err != nil {
		t.Fatalf("bridge: %v", err)
	}
	goBuildTest(t, crate, "build", "-o", filepath.Join(crate, "portctl"), "./cmd/portctl")
	if err := os.MkdirAll(filepath.Join(crate, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	goBuildTest(t, crate, "build", "-o", filepath.Join(crate, "work", "godriver"), "./cmd/godriver")

	out, err := diff.Run(diff.Options{CrateDir: crate})
	if err != nil {
		t.Fatalf("gate driver: %v", err)
	}
	blocked := map[string]string{}
	for _, e := range unit.Exports {
		blocked[e.Name] = ""
	}
	checks := diff.Check(out, nil, blocked)
	if !out.Passed() || !checks.Passed(out.Matched, out.Cases) {
		t.Fatalf("gate: matched %d/%d, missing=%v mismatches=%+v checks=%+v failed=%v",
			out.Matched, out.Cases, out.Missing, out.Mismatch, checks, checks.Failed(out.Matched, out.Cases))
	}
}

// Same-file scalar-field structs cross the bridge as JSON objects. Native signatures and
// scaffolded types keep the source spelling, the recorder constructs package-qualified struct
// literals, synth returns concrete struct values, and the generic driver proves them through gate.
// Slice/map fields, embedded fields, unexported fields, tag options and custom codecs stay blocked.
func TestGoStructsAnalyzeScaffoldRecordSynthBuildGate(t *testing.T) {
	requireGo(t)
	root := t.TempDir()
	writeGoFile(t, filepath.Join(root, "go.mod"), "module example.com/gostructs\n\ngo 1.24\n")
	writeGoFile(t, filepath.Join(root, "people", "people.go"), `package people

import "errors"

type Profile struct {
	Name   string
	Age    int
	Active bool
	Score  int64
	Level  uint8
	Alias  string `+"`json:\"alias_name\"`"+`
}

func Echo(p Profile) Profile { return p }

func Birthday(p Profile) Profile {
	p.Age++
	p.Score += 10
	return p
}

func Rename(p Profile) (Profile, error) {
	if p.Name == "" {
		return Profile{}, errors.New("empty")
	}
	p.Name = p.Alias + p.Name
	return p, nil
}

func Current() Profile {
	return Profile{Name: "Ada", Age: 36, Active: true, Score: 42, Level: 7, Alias: "ada"}
}

func Adjust(p Profile, delta int64) Profile {
	p.Score += delta
	return p
}
`)
	unit := findGoUnit(t, root, "people")
	if unit.Bridgeable != 5 {
		t.Fatalf("struct fixture bridgeable = %d, want 5: %+v", unit.Bridgeable, unit.Exports)
	}
	for _, e := range unit.Exports {
		if e.Blocked != "" {
			t.Fatalf("struct function %s is blocked: %s", e.Name, e.Blocked)
		}
	}

	crate := filepath.Join(root, "go-ports", "people-go")
	cratePath := "example.com/gostructs/go-ports/people-go"
	if _, err := scaffold.Run(scaffold.Options{CrateDir: crate, Unit: unit, Crate: cratePath}); err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	portSource, err := os.ReadFile(filepath.Join(crate, "port.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"type Profile struct {",
		"Name   string",
		"Age    int",
		"Active bool",
		"Score  int64",
		"Level  uint8",
		"Alias  string `json:\"alias_name\"`",
		"func Echo(p Profile) Profile {",
		"func Birthday(p Profile) Profile {",
		"func Rename(p Profile) (Profile, error) {",
		"func Current() Profile {",
		"func Adjust(p Profile, delta int64) Profile {",
		"return Profile{}, err",
		"typed, ok := v.(Profile)",
	} {
		if !strings.Contains(string(portSource), want) {
			t.Errorf("scaffold port.go is missing %q:\n%s", want, portSource)
		}
	}
	manifest, err := os.ReadFile(filepath.Join(crate, "golang-anything.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(manifest), `"go_structs": {"Profile":[{"name":"Name","json":"Name","type":"string"},{"name":"Age","json":"Age","type":"int"},{"name":"Active","json":"Active","type":"bool"},{"name":"Score","json":"Score","type":"int64"},{"name":"Level","json":"Level","type":"uint8"},{"name":"Alias","json":"alias_name","type":"string"}]}`) {
		t.Errorf("manifest is missing deterministic go_structs:\n%s", manifest)
	}
	goBuildTest(t, crate, "build", ".")
	writeGoFile(t, filepath.Join(crate, "typed_struct_compile_test.go"), `package port

import "testing"

func TestTypedStructSignaturesCompile(t *testing.T) {
	var _ func(Profile) Profile = Echo
	var _ func(Profile) Profile = Birthday
	var _ func(Profile) (Profile, error) = Rename
	var _ func() Profile = Current
	var _ func(Profile, int64) Profile = Adjust
}
`)
	goBuildTest(t, crate, "test", ".")

	inputs := filepath.Join(root, "inputs.jsonl")
	writeGoFile(t, inputs, strings.Join([]string{
		`{"fn":"Echo","args":[{"Name":"Ada","Age":36,"Active":true,"Score":42,"Level":7,"alias_name":"ada"}]}`,
		`{"fn":"Echo","args":[{"Name":"","Age":-5,"Active":false,"Score":0,"Level":0,"alias_name":""}]}`,
		`{"fn":"Birthday","args":[{"Name":"Lin","Age":30,"Active":true,"Score":5,"Level":2,"alias_name":"lin"}]}`,
		`{"fn":"Rename","args":[{"Name":"Ada","Age":36,"Active":true,"Score":42,"Level":7,"alias_name":"ada-"}]}`,
		`{"fn":"Rename","args":[{"Name":"","Age":0,"Active":false,"Score":0,"Level":0,"alias_name":""}]}`,
		`{"fn":"Adjust","args":[{"Name":"Ada","Age":36,"Active":true,"Score":42,"Level":7,"alias_name":"ada"},8]}`,
	}, "\n")+"\n")
	summary, err := Run(Options{CrateDir: crate, Unit: unit, Inputs: inputs})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if summary.Functions != 5 || summary.Cases == 0 {
		t.Fatalf("record summary = %+v", summary)
	}
	list, err := cases.Read(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range list {
		raw, _ := json.Marshal(c.Ok)
		var okObj map[string]any
		_ = json.Unmarshal(raw, &okObj)
		switch {
		case c.Fn == "Echo" && len(c.Args) == 1 && c.Err == "" && okObj["alias_name"] == "ada" && okObj["Age"] == float64(36):
			seen["Echo-value"] = true
		case c.Fn == "Birthday" && c.Err == "" && okObj["Age"] == float64(31) && okObj["Score"] == float64(15):
			seen["Birthday-value"] = true
		case c.Fn == "Rename" && c.Err == "" && okObj["Name"] == "ada-Ada":
			seen["Rename-value"] = true
		case c.Fn == "Rename" && c.Err == "empty":
			seen["Rename-error"] = true
		case c.Fn == "Adjust" && c.Err == "" && okObj["Score"] == float64(50):
			seen["Adjust-value"] = true
		case c.Fn == "Current" && c.Err == "" && okObj["Name"] == "Ada" && okObj["alias_name"] == "ada":
			seen["Current-value"] = true
		}
	}
	for _, want := range []string{"Echo-value", "Birthday-value", "Rename-value", "Rename-error", "Adjust-value", "Current-value"} {
		if !seen[want] {
			t.Errorf("recorded cases lack %s; cases=%+v", want, list)
		}
	}

	synthResult, err := synth.Generate(synth.Options{CrateDir: crate})
	if err != nil {
		t.Fatalf("synth: %v", err)
	}
	if len(synthResult.Generated) != 5 {
		t.Fatalf("synth generated %v, skipped %+v", synthResult.Generated, synthResult.Skipped)
	}
	synthSource, err := os.ReadFile(filepath.Join(crate, "port.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"type Profile struct {",
		"Alias  string `json:\"alias_name\"`",
		`return Profile{Name: "ada-Ada", Age: 36, Active: true, Score: 42, Level: 7, Alias: "ada-"}, nil`,
		`return Profile{Name: "Ada", Age: 36, Active: true, Score: 42, Level: 7, Alias: "ada"}, nil`,
	} {
		if !strings.Contains(string(synthSource), want) {
			t.Errorf("synth did not emit %q:\n%s", want, synthSource)
		}
	}

	var exports []string
	for _, e := range unit.Exports {
		exports = append(exports, e.Name)
	}
	if _, err := bridge.Run(bridge.Options{CrateDir: crate, Crate: cratePath, Unit: unit.ID, Exports: exports}); err != nil {
		t.Fatalf("bridge: %v", err)
	}
	goBuildTest(t, crate, "build", "-o", filepath.Join(crate, "portctl"), "./cmd/portctl")
	if err := os.MkdirAll(filepath.Join(crate, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	goBuildTest(t, crate, "build", "-o", filepath.Join(crate, "work", "godriver"), "./cmd/godriver")

	out, err := diff.Run(diff.Options{CrateDir: crate})
	if err != nil {
		t.Fatalf("gate driver: %v", err)
	}
	blocked := map[string]string{}
	for _, e := range unit.Exports {
		blocked[e.Name] = ""
	}
	checks := diff.Check(out, nil, blocked)
	if !out.Passed() || !checks.Passed(out.Matched, out.Cases) {
		t.Fatalf("gate: matched %d/%d, missing=%v mismatches=%+v checks=%+v failed=%v",
			out.Matched, out.Cases, out.Missing, out.Mismatch, checks, checks.Failed(out.Matched, out.Cases))
	}
}

// Struct samples become package-qualified composite literals, and --inputs reads JSON field names.
// Missing fields take their Go zero value; an unknown key is refused instead of silently dropped.
func TestGoStructLiteralsAndInputs(t *testing.T) {
	st := gotypes.Struct{Name: "Profile", Fields: []gotypes.Field{
		{Name: "Name", JSONName: "Name", Type: "string"},
		{Name: "Age", JSONName: "Age", Type: "int"},
		{Name: "Score", JSONName: "Score", Type: "int64"},
		{Name: "Level", JSONName: "Level", Type: "uint8"},
		{Name: "Active", JSONName: "Active", Type: "bool"},
		{Name: "Alias", JSONName: "alias_name", Type: "string"},
	}}
	structs := gotypes.Set{Structs: map[string]gotypes.Struct{"Profile": st}, Issues: map[string]string{}}
	samples := goValuesFor("Profile", structs)
	if len(samples) != 5 {
		t.Fatalf("struct samples = %d, want 5", len(samples))
	}
	for _, sample := range samples {
		lit, ok := goLiteralWithStructs(sample, "Profile", structs)
		if !ok || !strings.HasPrefix(lit, "unit.Profile{Name: ") || !strings.Contains(lit, "Alias: ") {
			t.Errorf("struct sample literal = %q, %v", lit, ok)
		}
	}
	in := map[string]any{"Name": "Ada", "alias_name": "ada"}
	lit, ok := goInputLiteralWithStructs(in, "Profile", structs)
	want := `unit.Profile{Name: "Ada", Age: int(0), Score: int64(0), Level: uint8(0), Active: false, Alias: "ada"}`
	if !ok || lit != want {
		t.Errorf("struct input literal = %q, %v; want %q", lit, ok, want)
	}
	bad := map[string]any{"Name": "Ada", "unknown": true}
	if lit, ok := goInputLiteralWithStructs(bad, "Profile", structs); ok {
		t.Errorf("unknown struct field was accepted: %q", lit)
	}
}

// Collection fields use the existing typed slice/map writers. Missing fields become nil, and a
// byte slice accepts the base64 shape encoding/json uses inside a struct object.
func TestGoCollectionStructLiteralsAndInputs(t *testing.T) {
	st := gotypes.Struct{Name: "Profile", Fields: []gotypes.Field{
		{Name: "Values", JSONName: "Values", Type: "[]int"},
		{Name: "Words", JSONName: "Words", Type: "[]string"},
		{Name: "Counts", JSONName: "counts", Type: "map[string]int"},
		{Name: "Raw", JSONName: "Raw", Type: "[]byte"},
	}}
	structs := gotypes.Set{Structs: map[string]gotypes.Struct{"Profile": st}, Issues: map[string]string{}}
	samples := goValuesFor("Profile", structs)
	if len(samples) != 5 {
		t.Fatalf("struct samples = %d, want 5", len(samples))
	}
	for _, sample := range samples {
		lit, ok := goLiteralWithStructs(sample, "Profile", structs)
		if !ok || !strings.HasPrefix(lit, "unit.Profile{Values: []int{") {
			t.Errorf("struct sample literal = %q, %v", lit, ok)
		}
	}
	in := map[string]any{
		"Values": []any{float64(1), float64(2)},
		"counts": map[string]any{"a": float64(1)},
		"Raw":    "AQI=",
	}
	lit, ok := goInputLiteralWithStructs(in, "Profile", structs)
	want := `unit.Profile{Values: []int{1, 2}, Words: nil, Counts: map[string]int{"a": int(1)}, Raw: []byte{1, 2}}`
	if !ok || lit != want {
		t.Errorf("struct input literal = %q, %v; want %q", lit, ok, want)
	}
	bad := map[string]any{"Raw": "not base64!"}
	if lit, ok := goInputLiteralWithStructs(bad, "Profile", structs); ok {
		t.Errorf("invalid base64 field was accepted: %q", lit)
	}
}

// Direct two-layer collection parameters and results reuse the field literal writers. Generated
// samples carry concrete nested Go types, and --inputs JSON keeps typed nils at null collection
// positions instead of collapsing to map[string]any.
func TestGoNestedCollectionLiteralsAndInputs(t *testing.T) {
	for _, typ := range []string{"[][]int", "map[string][]string", "[]map[string]bool", "map[string]map[string]int64"} {
		samples := goValuesFor(typ, gotypes.Set{})
		if len(samples) == 0 {
			t.Errorf("goValuesFor(%q) returned no generated samples", typ)
			continue
		}
		for _, sample := range samples {
			lit, ok := goLiteral(sample, typ)
			if !ok || !strings.HasPrefix(lit, typ+"{") {
				t.Errorf("goLiteral(%#v, %q) = %q, %v; want a concrete %s literal", sample, typ, lit, ok, typ)
			}
		}
	}
	inputs := []struct {
		typ  string
		in   any
		want string
	}{
		{"[][]int", []any{[]any{float64(1), float64(2)}, []any{}, nil}, `[][]int{[]int{1, 2}, []int{}, []int(nil)}`},
		{"map[string][]string", map[string]any{"a": []any{"x", "y"}, "none": nil}, `map[string][]string{"a": []string{"x", "y"}, "none": []string(nil)}`},
		{"[]map[string]bool", []any{map[string]any{"ok": true}, nil}, `[]map[string]bool{map[string]bool{"ok": true}, map[string]bool(nil)}`},
		{"map[string]map[string]int64", map[string]any{"a": map[string]any{"n": float64(3)}, "b": nil}, `map[string]map[string]int64{"a": map[string]int64{"n": int64(3)}, "b": map[string]int64(nil)}`},
	}
	for _, c := range inputs {
		lit, ok := goInputLiteral(c.in, c.typ)
		if !ok || lit != c.want {
			t.Errorf("goInputLiteral(%#v, %q) = %q, %v; want %q, true", c.in, c.typ, lit, ok, c.want)
		}
	}
	for _, typ := range []string{"[][]int", "map[string][]string", "[]map[string]bool", "map[string]map[string]int64"} {
		if lit, ok := goInputLiteral(nil, typ); !ok || lit != typ+"(nil)" {
			t.Errorf("goInputLiteral(nil, %q) = %q, %v; want %s(nil), true", typ, lit, ok, typ)
		}
	}
}

// Two-layer fields keep concrete nested types in generated samples and --inputs literals. Null
// inner and outer collections become typed nil values, as encoding/json decodes them.
func TestGoNestedCollectionStructLiteralsAndInputs(t *testing.T) {
	st := gotypes.Struct{Name: "Profile", Fields: []gotypes.Field{
		{Name: "Matrix", JSONName: "Matrix", Type: "[][]int"},
		{Name: "Groups", JSONName: "groups", Type: "map[string][]string"},
		{Name: "Rows", JSONName: "Rows", Type: "[]map[string]bool"},
		{Name: "Lookup", JSONName: "Lookup", Type: "map[string]map[string]int64"},
		{Name: "Raw", JSONName: "Raw", Type: "[]byte"},
	}}
	structs := gotypes.Set{Structs: map[string]gotypes.Struct{"Profile": st}, Issues: map[string]string{}}
	samples := goValuesFor("Profile", structs)
	if len(samples) != 5 {
		t.Fatalf("struct samples = %d, want 5", len(samples))
	}
	for _, sample := range samples {
		lit, ok := goLiteralWithStructs(sample, "Profile", structs)
		if !ok || !strings.HasPrefix(lit, "unit.Profile{Matrix: [][]int{") ||
			!strings.Contains(lit, "Groups: map[string][]string{") ||
			!strings.Contains(lit, "Rows: []map[string]bool{") ||
			!strings.Contains(lit, "Lookup: map[string]map[string]int64{") {
			t.Errorf("nested struct sample literal = %q, %v", lit, ok)
		}
	}
	in := map[string]any{
		"Matrix": []any{[]any{float64(1), float64(2)}, []any{}, nil},
		"groups": map[string]any{"a": []any{"x", "y"}, "none": nil},
		"Rows":   []any{map[string]any{"ok": true}},
		"Lookup": map[string]any{"a": map[string]any{"n": float64(3)}},
		"Raw":    "AQI=",
	}
	lit, ok := goInputLiteralWithStructs(in, "Profile", structs)
	want := `unit.Profile{Matrix: [][]int{[]int{1, 2}, []int{}, []int(nil)}, Groups: map[string][]string{"a": []string{"x", "y"}, "none": []string(nil)}, Rows: []map[string]bool{map[string]bool{"ok": true}}, Lookup: map[string]map[string]int64{"a": map[string]int64{"n": int64(3)}}, Raw: []byte{1, 2}}`
	if !ok || lit != want {
		t.Errorf("nested struct input literal = %q, %v; want %q", lit, ok, want)
	}
	missing := map[string]any{"groups": map[string]any{}}
	lit, ok = goInputLiteralWithStructs(missing, "Profile", structs)
	want = `unit.Profile{Matrix: nil, Groups: map[string][]string{}, Rows: nil, Lookup: nil, Raw: nil}`
	if !ok || lit != want {
		t.Errorf("nested struct missing-field literal = %q, %v; want %q", lit, ok, want)
	}
}

// Slice and map struct fields cross analyze -> scaffold -> record -> synth -> bridge -> build ->
// gate. Missing or null collection fields stay nil, generated sample fields include concrete
// slices/maps, and byte slices keep the base64 shape encoding/json writes inside a struct object.
func TestGoCollectionFieldsAnalyzeScaffoldRecordSynthBuildGate(t *testing.T) {
	requireGo(t)
	root := t.TempDir()
	writeGoFile(t, filepath.Join(root, "go.mod"), "module example.com/gocollectionstructs\n\ngo 1.24\n")
	writeGoFile(t, filepath.Join(root, "people", "people.go"), `package people

import "errors"

type Profile struct {
	Name    string
	Tags    []string `+"`json:\"tags\"`"+`
	Counts  []int
	Raw     []byte
	Octets  []uint8
	Flags   map[string]bool
	Levels  map[string]uint8
}

func Echo(p Profile) Profile { return p }

func Current() Profile {
	return Profile{
		Name: "Ada", Tags: []string{"a", "b"}, Counts: []int{1, 2}, Raw: []byte{0, 255},
		Octets: []uint8{3, 4}, Flags: map[string]bool{"ok": true}, Levels: map[string]uint8{"low": 1},
	}
}

func Maybe(n int) Profile {
	if n < 0 {
		return Profile{Name: "empty"}
	}
	return Profile{
		Name: "filled", Tags: []string{"x"}, Counts: []int{n}, Raw: []byte{byte(n)},
		Octets: []uint8{uint8(n + 1)}, Flags: map[string]bool{"yes": n > 0}, Levels: map[string]uint8{"level": uint8(n)},
	}
}

func Normalize(p Profile) Profile {
	p.Counts = append(p.Counts, len(p.Tags))
	if p.Flags == nil {
		p.Flags = map[string]bool{}
	}
	p.Flags["seen"] = true
	return p
}

func Fail(p Profile) (Profile, error) {
	if len(p.Tags) == 0 {
		return Profile{}, errors.New("empty")
	}
	return p, nil
}
`)
	unit := findGoUnit(t, root, "people")
	if unit.Bridgeable != 5 {
		t.Fatalf("collection-field struct fixture bridgeable = %d, want 5: %+v", unit.Bridgeable, unit.Exports)
	}
	for _, e := range unit.Exports {
		if e.Blocked != "" {
			t.Fatalf("collection-field struct function %s is blocked: %s", e.Name, e.Blocked)
		}
	}

	crate := filepath.Join(root, "go-ports", "people-go")
	cratePath := "example.com/gocollectionstructs/go-ports/people-go"
	if _, err := scaffold.Run(scaffold.Options{CrateDir: crate, Unit: unit, Crate: cratePath}); err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	portSource, err := os.ReadFile(filepath.Join(crate, "port.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"type Profile struct {",
		"Tags   []string `json:\"tags\"`",
		"Counts []int",
		"Raw    []byte",
		"Octets []uint8",
		"Flags  map[string]bool",
		"Levels map[string]uint8",
		"func Echo(p Profile) Profile {",
		"func Maybe(n int) Profile {",
		"typed, ok := v.(Profile)",
	} {
		if !strings.Contains(string(portSource), want) {
			t.Errorf("scaffold port.go is missing %q:\n%s", want, portSource)
		}
	}
	manifest, err := os.ReadFile(filepath.Join(crate, "golang-anything.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`{"name":"Tags","json":"tags","type":"[]string"}`,
		`{"name":"Counts","json":"Counts","type":"[]int"}`,
		`{"name":"Raw","json":"Raw","type":"[]byte"}`,
		`{"name":"Flags","json":"Flags","type":"map[string]bool"}`,
	} {
		if !strings.Contains(string(manifest), want) {
			t.Errorf("manifest is missing %q:\n%s", want, manifest)
		}
	}
	goBuildTest(t, crate, "build", ".")
	writeGoFile(t, filepath.Join(crate, "typed_collection_struct_compile_test.go"), `package port

import "testing"

func TestTypedCollectionStructSignaturesCompile(t *testing.T) {
	var _ func(Profile) Profile = Echo
	var _ func() Profile = Current
	var _ func(int) Profile = Maybe
	var _ func(Profile) Profile = Normalize
	var _ func(Profile) (Profile, error) = Fail
}
`)
	goBuildTest(t, crate, "test", ".")

	inputs := filepath.Join(root, "inputs.jsonl")
	writeGoFile(t, inputs, strings.Join([]string{
		`{"fn":"Echo","args":[{"Name":"Ada","tags":["a","b"],"Counts":[1,2],"Raw":"AP8=","Octets":"AwQ=","Flags":{"ok":true},"Levels":{"low":1}}]}`,
		`{"fn":"Echo","args":[{"Name":"Min"}]}`,
		`{"fn":"Maybe","args":[-1]}`,
		`{"fn":"Maybe","args":[2]}`,
		`{"fn":"Normalize","args":[{"Name":"Lin","tags":[],"Counts":[5],"Raw":"","Octets":[],"Flags":null,"Levels":{}}]}`,
		`{"fn":"Fail","args":[{"Name":"NoTags"}]}`,
		`{"fn":"Fail","args":[{"Name":"Tagged","tags":["x"]}]}`,
	}, "\n")+"\n")
	summary, err := Run(Options{CrateDir: crate, Unit: unit, Inputs: inputs})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if summary.Functions != 5 || summary.Cases == 0 {
		t.Fatalf("record summary = %+v", summary)
	}
	list, err := cases.Read(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range list {
		raw, _ := json.Marshal(c.Ok)
		var okObj map[string]any
		_ = json.Unmarshal(raw, &okObj)
		rawField, rawOK := okObj["Raw"].(string)
		switch {
		case c.Fn == "Echo" && c.Err == "" && c.Ok != nil && okObj["Name"] == "Ada" && rawOK && rawField == "AP8=":
			seen["Echo-base64-value"] = true
		case c.Fn == "Echo" && c.Err == "" && c.Ok != nil && okObj["Name"] == "Min" && okObj["tags"] == nil && okObj["Raw"] == nil:
			seen["Echo-nil-value"] = true
		case c.Fn == "Current" && c.Err == "" && okObj["Name"] == "Ada":
			if tags, ok := okObj["tags"].([]any); ok && len(tags) == 2 && rawOK && rawField == "AP8=" {
				seen["Current-value"] = true
			}
		case c.Fn == "Maybe" && c.Err == "" && okObj["Name"] == "empty" && okObj["Flags"] == nil:
			seen["Maybe-nil-value"] = true
		case c.Fn == "Fail" && c.Err == "empty":
			seen["Fail-error"] = true
		}
	}
	for _, want := range []string{"Echo-base64-value", "Echo-nil-value", "Current-value", "Maybe-nil-value", "Fail-error"} {
		if !seen[want] {
			t.Errorf("recorded cases lack %s; cases=%+v", want, list)
		}
	}

	synthResult, err := synth.Generate(synth.Options{CrateDir: crate})
	if err != nil {
		t.Fatalf("synth: %v", err)
	}
	if len(synthResult.Generated) != 5 {
		t.Fatalf("synth generated %v, skipped %+v", synthResult.Generated, synthResult.Skipped)
	}
	synthSource, err := os.ReadFile(filepath.Join(crate, "port.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"type Profile struct {",
		`return Profile{Name: "Ada", Tags: []string{"a", "b"}, Counts: []int{1, 2}, Raw: []byte{0, 255}, Octets: []uint8{3, 4}, Flags: map[string]bool{"ok": true}, Levels: map[string]uint8{"low": 1}}, nil`,
		`return Profile{Name: "empty", Tags: []string(nil), Counts: []int(nil), Raw: []byte(nil), Octets: []uint8(nil), Flags: map[string]bool(nil), Levels: map[string]uint8(nil)}, nil`,
	} {
		if !strings.Contains(string(synthSource), want) {
			t.Errorf("synth did not emit %q:\n%s", want, synthSource)
		}
	}

	var exports []string
	for _, e := range unit.Exports {
		exports = append(exports, e.Name)
	}
	if _, err := bridge.Run(bridge.Options{CrateDir: crate, Crate: cratePath, Unit: unit.ID, Exports: exports}); err != nil {
		t.Fatalf("bridge: %v", err)
	}
	goBuildTest(t, crate, "build", "-o", filepath.Join(crate, "portctl"), "./cmd/portctl")
	if err := os.MkdirAll(filepath.Join(crate, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	goBuildTest(t, crate, "build", "-o", filepath.Join(crate, "work", "godriver"), "./cmd/godriver")

	out, err := diff.Run(diff.Options{CrateDir: crate})
	if err != nil {
		t.Fatalf("gate driver: %v", err)
	}
	blocked := map[string]string{}
	for _, e := range unit.Exports {
		blocked[e.Name] = ""
	}
	checks := diff.Check(out, nil, blocked)
	if !out.Passed() || !checks.Passed(out.Matched, out.Cases) {
		t.Fatalf("gate: matched %d/%d, missing=%v mismatches=%+v checks=%+v failed=%v",
			out.Matched, out.Cases, out.Missing, out.Mismatch, checks, checks.Failed(out.Matched, out.Cases))
	}
}

// Nested scalar collection fields cross analyze -> scaffold -> record -> synth -> bridge -> build
// -> gate. The fixture mixes slices of slices, maps of slices, slices of maps and maps of maps,
// including null inner collections, so the generated literals and the JSON bridge are both tested.
func TestGoNestedCollectionFieldsAnalyzeScaffoldRecordSynthBuildGate(t *testing.T) {
	requireGo(t)
	root := t.TempDir()
	writeGoFile(t, filepath.Join(root, "go.mod"), "module example.com/gonestedstructs\n\ngo 1.24\n")
	writeGoFile(t, filepath.Join(root, "reports", "reports.go"), `package reports

import "errors"

type Report struct {
	Title   string `+"`json:\"title\"`"+`
	Matrix  [][]int
	Groups  map[string][]string
	Rows    []map[string]bool
	Lookup  map[string]map[string]int64
}

func Echo(r Report) Report { return r }

func Current() Report {
	return Report{
		Title:  "Ada",
		Matrix: [][]int{{1, 2}, {3}},
		Groups: map[string][]string{"a": {"x", "y"}},
		Rows:   []map[string]bool{{"ok": true}},
		Lookup: map[string]map[string]int64{"a": {"n": 4}},
	}
}

func Maybe(n int) Report {
	if n < 0 {
		return Report{Title: "empty"}
	}
	return Report{
		Title:  "filled",
		Matrix: [][]int{nil, {n}},
		Groups: map[string][]string{"none": nil, "n": {"v"}},
		Rows:   []map[string]bool{nil, {"yes": n > 0}},
		Lookup: map[string]map[string]int64{"a": nil, "b": {"n": int64(n)}},
	}
}

func Normalize(r Report) Report {
	if r.Matrix == nil {
		r.Matrix = [][]int{}
	}
	r.Matrix = append(r.Matrix, []int{len(r.Title)})
	if r.Groups == nil {
		r.Groups = map[string][]string{}
	}
	r.Groups["seen"] = append(r.Groups["seen"], r.Title)
	return r
}

func Fail(r Report) (Report, error) {
	if len(r.Matrix) == 0 {
		return Report{}, errors.New("empty")
	}
	return r, nil
}
`)
	unit := findGoUnit(t, root, "reports")
	if unit.Bridgeable != 5 {
		t.Fatalf("nested-field struct fixture bridgeable = %d, want 5: %+v", unit.Bridgeable, unit.Exports)
	}
	for _, e := range unit.Exports {
		if e.Blocked != "" {
			t.Fatalf("nested-field struct function %s is blocked: %s", e.Name, e.Blocked)
		}
	}

	crate := filepath.Join(root, "go-ports", "reports-go")
	cratePath := "example.com/gonestedstructs/go-ports/reports-go"
	if _, err := scaffold.Run(scaffold.Options{CrateDir: crate, Unit: unit, Crate: cratePath}); err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	portSource, err := os.ReadFile(filepath.Join(crate, "port.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"type Report struct {",
		"Title  string `json:\"title\"`",
		"Matrix [][]int",
		"Groups map[string][]string",
		"Rows   []map[string]bool",
		"Lookup map[string]map[string]int64",
		"func Echo(r Report) Report {",
		"func Maybe(n int) Report {",
		"typed, ok := v.(Report)",
	} {
		if !strings.Contains(string(portSource), want) {
			t.Errorf("scaffold port.go is missing %q:\n%s", want, portSource)
		}
	}
	manifest, err := os.ReadFile(filepath.Join(crate, "golang-anything.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`{"name":"Matrix","json":"Matrix","type":"[][]int"}`,
		`{"name":"Groups","json":"Groups","type":"map[string][]string"}`,
		`{"name":"Rows","json":"Rows","type":"[]map[string]bool"}`,
		`{"name":"Lookup","json":"Lookup","type":"map[string]map[string]int64"}`,
	} {
		if !strings.Contains(string(manifest), want) {
			t.Errorf("manifest is missing %q:\n%s", want, manifest)
		}
	}
	goBuildTest(t, crate, "build", ".")
	writeGoFile(t, filepath.Join(crate, "typed_nested_struct_compile_test.go"), `package port

import "testing"

func TestTypedNestedStructSignaturesCompile(t *testing.T) {
	var _ func(Report) Report = Echo
	var _ func() Report = Current
	var _ func(int) Report = Maybe
	var _ func(Report) Report = Normalize
	var _ func(Report) (Report, error) = Fail
}
`)
	goBuildTest(t, crate, "test", ".")

	inputs := filepath.Join(root, "inputs.jsonl")
	writeGoFile(t, inputs, strings.Join([]string{
		`{"fn":"Echo","args":[{"title":"Ada","Matrix":[[1,2],[],null],"Groups":{"a":["x","y"],"none":null},"Rows":[{"ok":true}],"Lookup":{"a":{"n":4}}}]}`,
		`{"fn":"Echo","args":[{"title":"Min"}]}`,
		`{"fn":"Maybe","args":[-1]}`,
		`{"fn":"Maybe","args":[2]}`,
		`{"fn":"Normalize","args":[{"title":"Lin","Matrix":null,"Groups":null,"Rows":null,"Lookup":null}]}`,
		`{"fn":"Fail","args":[{"title":"NoMatrix","Matrix":[]}]}`,
		`{"fn":"Fail","args":[{"title":"HasMatrix","Matrix":[[1]]}]}`,
	}, "\n")+"\n")
	summary, err := Run(Options{CrateDir: crate, Unit: unit, Inputs: inputs})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if summary.Functions != 5 || summary.Cases == 0 {
		t.Fatalf("record summary = %+v", summary)
	}
	list, err := cases.Read(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range list {
		raw, _ := json.Marshal(c.Ok)
		var okObj map[string]any
		_ = json.Unmarshal(raw, &okObj)
		matrix, _ := okObj["Matrix"].([]any)
		groups, _ := okObj["Groups"].(map[string]any)
		switch {
		case c.Fn == "Echo" && c.Err == "" && okObj["title"] == "Ada" &&
			len(matrix) == 3 && matrix[2] == nil && groups["none"] == nil:
			seen["Echo-nested-null-value"] = true
		case c.Fn == "Echo" && c.Err == "" && okObj["title"] == "Min" && okObj["Matrix"] == nil && okObj["Groups"] == nil:
			seen["Echo-missing-fields-nil"] = true
		case c.Fn == "Maybe" && c.Err == "" && okObj["title"] == "empty" && len(matrix) == 0:
			seen["Maybe-empty-value"] = true
		case c.Fn == "Maybe" && c.Err == "" && okObj["title"] == "filled" && len(matrix) == 2 && matrix[0] == nil:
			seen["Maybe-nested-null-value"] = true
		case c.Fn == "Normalize" && c.Err == "" && okObj["title"] == "Lin" && len(matrix) == 1:
			seen["Normalize-created-value"] = true
		case c.Fn == "Fail" && c.Err == "empty":
			seen["Fail-error"] = true
		}
	}
	for _, want := range []string{"Echo-nested-null-value", "Echo-missing-fields-nil", "Maybe-empty-value", "Maybe-nested-null-value", "Normalize-created-value", "Fail-error"} {
		if !seen[want] {
			t.Errorf("recorded cases lack %s; cases=%+v", want, list)
		}
	}

	synthResult, err := synth.Generate(synth.Options{CrateDir: crate})
	if err != nil {
		t.Fatalf("synth: %v", err)
	}
	if len(synthResult.Generated) != 5 {
		t.Fatalf("synth generated %v, skipped %+v", synthResult.Generated, synthResult.Skipped)
	}
	synthSource, err := os.ReadFile(filepath.Join(crate, "port.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"type Report struct {",
		`return Report{Title: "Ada", Matrix: [][]int{[]int{1, 2}, []int{3}}, Groups: map[string][]string{"a": []string{"x", "y"}}, Rows: []map[string]bool{map[string]bool{"ok": true}}, Lookup: map[string]map[string]int64{"a": map[string]int64{"n": 4}}}, nil`,
		`return Report{Title: "empty", Matrix: [][]int(nil), Groups: map[string][]string(nil), Rows: []map[string]bool(nil), Lookup: map[string]map[string]int64(nil)}, nil`,
		`return Report{Title: "filled", Matrix: [][]int{[]int(nil), []int{2}}, Groups: map[string][]string{"n": []string{"v"}, "none": []string(nil)}, Rows: []map[string]bool{map[string]bool(nil), map[string]bool{"yes": true}}, Lookup: map[string]map[string]int64{"a": map[string]int64(nil), "b": map[string]int64{"n": 2}}}, nil`,
	} {
		if !strings.Contains(string(synthSource), want) {
			t.Errorf("synth did not emit %q:\n%s", want, synthSource)
		}
	}

	var exports []string
	for _, e := range unit.Exports {
		exports = append(exports, e.Name)
	}
	if _, err := bridge.Run(bridge.Options{CrateDir: crate, Crate: cratePath, Unit: unit.ID, Exports: exports}); err != nil {
		t.Fatalf("bridge: %v", err)
	}
	goBuildTest(t, crate, "build", "-o", filepath.Join(crate, "portctl"), "./cmd/portctl")
	if err := os.MkdirAll(filepath.Join(crate, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	goBuildTest(t, crate, "build", "-o", filepath.Join(crate, "work", "godriver"), "./cmd/godriver")

	out, err := diff.Run(diff.Options{CrateDir: crate})
	if err != nil {
		t.Fatalf("gate driver: %v", err)
	}
	blocked := map[string]string{}
	for _, e := range unit.Exports {
		blocked[e.Name] = ""
	}
	checks := diff.Check(out, nil, blocked)
	if !out.Passed() || !checks.Passed(out.Matched, out.Cases) {
		t.Fatalf("gate: matched %d/%d, missing=%v mismatches=%+v checks=%+v failed=%v",
			out.Matched, out.Cases, out.Missing, out.Mismatch, checks, checks.Failed(out.Matched, out.Cases))
	}
}

// One generated Go case that loops is stopped at the per-case limit, left out, and the remaining
// cases are recorded in a fresh driver after replaying the earlier ones. The lines written before
// the stopped input survive, and the whole-run clock does not outlive the stopped case.
func TestGoRecordRetriesAfterALoopingCase(t *testing.T) {
	requireGo(t)
	root := t.TempDir()
	writeGoFile(t, filepath.Join(root, "go.mod"), "module example.com/goloop\n\ngo 1.21\n")
	writeGoFile(t, filepath.Join(root, "calc", "calc.go"), `package calc

func Spin(n int) int {
	if n == 1<<20 {
		for {
		}
	}
	return n + 1
}
`)
	unit := findGoUnit(t, root, "calc")
	crate := filepath.Join(root, "port-go")
	if _, err := scaffold.Run(scaffold.Options{CrateDir: crate, Unit: unit, Crate: "example.com/goloop/port-go"}); err != nil {
		t.Fatalf("scaffold: %v", err)
	}
	t.Setenv("GOLANG_ANYTHING_CASE_TIMEOUT", "0.3")
	t.Setenv("RUST_ANYTHING_CASE_TIMEOUT", "")
	start := time.Now()
	sum, err := Run(Options{CrateDir: crate, Unit: unit, AllowDropped: 1})
	if err != nil {
		t.Fatalf("record did not retry after the looping case: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 60*time.Second {
		t.Fatalf("record waited %s for the stopped case", elapsed)
	}
	if sum.TimedOut != 1 {
		t.Fatalf("timed-out inputs = %d, want 1", sum.TimedOut)
	}
	list, err := cases.Read(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatalf("reading the recording: %v", err)
	}
	var early, late, loop bool
	for _, c := range list {
		n, ok := c.Args[0].(float64)
		if !ok {
			continue
		}
		switch {
		case n == 0:
			early = true
		case n == 1<<20:
			loop = true
		case n == -(1<<20) || n == float64(int64(1)<<62):
			late = true
		}
	}
	if loop {
		t.Fatalf("the looping input was recorded: %+v", list)
	}
	if !early || !late {
		t.Fatalf("expected lines before and after the looping input: early=%v late=%v cases=%+v", early, late, list)
	}
	timedOut, readErr := os.ReadFile(filepath.Join(crate, "work", "timed-out.json"))
	if readErr != nil {
		t.Fatalf("reading timed-out.json: %v", readErr)
	}
	if !strings.Contains(string(timedOut), `"index":7`) {
		t.Fatalf("timed-out.json does not name the stopped input: %s", timedOut)
	}
	progress, readErr := os.ReadFile(filepath.Join(crate, "work", "record-progress"))
	if readErr != nil {
		t.Fatalf("reading record progress: %v", readErr)
	}
	if !strings.Contains(string(progress), "8 Spin\n") {
		t.Fatalf("the final driver did not report the case after the stopped one: %q", progress)
	}
	if !strings.Contains(string(progress), "end\n") {
		t.Fatalf("the final driver did not report end: %q", progress)
	}
}

// A local replace must carry the major version named by the module path, including gopkg.in's
// .vN form; otherwise Go rejects the generated driver before it can import the unit.
func TestGoDriverLocalReplaceUsesModuleMajorVersion(t *testing.T) {
	root := t.TempDir()
	writeGoFile(t, filepath.Join(root, "go.mod"), "\ufeffmodule \"gopkg.in/yaml.\\x76\\x33\" // local module\n\ngo\t1.24\n")
	writeGoFile(t, filepath.Join(root, "pkg", "p.go"), "package pkg\n\nfunc Value() int { return 1 }\n")
	work := filepath.Join(root, "work")
	sigs, err := goSignatures(root, []string{"pkg/p.go"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = prepareGoRecorder(work, Options{
		CrateDir: root,
		Unit:     analyze.Unit{Files: []string{"pkg/p.go"}},
	}, filepath.Join(root, "pkg"), root, map[string]planEntry{"Value": {Path: "pkg.Value"}}, sigs, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(work, "go-recorder", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{
		"require gopkg.in/yaml.v3 v3.0.0",
		"replace gopkg.in/yaml.v3 => ",
		"go 1.24",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("generated go.mod does not contain %q:\n%s", want, text)
		}
	}
}

func TestGoDriverModuleVersionNegativeControls(t *testing.T) {
	for module, want := range map[string]string{
		"example.com/v2ray":       "v0.0.0",
		"gopkg.in/yaml.v3-beta":   "v0.0.0",
		"example.com/m/v2/extra":  "v0.0.0",
		"gopkg.in/check.v1-extra": "v0.0.0",
	} {
		if got := goModuleVersion(module); got != want {
			t.Errorf("goModuleVersion(%q) = %q, want %q", module, got, want)
		}
	}
	path, version := parseGoMod([]byte("module \"bad\\xZZ\"\ngo 1.24\n"))
	if path != "" || version != "1.24" {
		t.Errorf("invalid quoted module = %q with go %q; want no module and go 1.24", path, version)
	}
}

// A nearest go.mod with no usable module directive is refused, as upstream module_of does. It
// must not silently climb to a one-directive parent module and generate a different driver import.
func TestGoDriverRefusesMalformedNearestGoMod(t *testing.T) {
	root := t.TempDir()
	writeGoFile(t, filepath.Join(root, "go.mod"), "module example.com/parent\n\ngo 1.24\n")
	writeGoFile(t, filepath.Join(root, "nested", "go.mod"), "go 1.24\n")
	writeGoFile(t, filepath.Join(root, "nested", "pkg", "p.go"), "package pkg\n\nfunc Value() int { return 1 }\n")
	sigs, err := goSignatures(root, []string{"nested/pkg/p.go"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = prepareGoRecorder(filepath.Join(root, "work"), Options{
		CrateDir: root,
		Unit:     analyze.Unit{Files: []string{"nested/pkg/p.go"}},
	}, filepath.Join(root, "nested", "pkg"), root, map[string]planEntry{"Value": {Path: "pkg.Value"}}, sigs, nil)
	if err == nil || !strings.Contains(err.Error(), "no `module` line in "+filepath.Join(root, "nested", "go.mod")) {
		t.Fatalf("prepareGoRecorder error = %v, want the malformed nearest go.mod", err)
	}
}
