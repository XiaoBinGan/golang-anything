package scaffold

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/gotypes"
	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

// The typed entry point has to come back as `(T, error)`: `internal/wasmbridge` records how many results a
// typed function returns and emits `v, err := Count(...)` for two, `return Count(...)` for one. A one-value stub
// compiled next to a hand-written two-value port and then broke `wasm_support.go` with "too many return values".
func TestTypedStubReturnsAValueAndAnError(t *testing.T) {
	dir := t.TempDir()
	unit := analyze.Unit{
		ID: "src/text.ts",
		Exports: []analyze.Export{{
			Name:    "count",
			Line:    3,
			Params:  []ts.Param{{Name: "text", Type: "string"}},
			Returns: "number",
		}},
	}
	if _, err := Run(Options{CrateDir: filepath.Join(dir, "p-go"), Unit: unit, Crate: "example.com/x/p-go"}); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(filepath.Join(dir, "p-go", "port.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "func Count(text string) (float64, error)") {
		t.Errorf("the typed entry point is not the (T, error) shape:\n%s", src)
	}
	// It delegates, so every driver that prefers the typed path keeps working before the body is written.
	if !strings.Contains(string(src), "count([]any{text})") {
		t.Errorf("the stub does not delegate to the generic wrapper:\n%s", src)
	}
}

// A C# method is already exported (`Twice`), so a wrapper next to it would be the same identifier.
func TestTypedStubSkipsAnAlreadyExportedName(t *testing.T) {
	got := typedStub(analyze.Export{Name: "Twice", Params: []ts.Param{{Name: "n", Type: "int"}}, Returns: "int"}, []string{"M.kt"}, goName("Twice"))
	if got != "" {
		t.Errorf("typedStub(%q) = %q, want empty", "Twice", got)
	}
}

// A JVM `int` is 32 bits and wraps: `int(-2147483648) * 2` is 0 in Java and -4294967296 on a Go `int`. A promoted Java
// method measured exactly that — the gate answered "expected 0, got -4294967296" — so Java and Kotlin map to the fixed
// widths.
func TestJavaTypesMapToTheirWidth(t *testing.T) {
	unit := analyze.Unit{
		ID:    "MathsPromoted.java",
		Files: []string{"MathsPromoted.java"},
		Exports: []analyze.Export{{
			Name:    "doubled",
			Line:    3,
			Params:  []ts.Param{{Name: "n", Type: "int"}},
			Returns: "int",
		}},
	}
	got := typedStub(unit.Exports[0], unit.Files, goName(unit.Exports[0].Name))
	if !strings.Contains(got, "func Doubled(n int32) (int32, error)") {
		t.Errorf("a Java int did not become int32:\n%s", got)
	}
	// The same export in TypeScript keeps the Go widths.
	if kotlin := typedStub(unit.Exports[0], []string{"text.ts"}, goName(unit.Exports[0].Name)); !strings.Contains(kotlin, "func Doubled(n int) (int, error)") {
		t.Errorf("a TypeScript int changed width:\n%s", kotlin)
	}
}

// Go slice parameters and an optional trailing error keep their native signature in the typed stub.
func TestGoTypedStubAcceptsScalarSlicesAndTrailingError(t *testing.T) {
	e := analyze.Export{
		Name:    "Sum",
		Params:  []ts.Param{{Name: "xs", Type: "[]int"}, {Name: "limit", Type: "int"}},
		Returns: "int",
	}
	sig := goSignature{
		Params:       []goSignatureParam{{Name: "xs", Type: "[]int"}, {Name: "limit", Type: "int"}},
		Returns:      "int",
		ReturnsError: true,
		HasResult:    true,
		Valid:        true,
	}
	got := goTypedStub(e, sig, true, "portSum")
	for _, want := range []string{
		"func Sum(xs []int, limit int) (int, error) {",
		"portSum([]any{xs, limit})",
		"typed, ok := v.(int)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("goTypedStub is missing %q:\n%s", want, got)
		}
	}
	for _, unsupported := range []string{"[]complex128", "[][]float64", "[][]byte", "[]any", "[]rune"} {
		if goNativeParam(unsupported) {
			t.Errorf("goNativeParam(%q) accepted an unsupported slice", unsupported)
		}
	}
	for _, supported := range []string{"[]int", "[]int64", "[]uint8", "[]byte", "[]string", "[]bool", "[]float32", "[]float64"} {
		if !goNativeParam(supported) {
			t.Errorf("goNativeParam(%q) rejected a supported scalar slice", supported)
		}
	}
	for _, supported := range []string{"[][]int", "map[string][]int", "[]map[string]bool", "map[string]map[string]int64"} {
		if !goNativeParam(supported) || !goNativeResult(supported) {
			t.Errorf("nested collection %q was rejected as a parameter or result", supported)
		}
		if got := goNativeZero(supported); got != "nil" {
			t.Errorf("goNativeZero(%q) = %q, want nil", supported, got)
		}
	}
}

