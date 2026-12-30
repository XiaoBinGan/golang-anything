package ts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The P0 surface is exported package-level free functions with scalar parameters, 0 or 1 non-error
// result and an optional trailing error. Methods, unexported helpers and every other signature stay
// out of the bridgeable set — the latter with a reason.
func TestGoExportsOnlyScalarPackageLevelFunctions(t *testing.T) {
	src := []byte(`package sample

import "fmt"

type Counter struct{ n int }

func (c *Counter) Inc() { c.n++ }

func unexported(x int) int { return x }

func Add(a, b int) int { return a + b }

func Greet(name string) (string, error) { return fmt.Sprintf("hi %s", name), nil }

func Tick() {}

func Fail() error { return nil }

func Kinds(b bool, s string, i int, i8 int8, i16 int16, i32 int32, i64 int64,
	u uint, u8 uint8, u16 uint16, u32 uint32, u64 uint64, up uintptr,
	f32 float32, f64 float64, c64 complex64, c128 complex128, by byte, r rune) (bool, error) {
	return b, nil
}

func Wide(a int) (int, int) { return a, a }

func Sum(xs []int) int { return len(xs) }

func SliceKinds(a []int, b []int64, c []uint8, d []byte, e []string, f []bool, g []float32, h []float64) (int, error) {
	return len(a) + len(b) + len(c) + len(d) + len(e) + len(g) + len(h), nil
}

func BadParam(xs [][][]string) int { return len(xs) }

func BadResult() []complex128 { return nil }

func Generic[T any](x T) T { return x }

func NoBody(x int) int
`)
	f, err := ParseSource(src, Go, "sample.go")
	if err != nil {
		t.Fatal(err)
	}
	if !f.ParseOK {
		t.Fatal("valid Go source reported parse errors")
	}
	if f.Loc == 0 {
		t.Error("Loc is zero for a non-empty Go file")
	}
	if len(f.Imports) != 1 || f.Imports[0].Specifier != "fmt" || f.Imports[0].Line == 0 {
		t.Errorf("imports = %+v, want fmt with a line", f.Imports)
	}
	fns := map[string]Fn{}
	for _, fn := range f.Fns {
		fns[fn.Name] = fn
	}
	for _, name := range []string{"Inc", "unexported"} {
		if _, ok := fns[name]; ok {
			t.Errorf("%s must not be an export: %+v", name, fns[name])
		}
	}
	for _, name := range []string{"Add", "Greet", "Tick", "Fail", "Kinds", "Wide", "Sum", "SliceKinds", "BadParam", "BadResult", "Generic", "NoBody"} {
		if _, ok := fns[name]; !ok {
			t.Errorf("missing exported free function %s: %+v", name, f.Fns)
		}
	}

	add := fns["Add"]
	if add.Blocked != "" || add.Method || len(add.Params) != 2 ||
		add.Params[0].Name != "a" || add.Params[0].Type != "int" ||
		add.Params[1].Name != "b" || add.Params[1].Type != "int" || add.Returns != "int" {
		t.Errorf("Add: %+v", add)
	}
	if add.Line == 0 || add.EndLine < add.Line {
		t.Errorf("Add lines: %d..%d", add.Line, add.EndLine)
	}
	if g := fns["Greet"]; g.Blocked != "" || len(g.Params) != 1 || g.Params[0].Type != "string" || g.Returns != "string" {
		t.Errorf("Greet: %+v", g)
	}
	if k := fns["Kinds"]; k.Blocked != "" || len(k.Params) != 19 || k.Returns != "bool" {
		t.Errorf("Kinds should accept every predeclared scalar type: %+v", k)
	}
	if k := fns["Tick"]; k.Blocked != "" || k.Returns != "" || len(k.Params) != 0 {
		t.Errorf("Tick (0 results): %+v", k)
	}
	if f := fns["Fail"]; f.Blocked != "" || f.Returns != "" {
		t.Errorf("Fail (trailing error only): %+v", f)
	}
	if w := fns["Wide"]; !strings.Contains(w.Blocked, "at most one non-error") {
		t.Errorf("Wide: %q", w.Blocked)
	}
	if sum := fns["Sum"]; sum.Blocked != "" || len(sum.Params) != 1 || sum.Params[0].Type != "[]int" || sum.Returns != "int" {
		t.Errorf("Sum([]int) int should be bridgeable: %+v", sum)
	}
	if slices := fns["SliceKinds"]; slices.Blocked != "" || len(slices.Params) != 8 || slices.Returns != "int" {
		t.Errorf("SliceKinds should accept the supported scalar slice types with a trailing error: %+v", slices)
	} else {
		for i, want := range []string{"[]int", "[]int64", "[]uint8", "[]byte", "[]string", "[]bool", "[]float32", "[]float64"} {
			if slices.Params[i].Type != want {
				t.Errorf("SliceKinds param %d type = %q, want %q", i, slices.Params[i].Type, want)
			}
		}
	}
	if b := fns["BadParam"]; !strings.Contains(b.Blocked, "[][][]string") || !strings.Contains(b.Blocked, "scalar") {
		t.Errorf("BadParam: %q", b.Blocked)
	}
	if b := fns["BadResult"]; !strings.Contains(b.Blocked, "[]complex128") || !strings.Contains(b.Blocked, "scalar") {
		t.Errorf("BadResult: %q", b.Blocked)
	}
	if g := fns["Generic"]; !g.Generic || !strings.Contains(g.Blocked, "generic") {
		t.Errorf("Generic: %+v", g)
	}
	if n := fns["NoBody"]; !strings.Contains(n.Blocked, "no body") {
		t.Errorf("NoBody: %q", n.Blocked)
	}
}

