package record

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

func TestJavaInputLiteralConvertsAndRejects(t *testing.T) {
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
		{"string for int", "abc", "int", "", nil, false},
		{"int out of range", float64(2147483648), "int", "", nil, false},
		{"long min", float64(-9223372036854775808), "long", "Long.MIN_VALUE", int64(math.MinInt64), true},
		{"long max from int64", int64(math.MaxInt64), "long", "9223372036854775807L", int64(math.MaxInt64), true},
		{"long wide", float64(1099511627776), "long", "1099511627776L", int64(1099511627776), true},
		{"short min", float64(-32768), "short", "(short)-32768", int64(-32768), true},
		{"short over", float64(32768), "short", "", nil, false},
		{"byte min", float64(-128), "byte", "(byte)-128", int64(-128), true},
		{"byte over", float64(128), "byte", "", nil, false},
		{"bool", true, "boolean", "true", true, true},
		{"null bool", nil, "boolean", "", nil, false},
		{"null boxed bool", nil, "boolean?", "null", nil, true},
		{"int for bool", float64(1), "boolean", "", nil, false},
		{"string", "a\"b\n", "String", "\"a\\\"b\\n\"", "a\"b\n", true},
		{"string NUL", "a\x00b", "String", `"a\000b"`, "a\x00b", true},
		{"null string", nil, "String", "null", nil, true},
		{"string UTF-16 marker", map[string]any{"$utf16": []any{float64('a'), float64(0xd83d)}}, "String", "new String(new char[]{97, 55357})", []uint16{'a', 0xd83d}, true},
		{"string empty UTF-16 marker", map[string]any{"$utf16": []any{}}, "String", "new String(new char[]{})", []uint16{}, true},
		{"UTF-16 marker extra field", map[string]any{"$utf16": []any{float64(97)}, "extra": float64(1)}, "String", "", nil, false},
		{"UTF-16 marker fractional unit", map[string]any{"$utf16": []any{97.5}}, "String", "", nil, false},
		{"UTF-16 marker unit out of range", map[string]any{"$utf16": []any{float64(65536)}}, "String", "", nil, false},
		{"char", "é", "char", "'é'", "é", true},
		{"char backslash", `\`, "char", `'\\'`, `\`, true},
		{"char quote", "'", "char", `'\''`, "'", true},
		{"char newline", "\n", "char", `'\n'`, "\n", true},
		{"char NUL", "\x00", "char", "(char)0", "\x00", true},
		{"char empty", "", "char", "", nil, false},
		{"char two runes", "ab", "char", "", nil, false},
		{"char emoji", "😀", "char", "", nil, false},
		{"char lone surrogate marker", map[string]any{"$utf16": []any{float64(0xd83d)}}, "char", "(char)55357", []uint16{0xd83d}, true},
		{"char two-unit marker", map[string]any{"$utf16": []any{float64(0xd83d), float64(0xde00)}}, "char", "", nil, false},
		{"double", 0.5, "float", "0.5", 0.5, true},
		{"float32", 0.5, "float32", "0.5f", 0.5, true},
		{"float32 rounds to float", 0.1, "float32", "0.10000000149011612f", float64(float32(0.1)), true},
		{"float32 overflow", 1e300, "float32", "Float.POSITIVE_INFINITY", math.Inf(1), true},
		{"decimal", 12345.6789, "decimal", `new java.math.BigDecimal("12345.6789")`, 12345.6789, true},
		{"decimal NaN", math.NaN(), "decimal", "", nil, false},
		{"decimal infinity", math.Inf(1), "decimal", "", nil, false},
		{"any null", nil, "any", "null", nil, true},
		{"any string", "hello", "any", `"hello"`, "hello", true},
		{"any number", float64(2.5), "any", "2.5", 2.5, true},
		{"any int64", int64(7), "any", "7", int64(7), true},
		{"array for any", []any{1}, "any", "", nil, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			wire, lit, ok := javaInputLiteral(tc.value, tc.dialect)
			if ok != tc.ok || lit != tc.lit || !reflect.DeepEqual(wire, tc.wire) {
				t.Fatalf("javaInputLiteral(%#v, %q) = (%#v, %s, %v), want (%#v, %s, %v)",
					tc.value, tc.dialect, wire, lit, ok, tc.wire, tc.lit, tc.ok)
			}
		})
	}
}

func TestJavaRecorderInputsAreGeneratedWithConversionsAndOnly(t *testing.T) {
	plan := map[string]planEntry{
		"Twice": {Path: "Twice", Types: []string{"int"}, Returns: "int"},
		"Pick":  {Path: "Pick", Types: []string{"char"}, Returns: "char"},
		"Echo":  {Path: "Echo", Types: []string{"String"}, Returns: "String"},
		"Other": {Path: "Other", Types: []string{"int"}, Returns: "int"},
	}
	src := javaRecorder(plan, "Calc", "", map[string]bool{"Twice": true, "Pick": true, "Echo": true}, []inputCall{
		{Fn: "Twice", Args: []any{float64(123456789)}},
		{Fn: "Twice", Args: []any{"abc"}},
		{Fn: "Twice", Args: []any{1.5}},
		{Fn: "Twice", Args: []any{}},
		{Fn: "Twice", Args: []any{float64(9999999999)}},
		{Fn: "Pick", Args: []any{`\`}},
		{Fn: "Pick", Args: []any{""}},
		{Fn: "Pick", Args: []any{"😀"}},
		{Fn: "Echo", Args: []any{"a\nb"}},
		{Fn: "Other", Args: []any{float64(5)}},
		{Fn: "Missing", Args: []any{float64(5)}},
	})
	for _, want := range []string{
		`Calc.Twice(123456789)`,
		`Calc.Pick('\\')`,
		`Calc.Echo("a\nb")`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("generated Java lacks %q", want)
		}
	}
	for _, bad := range []string{"Calc.Twice(294)", "Calc.Twice(9999999999)", "Calc.Twice(null)", "Calc.Twice()",
		"Calc.Pick('')", "Calc.Pick('😀')", "Calc.Other(", "Calc.Missing("} {
		if strings.Contains(src, bad) {
			t.Errorf("generated Java contains rejected call %q", bad)
		}
	}
}

func TestJavaRecordInputsEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("javac"); err != nil {
		t.Skip("javac is not on PATH")
	}
	if _, err := exec.LookPath("java"); err != nil {
		t.Skip("java is not on PATH")
	}
	root := t.TempDir()
	unitPath := filepath.Join(root, "src", "Calc.java")
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		t.Fatal(err)
	}
	source := `public final class Calc {
    public static int twice(int n) { return n * 2; }
    public static char pick(char c) { return c; }
    public static String echo(String s) { return s; }
    public static long widen(long n) { return n; }
    public static short narrow(short n) { return n; }
    public static byte tiny(byte n) { return n; }
    public static boolean negate(boolean b) { return !b; }
    public static Boolean maybe(Boolean b) { return b == null ? null : !b; }
    public static double half(double x) { return x / 2; }
    public static float scale(float x) { return x * 2; }
    public static int fail(int n) { throw new IllegalArgumentException("bad " + n); }
}
`
	if err := os.WriteFile(unitPath, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := analyze.Run(root)
	if err != nil {
		t.Fatal(err)
	}
	var unit analyze.Unit
	for _, u := range rep.Units {
		if u.ID == "src/Calc.java" {
			unit = u
		}
	}
	if unit.ID == "" {
		t.Fatalf("Java unit not analyzed; units = %+v", rep.Units)
	}
	inputs := filepath.Join(root, "inputs.jsonl")
	raw := strings.Join([]string{
		`{"fn":"twice","args":[21]}`,
		`{"fn":"twice","args":[1.5]}`,
		`{"fn":"twice","args":[9999999999]}`,
		`{"fn":"twice","args":["abc"]}`,
		`{"fn":"twice","args":[true]}`,
		`{"fn":"pick","args":["\\"]}`,
		`{"fn":"pick","args":["\n"]}`,
		`{"fn":"pick","args":["\u0000"]}`,
		`{"fn":"pick","args":[""]}`,
		`{"fn":"pick","args":["ab"]}`,
		`{"fn":"pick","args":["😀"]}`,
		`{"fn":"echo","args":["hi\n"]}`,
		`{"fn":"echo","args":["a\u0000b"]}`,
		`{"fn":"echo","args":[null]}`,
		`{"fn":"widen","args":[1099511627776]}`,
		`{"fn":"widen","args":[-9223372036854775808]}`,
		`{"fn":"narrow","args":[-32768]}`,
		`{"fn":"narrow","args":[32768]}`,
		`{"fn":"tiny","args":[-128]}`,
		`{"fn":"tiny","args":[128]}`,
		`{"fn":"negate","args":[null]}`,
		`{"fn":"maybe","args":[null]}`,
		`{"fn":"maybe","args":[false]}`,
		`{"fn":"half","args":[0.5]}`,
		`{"fn":"scale","args":[0.1]}`,
		`{"fn":"fail","args":[3]}`,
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
		t.Fatalf("recording Java inputs: %v", err)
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
		`{"fn":"echo","args":["hi\n"],"ok":"hi\n"}`,
		`{"fn":"echo","args":["a\u0000b"],"ok":"a\u0000b"}`,
		`{"fn":"echo","args":[null],"ok":null}`,
		`{"fn":"widen","args":[1099511627776],"ok":1099511627776}`,
		`{"fn":"widen","args":[-9223372036854775808],"ok":-9223372036854775808}`,
		`{"fn":"narrow","args":[-32768],"ok":-32768}`,
		`{"fn":"tiny","args":[-128],"ok":-128}`,
		`{"fn":"maybe","args":[null],"ok":null}`,
		`{"fn":"maybe","args":[false],"ok":true}`,
		`{"fn":"half","args":[0.5],"ok":0.25}`,
		`{"fn":"scale","args":[0.10000000149011612],"ok":0.20000000298023224}`,
		`{"fn":"fail","args":[3],"error":"IllegalArgumentException: bad 3"}`,
	} {
		if !strings.Contains(cases, want) {
			t.Errorf("recording lacks %s", want)
		}
	}
	for _, bad := range []string{
		`"fn":"twice","args":[1.5]`, `"fn":"twice","args":[9999999999]`,
		`"fn":"twice","args":["abc"]`, `"fn":"twice","args":[true]`,
		`"fn":"negate","args":[null]`, `"fn":"narrow","args":[32768]`, `"fn":"tiny","args":[128]`,
		`"fn":"nope"`, `"fn":"twice","args":[]`, `"fn":"pick","args":[""]`, `"fn":"pick","args":["ab"]`,
		`"fn":"pick","args":["😀"]`,
	} {
		if strings.Contains(cases, bad) {
			t.Errorf("recording contains rejected input %s", bad)
		}
	}
}
