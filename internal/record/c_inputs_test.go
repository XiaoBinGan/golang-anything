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

func cSameWire(got, want any) bool {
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
	return reflect.DeepEqual(got, want)
}

func TestCInputLiteralConvertsAndRejects(t *testing.T) {
	tests := []struct {
		name    string
		value   any
		dialect string
		lit     string
		wire    any
		ok      bool
	}{
		{"json int", float64(123456789), "int", "123456789L", int64(123456789), true},
		{"int64 max", int64(math.MaxInt64), "int", "9223372036854775807L", int64(math.MaxInt64), true},
		{"int64 min", int64(math.MinInt64), "int", "(-9223372036854775807L - 1L)", int64(math.MinInt64), true},
		{"int fraction", 1.5, "int", "", nil, false},
		{"int string", "5", "int", "", nil, false},
		{"int bool", true, "int", "", nil, false},
		{"int null", nil, "int", "", nil, false},
		{"int array", []any{1}, "int", "", nil, false},
		{"int NaN", math.NaN(), "int", "", nil, false},
		{"int infinity", math.Inf(1), "int", "", nil, false},
		{"int over int64", float64(9223372036854775808), "int", "", nil, false},
		{"int under int64", float64(-9223372036854777856), "int", "", nil, false},
		{"bool true", true, "boolean", "1", true, true},
		{"bool false", false, "boolean", "0", false, true},
		{"int for bool", float64(1), "boolean", "", nil, false},
		{"string for bool", "true", "boolean", "", nil, false},
		{"null bool", nil, "boolean", "", nil, false},
		{"string", "a\"b\n", "String", `"a\"b\n"`, "a\"b\n", true},
		{"string NUL", "a\x00b", "String", `"a\000b"`, "a\x00b", true},
		{"string UTF-8", "é", "String", `"\303\251"`, "é", true},
		{"number for string", float64(5), "String", "", nil, false},
		{"null string", nil, "String", "", nil, false},
		{"char", "'", "char", `'\''`, "'", true},
		{"char backslash", `\`, "char", `'\\'`, `\`, true},
		{"char newline", "\n", "char", `'\n'`, "\n", true},
		{"char tab", "\t", "char", "(char)9", "\t", true},
		{"char NUL", "\x00", "char", "(char)0", "\x00", true},
		{"char high byte", "é", "char", "(char)233", "é", true},
		{"char empty", "", "char", "", nil, false},
		{"char two runes", "ab", "char", "", nil, false},
		{"char above byte", "😀", "char", "", nil, false},
		{"number for char", float64(65), "char", "", nil, false},
		{"float fraction", 0.5, "float", "0.5", 0.5, true},
		{"float whole", float64(2), "float", "2.0", float64(2), true},
		{"float negative zero", math.Copysign(0, -1), "float", "-0.0", math.Copysign(0, -1), true},
		{"float NaN", math.NaN(), "float", "NAN", math.NaN(), true},
		{"float positive infinity", math.Inf(1), "float", "INFINITY", math.Inf(1), true},
		{"float negative infinity", math.Inf(-1), "float", "-INFINITY", math.Inf(-1), true},
		{"float large finite", math.MaxFloat64, "float", "1.7976931348623157e+308", math.MaxFloat64, true},
		{"int for float", int64(3), "float", "3.0", float64(3), true},
		{"string for float", "0.5", "float", "", nil, false},
		{"null float", nil, "float", "", nil, false},
		{"array for float", []any{1}, "float", "", nil, false},
		{"unsupported any", "abc", "any", "", nil, false},
		{"unsupported buffer", "abc", "buffer", "", nil, false},
		{"unsupported width dialect", float64(1), "long", "", nil, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			wire, lit, ok := cInputLiteral(tc.value, tc.dialect)
			if ok != tc.ok || lit != tc.lit {
				t.Fatalf("cInputLiteral(%#v, %q) = (%#v, %s, %v), want (%#v, %s, %v)",
					tc.value, tc.dialect, wire, lit, ok, tc.wire, tc.lit, tc.ok)
			}
			if tc.ok && !cSameWire(wire, tc.wire) {
				t.Fatalf("cInputLiteral(%#v, %q) wire = %#v, want %#v", tc.value, tc.dialect, wire, tc.wire)
			}
		})
	}
}

func TestCRecorderInputsAreValidatedAndConverted(t *testing.T) {
	plan := map[string]planEntry{
		"twice": {Path: "twice", Types: []string{"int"}, Returns: "int"},
		"echo":  {Path: "echo", Types: []string{"String"}, Returns: "int"},
		"pick":  {Path: "pick", Types: []string{"char"}, Returns: "char"},
		"flag":  {Path: "flag", Types: []string{"boolean"}, Returns: "boolean"},
		"half":  {Path: "half", Types: []string{"float"}, Returns: "float"},
		"other": {Path: "other", Types: []string{"int"}, Returns: "int"},
	}
	only := map[string]bool{"twice": true, "echo": true, "pick": true, "flag": true, "half": true}
	src := cRecorder(plan, false, only, []inputCall{
		{Fn: "twice", Args: []any{float64(123456789)}},
		{Fn: "twice", Args: []any{int64(math.MinInt64)}},
		{Fn: "twice", Args: []any{1.5}},
		{Fn: "twice", Args: []any{"abc"}},
		{Fn: "twice", Args: []any{float64(9223372036854775808)}},
		{Fn: "twice", Args: []any{}},
		{Fn: "echo", Args: []any{"a\x00b"}},
		{Fn: "echo", Args: []any{float64(5)}},
		{Fn: "pick", Args: []any{`\`}},
		{Fn: "pick", Args: []any{"\n"}},
		{Fn: "pick", Args: []any{""}},
		{Fn: "pick", Args: []any{"ab"}},
		{Fn: "pick", Args: []any{"😀"}},
		{Fn: "flag", Args: []any{true}},
		{Fn: "flag", Args: []any{float64(1)}},
		{Fn: "half", Args: []any{0.125}},
		{Fn: "half", Args: []any{float64(37)}},
		{Fn: "half", Args: []any{"0.5"}},
		{Fn: "other", Args: []any{float64(5)}},
		{Fn: "missing", Args: []any{float64(5)}},
	})
	for _, want := range []string{
		`twice(123456789L)`,
		`twice((-9223372036854775807L - 1L))`,
		`echo("a\000b")`,
		`pick('\\')`,
		`pick('\n')`,
		`flag(1)`,
		`half(0.125)`,
		`half(37.0)`,
		`"[123456789]"`,
		`"[-9223372036854775808]"`,
		`"[0.125]"`,
		`"[37]"`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("generated C lacks %q", want)
		}
	}
	for _, bad := range []string{
		`twice(1.5L)`, `twice(9223372036854775808L)`, `twice("abc")`, `twice()`,
		`echo(5L)`, `pick("")`, `pick("ab")`, `pick("😀")`, `pick()`,
		`flag(1L)`, `half("0.5")`, `other(`, `missing(`,
		`[9223372036854775808]`,
	} {
		if strings.Contains(src, bad) {
			t.Errorf("generated C contains rejected call %q", bad)
		}
	}
}

func TestCRecordInputsEndToEnd(t *testing.T) {
	for _, tc := range []struct {
		name    string
		file    string
		tool    string
		source  string
		strLine string
		strWant string
	}{
		{
			name: "C",
			file: "Calc.c",
			tool: "clang",
			source: `int twice(int n) { return n * 2; }
int length(const char *s) { int n = 0; while (s[n]) n++; return n; }
char pick(char c) { return c; }
_Bool flip(_Bool b) { return !b; }
double half(double x) { return x / 2.0; }
`,
			strLine: `{"fn":"length","args":["a\u0000b"]}`,
			strWant: `{"fn":"length","args":["a\u0000b"],"ok":1}`,
		},
		{
			name: "C++",
			file: "Calc.cpp",
			tool: "clang++",
			source: `#include <string>
int twice(int n) { return n * 2; }
int length(std::string s) { return (int)s.size(); }
char pick(char c) { return c; }
bool flip(bool b) { return !b; }
double half(double x) { return x / 2.0; }
`,
			strLine: `{"fn":"length","args":["a\nb"]}`,
			strWant: `{"fn":"length","args":["a\nb"],"ok":3}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := exec.LookPath(tc.tool); err != nil {
				t.Skipf("%s is not on PATH", tc.tool)
			}
			root := t.TempDir()
			unitPath := filepath.Join(root, "src", tc.file)
			if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(unitPath, []byte(tc.source), 0o644); err != nil {
				t.Fatal(err)
			}
			rep, err := analyze.Run(root)
			if err != nil {
				t.Fatal(err)
			}
			var unit analyze.Unit
			for _, u := range rep.Units {
				if u.ID == "src/"+tc.file {
					unit = u
				}
			}
			if unit.ID == "" {
				t.Fatalf("%s unit not analyzed; units = %+v", tc.name, rep.Units)
			}
			inputs := filepath.Join(root, "inputs.jsonl")
			raw := strings.Join([]string{
				`{"fn":"twice","args":[21]}`,
				`{"fn":"twice","args":[123456789]}`,
				`{"fn":"twice","args":[1.5]}`,
				`{"fn":"twice","args":["nope"]}`,
				`{"fn":"twice","args":[9223372036854775808]}`,
				`{"fn":"twice","args":[]}`,
				tc.strLine,
				`{"fn":"length","args":[5]}`,
				`{"fn":"pick","args":["\\"]}`,
				`{"fn":"pick","args":["\n"]}`,
				`{"fn":"pick","args":[""]}`,
				`{"fn":"pick","args":["ab"]}`,
				`{"fn":"pick","args":["😀"]}`,
				`{"fn":"flip","args":[true]}`,
				`{"fn":"flip","args":[1]}`,
				`{"fn":"half","args":[0.125]}`,
				`{"fn":"half","args":[37]}`,
				`{"fn":"half","args":["bad"]}`,
				`{"fn":"Nope","args":[1]}`,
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
				t.Fatalf("recording %s inputs: %v", tc.name, err)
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
				`{"fn":"twice","args":[123456789],"ok":246913578}`,
				tc.strWant,
				`{"fn":"pick","args":["\\"],"ok":92}`,
				`{"fn":"pick","args":["\n"],"ok":10}`,
				`{"fn":"flip","args":[true],"ok":false}`,
				`{"fn":"half","args":[0.125],"ok":0.0625}`,
				`{"fn":"half","args":[37],"ok":18.5}`,
			} {
				if !strings.Contains(cases, want) {
					t.Errorf("%s recording lacks %s", tc.name, want)
				}
			}
			for _, bad := range []string{
				`"fn":"twice","args":[1.5]`,
				`"fn":"twice","args":["nope"]`,
				`"fn":"twice","args":[9223372036854775808]`,
				`"fn":"twice","args":[]`,
				`"fn":"length","args":[5]`,
				`"fn":"pick","args":[""]`,
				`"fn":"pick","args":["ab"]`,
				`"fn":"pick","args":["😀"]`,
				`"fn":"flip","args":[1]`,
				`"fn":"half","args":["bad"]`,
				`"fn":"Nope"`,
			} {
				if strings.Contains(cases, bad) {
					t.Errorf("%s recording contains rejected input %s", tc.name, bad)
				}
			}
		})
	}
}