// Bounded scalar slices cross in both directions. Unsupported-element slices remain blocked with
// a reason naming the source spelling; bounded two-layer collections have their own test below.
func TestGoScalarSliceResults(t *testing.T) {
	src := []byte(`package sample

func Ints() []int { return nil }
func Int64s() []int64 { return nil }
func Bytes() []byte { return nil }
func Uint8s() []uint8 { return nil }
func Names() []string { return nil }
func Flags() []bool { return nil }
func Pair() ([]int, error) { return nil, nil }
func Two() ([]int, []string) { return nil, nil }
func Nested() [][]string { return nil }
func Floats() []float64 { return nil }
func Float32s() []float32 { return nil }
func Complex() []complex128 { return nil }
func Array() [2]int { return [2]int{} }
`)
	f, err := ParseSource(src, Go, "slices.go")
	if err != nil {
		t.Fatal(err)
	}
	if !f.ParseOK {
		t.Fatal("valid Go source reported parse errors")
	}
	fns := map[string]Fn{}
	for _, fn := range f.Fns {
		fns[fn.Name] = fn
	}
	want := map[string]string{
		"Ints": "[]int", "Int64s": "[]int64", "Bytes": "[]byte", "Uint8s": "[]uint8",
		"Names": "[]string", "Flags": "[]bool", "Pair": "[]int", "Nested": "[][]string",
		"Floats": "[]float64", "Float32s": "[]float32",
	}
	for name, returns := range want {
		fn := fns[name]
		if fn.Blocked != "" || fn.Returns != returns {
			t.Errorf("%s = %+v, want returns %q and no block", name, fn, returns)
		}
	}
	for name, reason := range map[string]string{
		"Two": "at most one non-error", "Complex": "[]complex128",
	} {
		fn := fns[name]
		if fn.Blocked == "" || !strings.Contains(fn.Blocked, reason) {
			t.Errorf("%s reason %q does not mention %q", name, fn.Blocked, reason)
		}
	}
}