// Bounded map parameters and results keep their concrete Go signature. A map result's error zero
// is nil, and the typed entry point asserts the concrete map the table now returns.
// Bounded scalar slice results keep their concrete native signature; the zero returned with an
// error is a nil slice, not 0.
func TestGoTypedStubAcceptsScalarSliceResults(t *testing.T) {
	e := analyze.Export{
		Name:    "Shift",
		Params:  []ts.Param{{Name: "xs", Type: "[]int"}},
		Returns: "[]int",
	}
	sig := goSignature{
		Params:       []goSignatureParam{{Name: "xs", Type: "[]int"}},
		Returns:      "[]int",
		ReturnsError: true,
		HasResult:    true,
		Valid:        true,
	}
	got := goTypedStub(e, sig, true, "portShift")
	for _, want := range []string{
		"func Shift(xs []int) ([]int, error) {",
		"portShift([]any{xs})",
		"return nil, err",
		"typed, ok := v.([]int)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("goTypedStub is missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "return 0, err") {
		t.Errorf("a slice result used the numeric error zero:\n%s", got)
	}
}

// Same-file defined scalar types keep their source spelling in typed stubs, with a local type
// declaration and a zero converted from the underlying scalar. The generic bridge still carries
// the plain JSON scalar that defined type wraps.
func TestGoTypedStubAcceptsNamedScalarTypes(t *testing.T) {
	e := analyze.Export{
		Name:    "Echo",
		Params:  []ts.Param{{Name: "id", Type: "ID"}},
		Returns: "ID",
	}
	sig := goSignature{
		Params:            []goSignatureParam{{Name: "id", Type: "ID", Underlying: "string"}},
		Returns:           "ID",
		ReturnsUnderlying: "string",
		ReturnsError:      true,
		HasResult:         true,
		Valid:             true,
		Named:             map[string]string{"ID": "string"},
	}
	got := goTypedStub(e, sig, true, "portEcho")
	for _, want := range []string{
		"func Echo(id ID) (ID, error) {",
		"portEcho([]any{id})",
		`return ID(""), err`,
		"typed, ok := v.(ID)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("goTypedStub is missing %q:\n%s", want, got)
		}
	}
	decls := goNamedTypeDecls(map[string]goSignature{"Echo": sig})
	if len(decls) != 1 || decls[0].name != "ID" || decls[0].underlying != "string" {
		t.Errorf("named type declarations = %+v, want ID string", decls)
	}
	if goSignatureNativeParam(sig, "Unknown") {
		t.Error("an undeclared named type was accepted as a native parameter")
	}
	if goSignatureNativeParam(goSignature{}, "ID") {
		t.Error("a named type without its declaration table was accepted")
	}
}

func TestGoTypedStubAcceptsScalarMaps(t *testing.T) {
	e := analyze.Export{
		Name:    "Counts",
		Params:  []ts.Param{{Name: "m", Type: "map[string]int"}},
		Returns: "map[string]int",
	}
	sig := goSignature{
		Params:       []goSignatureParam{{Name: "m", Type: "map[string]int"}},
		Returns:      "map[string]int",
		ReturnsError: true,
		HasResult:    true,
		Valid:        true,
	}
	got := goTypedStub(e, sig, true, "portCounts")
	for _, want := range []string{
		"func Counts(m map[string]int) (map[string]int, error) {",
		"portCounts([]any{m})",
		"return nil, err",
		"typed, ok := v.(map[string]int)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("goTypedStub is missing %q:\n%s", want, got)
		}
	}
	for _, supported := range []string{"map[string]int", "map[string]int64", "map[string]uint8", "map[string]byte", "map[string]string", "map[string]bool"} {
		if !goNativeParam(supported) {
			t.Errorf("goNativeParam(%q) rejected a supported map", supported)
		}
	}
	for _, unsupported := range []string{"map[int]int", "map[string][]byte", "map[string]float64", "map[string]any"} {
		if goNativeParam(unsupported) || goNativeResult(unsupported) {
			t.Errorf("map spelling %q was accepted", unsupported)
		}
	}
	for _, supported := range []string{"[]int", "[]int64", "[]uint8", "[]byte", "[]string", "[]bool", "[]float32", "[]float64"} {
		if !goNativeParam(supported) || !goNativeResult(supported) {
			t.Errorf("slice spelling %q was rejected as a parameter or result", supported)
		}
	}
	for _, unsupported := range []string{"[][]float64", "[][]byte", "[]complex64", "[]Ratio", "[]MyInt"} {
		if goNativeParam(unsupported) || goNativeResult(unsupported) {
			t.Errorf("slice spelling %q was accepted", unsupported)
		}
	}
	for _, supported := range []string{"[0]int", "[2]int", "[3]byte", "[4]string", "[5]bool", "[2]float64", "[3]float32"} {
		if !goNativeParam(supported) || !goNativeResult(supported) {
			t.Errorf("fixed array %q was rejected as a parameter or result", supported)
		}
		if got := goNativeZero(supported); got != supported+"{}" {
			t.Errorf("goNativeZero(%q) = %q, want the empty array literal", supported, got)
		}
	}
	for _, unsupported := range []string{"[9]int", "[2]complex128", "[N]int", "[0x3]int", "[2][3]int", "[]MyInt"} {
		if goNativeParam(unsupported) || goNativeResult(unsupported) {
			t.Errorf("array spelling %q was accepted", unsupported)
		}
	}
}

