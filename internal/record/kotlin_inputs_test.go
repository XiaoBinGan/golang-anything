package record

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

func TestKotlinInputLiteralConvertsAndRejects(t *testing.T) {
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
		{"short min", float64(-32768), "short", "(-32768).toShort()", int64(-32768), true},
		{"short over", float64(32768), "short", "", nil, false},
		{"byte min", float64(-128), "byte", "(-128).toByte()", int64(-128), true},
		{"byte over", float64(128), "byte", "", nil, false},
		{"bool", true, "boolean", "true", true, true},
		{"null bool", nil, "boolean", "", nil, false},
		{"null nullable bool", nil, "boolean?", "null", nil, true},
		{"int for bool", float64(1), "boolean", "", nil, false},
		{"string", "a\"b\n", "String", "\"a\\\"b\\n\"", "a\"b\n", true},
		{"string NUL", "a\x00b", "String", `"a\u0000b"`, "a\x00b", true},
		{"string line separator", "a\u2028b", "String", `"a\u2028b"`, "a\u2028b", true},
		{"null string", nil, "String", "", nil, false},
		{"char", "é", "char", "'é'", "é", true},
		{"char backslash", `\`, "char", `'\\'`, `\`, true},
		{"char quote", "'", "char", `'\''`, "'", true},
		{"char newline", "\n", "char", `'\n'`, "\n", true},
		{"char NUL", "\x00", "char", `'\u0000'`, "\x00", true},
		{"char empty", "", "char", "", nil, false},
		{"char two runes", "ab", "char", "", nil, false},
		{"char emoji", "😀", "char", "", nil, false},
		{"double", 0.5, "float", "0.5", 0.5, true},
		{"double whole", float64(2), "float", "2.0", float64(2), true},
		{"double huge finite", 1.5e308, "float", "1.5e+308", 1.5e308, true},
		{"float32", 0.5, "float32", "0.5f", 0.5, true},
		{"float32 rounds to float", 0.1, "float32", "0.10000000149011612f", float64(float32(0.1)), true},
		{"float32 overflow", 1e300, "float32", "Float.POSITIVE_INFINITY", math.Inf(1), true},
		{"float32 underflow", 1e-300, "float32", "0.0f", float64(0), true},
		{"any null", nil, "any", "null", nil, true},
		{"any string", "hello", "any", `"hello"`, "hello", true},
		{"any number", float64(2.5), "any", "2.5", 2.5, true},
		{"any int64", int64(7), "any", "7", int64(7), true},
		{"array for any", []any{1}, "any", "", nil, false},
		{"unsupported decimal", 1.5, "decimal", "", nil, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			wire, lit, ok := kotlinInputLiteral(tc.value, tc.dialect)
			if ok != tc.ok || lit != tc.lit || wire != tc.wire {
				t.Fatalf("kotlinInputLiteral(%#v, %q) = (%#v, %s, %v), want (%#v, %s, %v)",
					tc.value, tc.dialect, wire, lit, ok, tc.wire, tc.lit, tc.ok)
			}
		})
	}
}

func TestKotlinRecorderInputsAreGeneratedWithConversionsAndOnly(t *testing.T) {
	plan := map[string]planEntry{
		"Twice": {Path: "Twice", Types: []string{"int"}, Returns: "int"},
		"Pick":  {Path: "Pick", Types: []string{"char"}, Returns: "char"},
		"Echo":  {Path: "Echo", Types: []string{"String"}, Returns: "String"},
		"Long":  {Path: "Long", Types: []string{"long"}, Returns: "long"},
		"Scale": {Path: "Scale", Types: []string{"float32"}, Returns: "float32"},
		"Other": {Path: "Other", Types: []string{"int"}, Returns: "int"},
	}
	only := map[string]bool{"Twice": true, "Pick": true, "Echo": true, "Long": true, "Scale": true}
	src := kotlinRecorder(plan, "", "", only, []inputCall{
		{Fn: "Twice", Args: []any{float64(123456789)}},
		{Fn: "Twice", Args: []any{"abc"}},
		{Fn: "Twice", Args: []any{1.5}},
		{Fn: "Twice", Args: []any{}},
		{Fn: "Twice", Args: []any{float64(9999999999)}},
		{Fn: "Pick", Args: []any{`\`}},
		{Fn: "Pick", Args: []any{""}},
		{Fn: "Pick", Args: []any{"😀"}},
		{Fn: "Pick", Args: []any{"\n"}},
		{Fn: "Pick", Args: []any{"\x00"}},
		{Fn: "Echo", Args: []any{"a\nb"}},
		{Fn: "Echo", Args: []any{"x\x00y"}},
		{Fn: "Long", Args: []any{int64(math.MinInt64)}},
		{Fn: "Scale", Args: []any{0.1}},
		{Fn: "Other", Args: []any{float64(5)}},
		{Fn: "Missing", Args: []any{float64(5)}},
	})
	for _, want := range []string{
		`Twice(123456789)`,
		`Pick('\\')`,
		`Pick('\n')`,
		`Pick('\u0000')`,
		`Echo("a\nb")`,
		`Echo("x\u0000y")`,
		`Long(Long.MIN_VALUE)`,
		`Scale(0.10000000149011612f)`,
		`"[0.10000000149011612]"`,
		`"[-9223372036854775808]"`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("generated Kotlin lacks %q", want)
		}
	}
	for _, bad := range []string{"Twice(294)", "Twice(9999999999)", "Twice(null)", "Twice()",
		"Pick('')", "Pick('😀')", "Other(", "Missing("} {
		if strings.Contains(src, bad) {
			t.Errorf("generated Kotlin contains rejected call %q", bad)
		}
	}
}

func TestKotlinRecordInputsEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("kotlinc"); err != nil {
		t.Skip("kotlinc is not on PATH")
	}
	if _, err := exec.LookPath("java"); err != nil {
		t.Skip("java is not on PATH")
	}
	root := t.TempDir()
	unitPath := filepath.Join(root, "src", "Calc.kt")
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		t.Fatal(err)
	}
	source := `fun twice(n: Int): Int = n * 2
fun pick(c: Char): Char = c
fun echo(s: String): String = s
fun widen(n: Long): Long = n
fun narrow(n: Short): Short = n
fun tiny(n: Byte): Byte = n
fun negate(b: Boolean): Boolean = !b
fun maybe(b: Boolean?): Boolean? = if (b == null) null else !b
fun half(x: Double): Double = x / 2
fun scale(x: Float): Float = x * 2
fun fail(n: Int): Int = throw IllegalArgumentException("bad $n")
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
		if u.ID == "src/Calc.kt" {
			unit = u
		}
	}
	if unit.ID == "" {
		t.Fatalf("Kotlin unit not analyzed; units = %+v", rep.Units)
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
		t.Fatalf("recording Kotlin inputs: %v", err)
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