// Small fixed scalar arrays cross in both directions, with plain decimal lengths up to the shared
// bound. Longer, non-literal, unsupported-element and nested arrays keep their blocking reasons.
func TestGoFixedArrayShapes(t *testing.T) {
	src := []byte(`package sample

const N = 3

func Sum3(xs [3]int) int { return 0 }
func Names(xs [4]string) [4]string { return xs }
func Flags() [2]bool { return [2]bool{} }
func Empty() [0]int { return [0]int{} }
func Bytes(xs [5]byte) ([5]byte, error) { return xs, nil }
func Uint8s(xs [2]uint8) uint8 { return 0 }
func Hex(xs [0x3]int) int { return 0 }
func TooLong(xs [9]int) int { return 0 }
func ConstLen(xs [N]int) int { return 0 }
func Float(xs [2]float64) int { return 0 }
func Float32s(xs [3]float32) float32 { return 0 }
func Complex(xs [2]complex128) int { return 0 }
func Nested(xs [2][3]int) int { return 0 }
func SliceOfArray() [][2]int { return nil }
`)
	f, err := ParseSource(src, Go, "arrays.go")
	if err != nil {
		t.Fatal(err)
	}
	if !f.ParseOK {
		t.Fatal("valid Go source reported parse errors")
	}
	fns := map[string]Fn{}
	for _, fn := range f.Fns {
		fns[fn.Name] = fn
	}
	for name, want := range map[string]struct{ param, result string }{
		"Sum3":     {"[3]int", "int"},
		"Names":    {"[4]string", "[4]string"},
		"Flags":    {"", "[2]bool"},
		"Empty":    {"", "[0]int"},
		"Bytes":    {"[5]byte", "[5]byte"},
		"Uint8s":   {"[2]uint8", "uint8"},
		"Float":    {"[2]float64", "int"},
		"Float32s": {"[3]float32", "float32"},
	} {
		fn := fns[name]
		if fn.Blocked != "" {
			t.Errorf("%s was blocked: %q", name, fn.Blocked)
			continue
		}
		if want.param != "" && (len(fn.Params) != 1 || fn.Params[0].Type != want.param) {
			t.Errorf("%s params = %+v, want %q", name, fn.Params, want.param)
		}
		if fn.Returns != want.result {
			t.Errorf("%s returns = %q, want %q", name, fn.Returns, want.result)
		}
	}
	for name, reason := range map[string]string{
		"Hex": "[0x3]int", "TooLong": "[9]int", "ConstLen": "[N]int",
		"Complex": "[2]complex128", "Nested": "[2][3]int", "SliceOfArray": "[][2]int",
	} {
		fn := fns[name]
		if fn.Blocked == "" || !strings.Contains(fn.Blocked, reason) {
			t.Errorf("%s reason %q does not mention %q", name, fn.Blocked, reason)
		}
	}
}

// Float slices cross directly with the same predeclared element widths the scalar bridge uses.
// Named float element types, nested float collections and float maps keep their explicit reasons.
func TestGoFloatCollectionShapes(t *testing.T) {
	src := []byte(`package sample

type Ratio float64

func Scale(xs []float64) []float64 { return xs }
func Half(xs []float32) ([]float32, error) { return xs, nil }
func Empty() []float64 { return nil }
func NamedElement(xs []Ratio) []Ratio { return xs }
func Nested(xs [][]float64) [][]float64 { return xs }
func Map(m map[string]float64) map[string]float64 { return m }
func Complex(xs []complex128) []complex128 { return xs }
func ArrayComplex(xs [2]complex128) int { return 0 }
`)
	f, err := ParseSource(src, Go, "floats.go")
	if err != nil {
		t.Fatal(err)
	}
	fns := map[string]Fn{}
	for _, fn := range f.Fns {
		fns[fn.Name] = fn
	}
	for name, want := range map[string]struct{ param, result string }{
		"Scale": {"[]float64", "[]float64"},
		"Half":  {"[]float32", "[]float32"},
		"Empty": {"", "[]float64"},
	} {
		fn := fns[name]
		if fn.Blocked != "" {
			t.Errorf("%s was blocked: %q", name, fn.Blocked)
			continue
		}
		if want.param != "" && (len(fn.Params) != 1 || fn.Params[0].Type != want.param) {
			t.Errorf("%s params = %+v, want %q", name, fn.Params, want.param)
		}
		if fn.Returns != want.result {
			t.Errorf("%s returns = %q, want %q", name, fn.Returns, want.result)
		}
	}
	for name, reason := range map[string]string{
		"NamedElement": "[]Ratio", "Nested": "[][]float64", "Map": "map[string]float64",
		"Complex": "[]complex128", "ArrayComplex": "[2]complex128",
	} {
		fn := fns[name]
		if fn.Blocked == "" || !strings.Contains(fn.Blocked, reason) {
			t.Errorf("%s reason %q does not mention %q", name, fn.Blocked, reason)
		}
	}
}