// Nested collection parameters and results keep concrete native signatures too, with a nil error
// zero and an assertion of the concrete nested type the table emits.
func TestGoTypedStubAcceptsNestedCollections(t *testing.T) {
	e := analyze.Export{
		Name:    "Groups",
		Params:  []ts.Param{{Name: "m", Type: "map[string][]int"}},
		Returns: "[]map[string]int",
	}
	sig := goSignature{
		Params:       []goSignatureParam{{Name: "m", Type: "map[string][]int"}},
		Returns:      "[]map[string]int",
		ReturnsError: true,
		HasResult:    true,
		Valid:        true,
	}
	got := goTypedStub(e, sig, true, "portGroups")
	for _, want := range []string{
		"func Groups(m map[string][]int) ([]map[string]int, error) {",
		"portGroups([]any{m})",
		"return nil, err",
		"typed, ok := v.([]map[string]int)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("goTypedStub is missing %q:\n%s", want, got)
		}
	}
}

// A bounded struct keeps its source spelling in the typed entry point. The stub asserts the struct
// value from the generic wrapper, and the scaffold renders the declaration with its JSON tag so a
// table-returned value marshals like the original.
func TestGoTypedStubAcceptsBoundedStructs(t *testing.T) {
	st := gotypes.Struct{Name: "Profile", Fields: []gotypes.Field{
		{Name: "Name", JSONName: "Name", Type: "string"},
		{Name: "Age", JSONName: "Age", Type: "int"},
		{Name: "Alias", JSONName: "alias_name", Type: "string"},
		{Name: "Matrix", JSONName: "Matrix", Type: "[][]int"},
		{Name: "Groups", JSONName: "groups", Type: "map[string][]string"},
	}}
	structs := gotypes.Set{Structs: map[string]gotypes.Struct{"Profile": st}, Issues: map[string]string{}}
	e := analyze.Export{
		Name:    "Echo",
		Params:  []ts.Param{{Name: "p", Type: "Profile"}},
		Returns: "Profile",
	}
	sig := goSignature{
		Params:            []goSignatureParam{{Name: "p", Type: "Profile", Underlying: "Profile"}},
		Returns:           "Profile",
		ReturnsUnderlying: "Profile",
		ReturnsError:      true,
		HasResult:         true,
		Valid:             true,
		Structs:           structs,
	}
	got := goTypedStub(e, sig, true, "portEcho")
	for _, want := range []string{
		"func Echo(p Profile) (Profile, error) {",
		"portEcho([]any{p})",
		"return Profile{}, err",
		"typed, ok := v.(Profile)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("goTypedStub is missing %q:\n%s", want, got)
		}
	}
	if !goSignatureNativeParam(sig, "Profile") || !goSignatureNativeResult(sig, "Profile") {
		t.Error("a declared struct was refused as a native parameter or result")
	}
	if goSignatureNativeParam(sig, "Unknown") {
		t.Error("an undeclared struct was accepted")
	}
	decls := goStructTypeDecls(map[string]goSignature{"Echo": sig})
	if len(decls) != 1 || decls[0].Name != "Profile" {
		t.Fatalf("struct declarations = %+v", decls)
	}
	decl := goStructDeclSource(decls[0])
	for _, want := range []string{
		"type Profile struct {",
		"Name string",
		"Age int",
		"Alias string `json:\"alias_name\"`",
		"Matrix [][]int",
		"Groups map[string][]string `json:\"groups\"`",
	} {
		if !strings.Contains(decl, want) {
			t.Errorf("struct declaration lacks %q:\n%s", want, decl)
		}
	}
}

func TestJavaLikeDialectKeepsDoubleWidth(t *testing.T) {
	for _, tc := range []struct{ recorded, want string }{
		{"int", "int32"},
		{"long", "int64"},
		{"float", "float64"},   // the Java/Kotlin/C# analyzer spelling for a double
		{"float32", "float32"}, // the spelling for a 32-bit float
		{"double", "float64"},
	} {
		if got := goType(tc.recorded, true); got != tc.want {
			t.Errorf("goType(%q, javaLike=true) = %q, want %q", tc.recorded, got, tc.want)
		}
	}
	if got := goType("float", false); got != "float64" {
		t.Errorf("goType(\"float\", false) = %q, want float64", got)
	}
}
