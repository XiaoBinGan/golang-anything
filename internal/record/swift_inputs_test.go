package record

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

func swiftSameWire(got, want any) bool {
	if wf, ok := want.(float64); ok {
		gf, ok := got.(float64)
		if !ok {
			return false
		}
		if math.IsNaN(wf) {
			return math.IsNaN(gf)
		}
		return gf == wf && math.Signbit(gf) == math.Signbit(wf)
	}
	return got == want
}

func TestSwiftInputLiteralConvertsAndRejects(t *testing.T) {
	tests := []struct {
		name    string
		value   any
		dialect string
		lit     string
		wire    any
		ok      bool
	}{
		{"json int", float64(123456789), "int", "123456789", int64(123456789), true},
		{"int fraction", 1.5, "int", "", nil, false},
		{"int too wide for shared Int/Int32 dialect", float64(2147483648), "int", "", nil, false},
		{"int min", float64(math.MinInt32), "int", "-2147483648", int64(math.MinInt32), true},
		{"string for int", "abc", "int", "", nil, false},
		{"bool for int", true, "int", "", nil, false},
		{"null for int", nil, "int", "", nil, false},
		{"long min", int64(math.MinInt64), "long", "-9223372036854775808", int64(math.MinInt64), true},
		{"long max", int64(math.MaxInt64), "long", "9223372036854775807", int64(math.MaxInt64), true},
		{"long from JSON", float64(1099511627776), "long", "1099511627776", int64(1099511627776), true},
		{"long min from JSON", float64(-9223372036854775808), "long", "-9223372036854775808", int64(math.MinInt64), true},
		{"long over", float64(9223372036854775808), "long", "", nil, false},
		{"short min", float64(-32768), "short", "-32768", int64(-32768), true},
		{"short over", float64(32768), "short", "", nil, false},
		{"sbyte min", float64(-128), "sbyte", "-128", int64(-128), true},
		{"sbyte over", float64(128), "sbyte", "", nil, false},
		{"byte max", float64(255), "byte", "255", uint64(255), true},
		{"byte over", float64(256), "byte", "", nil, false},
		{"byte negative", float64(-1), "byte", "", nil, false},
		{"ushort max", float64(65535), "ushort", "65535", uint64(65535), true},
		{"ushort over", float64(65536), "ushort", "", nil, false},
		{"uint max", float64(4294967295), "uint", "4294967295", uint64(4294967295), true},
		{"uint over", float64(4294967296), "uint", "", nil, false},
		{"ulong from int64", int64(1 << 60), "ulong", "1152921504606846976", uint64(1 << 60), true},
		{"ulong max", uint64(math.MaxUint64), "ulong", "18446744073709551615", uint64(math.MaxUint64), true},
		{"ulong over", float64(18446744073709551616), "ulong", "", nil, false},
		{"ulong fraction", 1.5, "ulong", "", nil, false},
		{"bool", true, "boolean", "true", true, true},
		{"null bool", nil, "boolean", "", nil, false},
		{"int for bool", float64(1), "boolean", "", nil, false},
		{"string", "a\"b\n", "String", `"a\"b\n"`, "a\"b\n", true},
		{"string NUL", "a\x00b", "String", `"a\u{0}b"`, "a\x00b", true},
		{"string line separator", "a\u2028b", "String", `"a\u{2028}b"`, "a\u2028b", true},
		{"null string", nil, "String", "", nil, false},
		{"char", "é", "char", `"é"`, "é", true},
		{"char emoji", "😀", "char", `"😀"`, "😀", true},
		{"char backslash", `\`, "char", `"\\"`, `\`, true},
		{"char newline", "\n", "char", `"\n"`, "\n", true},
		{"char NUL", "\x00", "char", `"\u{0}"`, "\x00", true},
		{"char empty", "", "char", "", nil, false},
		{"char two runes", "ab", "char", "", nil, false},
		{"double", 0.5, "float", "0.5", 0.5, true},
		{"double whole", float64(2), "float", "2.0", float64(2), true},
		{"double negative zero", math.Copysign(0, -1), "float", "-0.0", math.Copysign(0, -1), true},
		{"double NaN", math.NaN(), "float", "Double.nan", math.NaN(), true},
		{"double infinity", math.Inf(1), "float", "Double.infinity", math.Inf(1), true},
		{"float32 rounds", 0.1, "float32", "Float(0.1)", float64(float32(0.1)), true},
		{"float32 negative zero", math.Copysign(0, -1), "float32", "Float(-0.0)", math.Copysign(0, -1), true},
		{"float32 overflow", 1e300, "float32", "Float.infinity", math.Inf(1), true},
		{"float32 negative overflow", -1e300, "float32", "-Float.infinity", math.Inf(-1), true},
		{"float32 underflow", 1e-300, "float32", "Float(0.0)", float64(0), true},
		{"float32 smallest", 1e-45, "float32", "Float(1e-45)", float64(float32(1e-45)), true},
		{"float32 NaN", math.NaN(), "float32", "Float.nan", math.NaN(), true},
		{"string for float", "0.5", "float", "", nil, false},
		{"array for float", []any{1}, "float", "", nil, false},
		{"any rejected", "hello", "any", "", nil, false},
		{"decimal rejected", 1.5, "decimal", "", nil, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			wire, lit, ok := swiftInputLiteral(tc.value, tc.dialect)
			if ok != tc.ok || lit != tc.lit {
				t.Fatalf("swiftInputLiteral(%#v, %q) = (%#v, %s, %v), want (%#v, %s, %v)",
					tc.value, tc.dialect, wire, lit, ok, tc.wire, tc.lit, tc.ok)
			}
			if tc.ok && !swiftSameWire(wire, tc.wire) {
				t.Fatalf("swiftInputLiteral(%#v, %q) wire = %#v, want %#v", tc.value, tc.dialect, wire, tc.wire)
			}
		})
	}
}

func TestSwiftRecorderInputsAreValidatedAndConverted(t *testing.T) {
	plan := map[string]planEntry{
		"twice": {Path: "twice", Types: []string{"int"}, Returns: "int", Labels: []string{"_"}},
		"pick":  {Path: "pick", Types: []string{"char"}, Returns: "char", Labels: []string{"_"}},
		"echo":  {Path: "echo", Types: []string{"String"}, Returns: "String", Labels: []string{"_"}},
		"wide":  {Path: "wide", Types: []string{"long"}, Returns: "long", Labels: []string{"_"}},
		"tiny":  {Path: "tiny", Types: []string{"byte"}, Returns: "byte", Labels: []string{"_"}},
		"scale": {Path: "scale", Types: []string{"float32"}, Returns: "float32", Labels: []string{"_"}},
		"pad":   {Path: "pad", Types: []string{"String", "int"}, Returns: "String", Labels: []string{"text", "width"}},
		"other": {Path: "other", Types: []string{"int"}, Returns: "int", Labels: []string{"_"}},
	}
	only := map[string]bool{"twice": true, "pick": true, "echo": true, "wide": true,
		"tiny": true, "scale": true, "pad": true}
	src := swiftRecorder(plan, only, []inputCall{
		{Fn: "twice", Args: []any{float64(123456789)}},
		{Fn: "twice", Args: []any{1.5}},
		{Fn: "twice", Args: []any{float64(2147483648)}},
		{Fn: "twice", Args: []any{"abc"}},
		{Fn: "twice", Args: []any{}},
		{Fn: "pick", Args: []any{`\`}},
		{Fn: "pick", Args: []any{"\n"}},
		{Fn: "pick", Args: []any{"\x00"}},
		{Fn: "pick", Args: []any{"😀"}},
		{Fn: "pick", Args: []any{""}},
		{Fn: "pick", Args: []any{"ab"}},
		{Fn: "echo", Args: []any{"a\x00b"}},
		{Fn: "echo", Args: []any{"a\nb"}},
		{Fn: "wide", Args: []any{int64(math.MinInt64)}},
		{Fn: "tiny", Args: []any{float64(255)}},
		{Fn: "tiny", Args: []any{float64(256)}},
		{Fn: "tiny", Args: []any{float64(-1)}},
		{Fn: "scale", Args: []any{0.1}},
		{Fn: "scale", Args: []any{1e300}},
		{Fn: "pad", Args: []any{"x", float64(2)}},
		{Fn: "other", Args: []any{float64(5)}},
		{Fn: "missing", Args: []any{float64(5)}},
	})
	for _, want := range []string{
		`twice(123456789)`,
		`pick("\\")`,
		`pick("\n")`,
		`pick("\u{0}")`,
		`pick("😀")`,
		`echo("a\u{0}b")`,
		`echo("a\nb")`,
		`wide(-9223372036854775808)`,
		`tiny(255)`,
		`scale(Float(0.1))`,
		`scale(Float.infinity)`,
		`pad(text: "x", width: 2)`,
		`"[0.10000000149011612]"`,
		`"[-9223372036854775808]"`,
		`"[255]"`,
		`"[123456789]"`,
		`"[\"a\\u0000b\"]"`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("generated Swift lacks %q", want)
		}
	}
	for _, bad := range []string{
		`twice(2147483648)`, `tiny(256)`, `tiny(-1)`, `pick("")`, `pick("ab")`,
		`scale(Float(1e+300))`, `other(`, `missing(`, `"[2147483648]"`, `"[256]"`,
	} {
		if strings.Contains(src, bad) {
			t.Errorf("generated Swift contains rejected call %q", bad)
		}
	}
}

func TestSwiftRecordInputsEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("swiftc"); err != nil {
		t.Skip("swiftc is not on PATH")
	}
	root := t.TempDir()
	unitPath := filepath.Join(root, "src", "Calc.swift")
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		t.Fatal(err)
	}
	source := `public func twice(_ n: Int) -> Int { n * 2 }
public func pick(_ c: Character) -> Character { c }
public func echo(_ s: String) -> String { s }
public func widen(_ n: Int64) -> Int64 { n }
public func narrow(_ n: Int8) -> Int8 { n }
public func tiny(_ n: UInt8) -> UInt8 { n }
public func half(_ x: Double) -> Double { x / 2 }
public func scale(_ x: Float) -> Float { x * 2 }
public func mix(_ a: UInt64, _ b: UInt64) -> UInt64 { a &+ b &* 31 }
`
	if err := os.WriteFile(unitPath, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	param := func(name, typ string) ts.Param { return ts.Param{Name: name, Type: typ, Label: "_"} }
	unit := analyze.Unit{ID: "src/Calc.swift", Files: []string{"src/Calc.swift"}, Exports: []analyze.Export{
		{Name: "twice", Params: []ts.Param{param("n", "int")}, Returns: "int"},
		{Name: "pick", Params: []ts.Param{param("c", "char")}, Returns: "char"},
		{Name: "echo", Params: []ts.Param{param("s", "String")}, Returns: "String"},
		{Name: "widen", Params: []ts.Param{param("n", "long")}, Returns: "long"},
		{Name: "narrow", Params: []ts.Param{param("n", "sbyte")}, Returns: "sbyte"},
		{Name: "tiny", Params: []ts.Param{param("n", "byte")}, Returns: "byte"},
		{Name: "half", Params: []ts.Param{param("x", "float")}, Returns: "float"},
		{Name: "scale", Params: []ts.Param{param("x", "float32")}, Returns: "float32"},
		{Name: "mix", Params: []ts.Param{param("a", "ulong"), param("b", "ulong")}, Returns: "ulong"},
	}}
	inputs := filepath.Join(root, "inputs.jsonl")
	raw := strings.Join([]string{
		`{"fn":"twice","args":[21]}`,
		`{"fn":"twice","args":[1.5]}`,
		`{"fn":"twice","args":[2147483648]}`,
		`{"fn":"twice","args":["abc"]}`,
		`{"fn":"pick","args":["\\"]}`,
		`{"fn":"pick","args":["\n"]}`,
		`{"fn":"pick","args":["\u0000"]}`,
		`{"fn":"pick","args":["😀"]}`,
		`{"fn":"pick","args":[""]}`,
		`{"fn":"echo","args":["hi\n"]}`,
		`{"fn":"echo","args":["a\u0000b"]}`,
		`{"fn":"widen","args":[-9223372036854775808]}`,
		`{"fn":"narrow","args":[-128]}`,
		`{"fn":"narrow","args":[128]}`,
		`{"fn":"tiny","args":[255]}`,
		`{"fn":"tiny","args":[256]}`,
		`{"fn":"half","args":[0.5]}`,
		`{"fn":"scale","args":[0.1]}`,
		`{"fn":"scale","args":[1e300]}`,
		`{"fn":"mix","args":[9223372036854775808,1]}`,
		`{"fn":"nope","args":[1]}`,
		`{"fn":"twice","args":[]}`,
	}, "\n") + "\n"
	if err := os.WriteFile(inputs, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	crate := filepath.Join(root, "crate")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	sum, err := Run(Options{CrateDir: crate, Unit: unit, Inputs: inputs})
	if err != nil {
		t.Fatalf("recording Swift inputs: %v", err)
	}
	if sum.Cases == 0 {
		t.Fatalf("summary = %+v, want recorded cases", sum)
	}
	got, err := os.ReadFile(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	cases := string(got)
	for _, want := range []string{
		`{"fn":"twice","args":[21],"ok":42}`,
		`{"fn":"pick","args":["\\"],"ok":"\\"}`,
		`{"fn":"pick","args":["\n"],"ok":"\n"}`,
		`{"fn":"pick","args":["\u0000"],"ok":"\u0000"}`,
		`{"fn":"pick","args":["😀"],"ok":"😀"}`,
		`{"fn":"echo","args":["hi\n"],"ok":"hi\n"}`,
		`{"fn":"echo","args":["a\u0000b"],"ok":"a\u0000b"}`,
		`{"fn":"widen","args":[-9223372036854775808],"ok":-9223372036854775808}`,
		`{"fn":"narrow","args":[-128],"ok":-128}`,
		`{"fn":"tiny","args":[255],"ok":255}`,
		`{"fn":"half","args":[0.5],"ok":0.25}`,
		`{"fn":"scale","args":[0.10000000149011612],"ok":0.20000000298023224}`,
		`{"fn":"scale","args":[{"$number":"Infinity"}],"ok":{"$number":"Infinity"}}`,
		`{"fn":"mix","args":[9223372036854775808,1],"ok":9223372036854775839}`,
	} {
		if !strings.Contains(cases, want) {
			t.Errorf("recorded Swift cases lack %q\ncases:\n%s", want, cases)
		}
	}
	for _, bad := range []string{
		`{"fn":"twice","args":[2147483648]`,
		`{"fn":"narrow","args":[128]`,
		`{"fn":"tiny","args":[256]`,
		`{"fn":"scale","args":[0.1],"ok":0.2}`,
		`"fn":"nope"`,
	} {
		if strings.Contains(cases, bad) {
			t.Errorf("recorded Swift cases contain rejected input %q", bad)
		}
	}
}