// The bounded two-layer collection shape crosses direct calls as well as struct fields. It uses
// the same leaves struct fields carry, so nested floats, nested byte slices, arrays as elements
// and a third collection layer keep explicit blocking reasons.
func TestGoNestedCollectionShapes(t *testing.T) {
	src := []byte(`package sample

func Matrix(xs [][]int) [][]int { return xs }
func Groups(m map[string][]int) map[string][]int { return m }
func Rows(xs []map[string]int) []map[string]int { return xs }
func Lookup(m map[string]map[string]bool) map[string]map[string]bool { return m }
func Texts(m map[string][]string) []map[string]byte { return nil }
func NestedBytes(xs [][]byte) int { return 0 }
func NestedFloats(xs [][]float64) int { return 0 }
func NestedInt8(m map[string][]int8) int { return 0 }
func ArrayElement(xs [][2]int) int { return 0 }
func Deep(m map[string][][]int) int { return 0 }
`)
	f, err := ParseSource(src, Go, "nested.go")
	if err != nil {
		t.Fatal(err)
	}
	if !f.ParseOK {
		t.Fatal("valid Go source reported parse errors")
	}
	fns := map[string]Fn{}
	for _, fn := range f.Fns {
		fns[fn.Name] = fn
	}
	for name, want := range map[string]struct{ param, result string }{
		"Matrix": {"[][]int", "[][]int"},
		"Groups": {"map[string][]int", "map[string][]int"},
		"Rows":   {"[]map[string]int", "[]map[string]int"},
		"Lookup": {"map[string]map[string]bool", "map[string]map[string]bool"},
		"Texts":  {"map[string][]string", "[]map[string]byte"},
	} {
		fn := fns[name]
		if fn.Blocked != "" {
			t.Errorf("%s was blocked: %q", name, fn.Blocked)
			continue
		}
		if len(fn.Params) != 1 || fn.Params[0].Type != want.param || fn.Returns != want.result {
			t.Errorf("%s signature = %+v, want param %s and result %s", name, fn, want.param, want.result)
		}
	}
	for name, reason := range map[string]string{
		"NestedBytes": "[][]byte", "NestedFloats": "[][]float64",
		"NestedInt8": "map[string][]int8", "ArrayElement": "[][2]int",
		"Deep": "map[string][][]int",
	} {
		fn := fns[name]
		if fn.Blocked == "" || !strings.Contains(fn.Blocked, reason) {
			t.Errorf("%s reason %q does not mention %q", name, fn.Blocked, reason)
		}
	}
}

func TestGoBlocksEveryNonScalarShapeWithAReason(t *testing.T) {
	cases := []struct {
		name, decl, want string
	}{
		{"variadic", "func Variadic(xs ...int) int { return 0 }", "variadic"},
		{"pointer", "func Pointer(p *int) int { return 0 }", "*int"},
		{"nested-slice", "func Slice(xs [][][]string) {}", "[][][]string"},
		{"nested-byte-slice", "func Slice(xs [][]byte) {}", "[][]byte"},
		{"nested-float-slice", "func Slice(xs [][]float64) {}", "[][]float64"},
		{"complex-slice", "func ComplexSlice(xs []complex128) {}", "[]complex128"},
		{"named-float-slice", "type Ratio float64\nfunc FloatSlice(xs []Ratio) {}", "[]Ratio"},
		{"float-map", "func FloatMap(m map[string]float64) map[string]float64 { return m }", "map[string]float64"},
		{"map-int-key", "func Map(m map[int]int) {}", "map[int]int"},
		{"func", "func Fn(f func(int) int) {}", "func(int) int"},
		{"chan", "func Chan(c chan int) {}", "chan int"},
		{"array-too-long", "func Array(a [9]int) {}", "[9]int"},
		{"array-const-length", "const N = 3\nfunc Array(a [N]int) {}", "[N]int"},
		{"array-complex", "func Array(a [2]complex128) {}", "[2]complex128"},
		{"array-nested", "func Array(a [2][3]int) {}", "[2][3]int"},
		{"interface", "func Iface(v interface{}) {}", "interface{}"},
		{"any", "func Any(v any) {}", "any"},
		{"error-param", "func ErrParam(e error) {}", "error"},
		{"struct", "func StructParam(s struct{ X int }) {}", "struct"},
		{"named-alias", "type MyInt = int\nfunc Named(x MyInt) MyInt { return x }", "MyInt"},
		{"named-float", "type Ratio float64\nfunc Named(x Ratio) Ratio { return x }", "Ratio"},
		{"named-chain", "type MyInt int\ntype Next MyInt\nfunc Named(x Next) Next { return x }", "Next"},
		{"three-results", "func Three() (int, string, error) { return 0, \"\", nil }", "3 values"},
		{"two-results", "func Two() (int, string) { return 0, \"\" }", "2 values"},
		{"two-errors", "func TwoErr() (error, error) { return nil, nil }", "returns error"},
		{"error-first", "func ErrFirst() (error, int) { return nil, 0 }", "2 values"},
		{"alias-trailing", "type MyErr = error\nfunc AliasErr() (int, MyErr) { return 0, nil }", "2 values"},
		{"non-scalar-result", "func BadReturn() map[string][2]int { return nil }", "map[string][2]int"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, err := ParseSource([]byte("package p\n\n"+c.decl+"\n"), Go, "p.go")
			if err != nil {
				t.Fatal(err)
			}
			if !f.ParseOK {
				t.Fatalf("test source should parse: %+v", f)
			}
			if len(f.Fns) != 1 {
				t.Fatalf("want one export, got %+v", f.Fns)
			}
			fn := f.Fns[0]
			if fn.Blocked == "" {
				t.Fatalf("%s was not blocked: %+v", c.name, fn)
			}
			if !strings.Contains(fn.Blocked, c.want) {
				t.Errorf("%s reason %q does not mention %q", c.name, fn.Blocked, c.want)
			}
		})
	}
}

// Defined scalar types declared in the same file preserve their source spelling while crossing
// as the JSON-safe scalar they wrap. Type aliases, chains, generics and unexported definitions
// stay outside this bounded chunk and keep their blocking reasons.
func TestGoNamedScalarTypes(t *testing.T) {
	src := []byte(`package sample

type ID string
type Count int64
type Small uint8
type Raw byte
type Flag bool
type Num int

func Echo(id ID) ID { return id }
func Add(id ID, suffix string) ID { return ID(string(id) + suffix) }
func Total(a Count, b Count) Count { return a + b }
func Kinds(a Small, b Raw, c Flag, d Num) (Count, error) { return Count(a), nil }

type Alias = int
func BadAlias(x Alias) Alias { return x }
type Next ID
func BadChain(x Next) Next { return x }
type Ratio float64
func BadFloat(x Ratio) Ratio { return x }
type hidden string
func BadHidden(x hidden) int { return 0 }
type Codec string
func (Codec) MarshalJSON() ([]byte, error) { return []byte("x"), nil }
func BadCodec(x Codec) Codec { return x }
`)
	f, err := ParseSource(src, Go, "named.go")
	if err != nil {
		t.Fatal(err)
	}
	if !f.ParseOK {
		t.Fatal("valid named-type source reported parse errors")
	}
	fns := map[string]Fn{}
	for _, fn := range f.Fns {
		fns[fn.Name] = fn
	}
	if fn := fns["Echo"]; fn.Blocked != "" || len(fn.Params) != 1 || fn.Params[0].Type != "ID" || fn.Returns != "ID" {
		t.Errorf("Echo = %+v", fn)
	}
	if fn := fns["Total"]; fn.Blocked != "" || fn.Params[0].Type != "Count" || fn.Params[1].Type != "Count" || fn.Returns != "Count" {
		t.Errorf("Total = %+v", fn)
	}
	if fn := fns["Kinds"]; fn.Blocked != "" || len(fn.Params) != 4 || fn.Returns != "Count" {
		t.Errorf("Kinds = %+v", fn)
	} else {
		for i, want := range []string{"Small", "Raw", "Flag", "Num"} {
			if fn.Params[i].Type != want {
				t.Errorf("Kinds param %d = %q, want %q", i, fn.Params[i].Type, want)
			}
		}
	}
	for name, typeName := range map[string]string{
		"BadAlias": "Alias", "BadChain": "Next", "BadFloat": "Ratio", "BadHidden": "hidden", "BadCodec": "Codec",
	} {
		fn := fns[name]
		if fn.Blocked == "" || !strings.Contains(fn.Blocked, typeName) {
			t.Errorf("%s reason %q does not mention %q", name, fn.Blocked, typeName)
		}
	}
}

// Bounded maps are the next Go shape after scalar slices: string keys, scalar values that the
// recorder can spell as literals, and the same spelling on parameters and a single result. Nested,
// non-string-keyed, named, float and complex maps stay listed with a reason.
func TestGoStringKeyedScalarMaps(t *testing.T) {
	src := []byte(`package sample

func Count(m map[string]int) int { return len(m) }
func Labels(m map[string]string) map[string]string { return m }
func Flags(m map[string]bool) (map[string]bool, error) { return m, nil }
func Offset(m map[string]int64, n int64) map[string]int64 { return m }
func Bytes(m map[string]uint8) map[string]byte { return nil }
`)
	f, err := ParseSource(src, Go, "maps.go")
	if err != nil {
		t.Fatal(err)
	}
	if !f.ParseOK {
		t.Fatal("valid map source reported parse errors")
	}
	fns := map[string]Fn{}
	for _, fn := range f.Fns {
		fns[fn.Name] = fn
	}
	want := map[string]struct{ param, result string }{
		"Count":  {"map[string]int", "int"},
		"Labels": {"map[string]string", "map[string]string"},
		"Flags":  {"map[string]bool", "map[string]bool"},
		"Offset": {"map[string]int64", "map[string]int64"},
		"Bytes":  {"map[string]uint8", "map[string]byte"},
	}
	for name, w := range want {
		fn, ok := fns[name]
		if !ok {
			t.Errorf("missing exported function %s", name)
			continue
		}
		if fn.Blocked != "" {
			t.Errorf("%s is blocked: %s", name, fn.Blocked)
			continue
		}
		if len(fn.Params) == 0 || fn.Params[0].Type != w.param || fn.Returns != w.result {
			t.Errorf("%s signature = %+v, want param %s and result %s", name, fn, w.param, w.result)
		}
	}

	for _, decl := range []string{
		"func NonStringKey(m map[int]string) int { return len(m) }",
		"func DeepValue(m map[string]map[string]map[string]int) int { return len(m) }",
		"func FloatValue(m map[string]float64) int { return len(m) }",
		"func ComplexValue() map[string]complex64 { return nil }",
		"func AnyValue(m map[string]any) int { return len(m) }",
		"func NamedValue(m map[string]MyInt) int { return len(m) }",
	} {
		f, err := ParseSource([]byte("package p\n\ntype MyInt int\n\n"+decl+"\n"), Go, "p.go")
		if err != nil {
			t.Fatal(err)
		}
		if len(f.Fns) != 1 {
			t.Fatalf("%s: want one export, got %+v", decl, f.Fns)
		}
		if f.Fns[0].Blocked == "" {
			t.Errorf("%s was accepted as a bounded map: %+v", decl, f.Fns[0])
			continue
		}
		if !strings.Contains(f.Fns[0].Blocked, "map") || !strings.Contains(f.Fns[0].Blocked, "scalar") {
			t.Errorf("%s reason %q does not explain the bounded map rule", decl, f.Fns[0].Blocked)
		}
	}
}

// A Go file with TypeScript source used to fall through language()'s default to the TypeScript
// grammar and come back with invented exports. It has to reach go/parser, fail its parse, and
// export nothing.
func TestGoIsNotHandedToTreeSitter(t *testing.T) {
	src := []byte("export function notGo(x: number): number { return x }\n")
	f, err := ParseSource(src, Go, "notgo.go")
	if err != nil {
		t.Fatal(err)
	}
	if f.ParseOK {
		t.Error("TypeScript source is not valid Go")
	}
	for _, fn := range f.Fns {
		if fn.Name == "notGo" {
			t.Errorf("tree-sitter TypeScript parsed the .go file: %+v", fn)
		}
	}
}

// Parsing a Go file must not start or need the cgo helper in a CGO_ENABLED=0 build. The env var
// points at a nonexistent helper so the wrong branch fails loudly instead of finding a real one.
func TestGoFileParsesWithoutAParserHelper(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sample.go")
	if err := os.WriteFile(path, []byte("package sample\n\nfunc Double(n int) int { return n * 2 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOLANG_ANYTHING_PARSE", filepath.Join(dir, "absent-helper"))
	f, err := Parse(path)
	if err != nil {
		t.Fatalf("Go parse needs no cgo helper: %v", err)
	}
	if len(f.Fns) != 1 || f.Fns[0].Name != "Double" || f.Fns[0].Blocked != "" {
		t.Errorf("Parse(%s): %+v", path, f.Fns)
	}
}

// A syntax error is reported through ParseOK; it does not abort a repository walk.
func TestGoSyntaxErrorsAreMarkedNotFatal(t *testing.T) {
	f, err := ParseSource([]byte("package p\n\nfunc Good(x int) int { return x }\nfunc Broken( {\n"), Go, "p.go")
	if err != nil {
		t.Fatalf("syntax error should be data, not a parse error: %v", err)
	}
	if f.ParseOK {
		t.Error("broken source reported ParseOK")
	}
}

// Loc used to be counted by copying the source to a string and trimming trailing newlines twice.
// The byte scan must keep the same answer for empty, newline-only and ordinary files.
func TestGoLocMatchesTrimRightCount(t *testing.T) {
	cases := []struct {
		src string
		loc int
	}{
		{"", 0},
		{"\n", 1},
		{"\n\n\n", 1},
		{"package p\n", 1},
		{"package p", 1},
		{"package p\n\n", 1},
		{"package p\n\nfunc x() {}\n", 3},
		{"package p\n\nfunc x() {}\n\n", 3},
	}
	for _, tc := range cases {
		f := parseGoSource([]byte(tc.src), "x.go")
		if f.Loc != tc.loc {
			t.Errorf("Loc(%q) = %d, want %d", tc.src, f.Loc, tc.loc)
		}
	}
}
