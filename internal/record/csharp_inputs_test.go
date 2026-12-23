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

func TestReadInputCallsParsesJSONLinesAndRejectsBadOnes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "inputs.jsonl")
	raw := "\n" +
		`{"fn":"Twice","args":[7]}` + "\n" +
		"   \n" +
		`{"fn":"Echo","args":["a\nb"]}` + "\n"
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	calls, err := readInputCalls(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[0].Fn != "Twice" || len(calls[0].Args) != 1 {
		t.Fatalf("calls = %+v, want the two non-blank lines", calls)
	}
	if n, ok := calls[0].Args[0].(float64); !ok || n != 7 {
		t.Fatalf("number = %#v, want JSON's float64 7", calls[0].Args[0])
	}
	if s, ok := calls[1].Args[0].(string); !ok || s != "a\nb" {
		t.Fatalf("string = %#v, want the decoded newline", calls[1].Args[0])
	}

	if err := os.WriteFile(path, []byte("{not json}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readInputCalls(path); err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("malformed JSON error = %v, want it to name %s", err, path)
	}
	if err := os.WriteFile(path, []byte(`{"args":[1]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readInputCalls(path); err == nil || !strings.Contains(err.Error(), "names no function") {
		t.Fatalf("missing fn error = %v, want a named-function complaint", err)
	}
}

func TestCSharpInputLiteralConvertsAndRejects(t *testing.T) {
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
		{"long min", float64(-9223372036854775808), "long", "(long)-9223372036854775808", int64(math.MinInt64), true},
		{"uint max", float64(4294967295), "uint", "(uint)4294967295", uint64(4294967295), true},
		{"uint negative", float64(-1), "uint", "", nil, false},
		{"uint out of range", float64(4294967296), "uint", "", nil, false},
		{"ulong wide", float64(1099511627776), "ulong", "(ulong)1099511627776", uint64(1099511627776), true},
		{"byte max", float64(255), "byte", "(byte)255", uint64(255), true},
		{"byte over", float64(256), "byte", "", nil, false},
		{"sbyte min", float64(-128), "sbyte", "(sbyte)-128", int64(-128), true},
		{"bool", true, "boolean", "true", true, true},
		{"null bool", nil, "boolean?", "null", nil, true},
		{"int for bool", float64(1), "boolean", "", nil, false},
		{"string", "a\"b", "String", `@"a""b"`, "a\"b", true},
		{"char", "é", "char", "'é'", "é", true},
		{"char backslash", `\`, "char", `'\\'`, `\`, true},
		{"char newline", "\n", "char", `'\n'`, "\n", true},
		{"char empty", "", "char", "", nil, false},
		{"char two runes", "ab", "char", "", nil, false},
		{"char emoji", "😀", "char", "", nil, false},
		{"float32", 0.5, "float32", "0.5f", 0.5, true},
		{"decimal", 12345.6789, "decimal", "12345.6789m", 12345.6789, true},
		{"decimal too large", 1e29, "decimal", "", nil, false},
		{"array for any", []any{1}, "any", "", nil, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			wire, lit, ok := csharpInputLiteral(tc.value, tc.dialect)
			if ok != tc.ok || lit != tc.lit || wire != tc.wire {
				t.Fatalf("csharpInputLiteral(%#v, %q) = (%#v, %s, %v), want (%#v, %s, %v)",
					tc.value, tc.dialect, wire, lit, ok, tc.wire, tc.lit, tc.ok)
			}
		})
	}
}

func TestCSharpRecorderInputsAreGeneratedWithConversionsAndOnly(t *testing.T) {
	plan := map[string]planEntry{
		"Twice": {Path: "Twice", Types: []string{"int"}, Returns: "int"},
		"Pick":  {Path: "Pick", Types: []string{"char"}, Returns: "char"},
		"Other": {Path: "Other", Types: []string{"int"}, Returns: "int"},
	}
	src := csharpRecorder(plan, "Calc", "Probe", map[string]bool{"Twice": true, "Pick": true}, []inputCall{
		{Fn: "Twice", Args: []any{float64(123456789)}},
		{Fn: "Twice", Args: []any{"abc"}},
		{Fn: "Twice", Args: []any{1.5}},
		{Fn: "Twice", Args: []any{}},
		{Fn: "Pick", Args: []any{`\`}},
		{Fn: "Other", Args: []any{float64(5)}},
		{Fn: "Missing", Args: []any{float64(5)}},
	})
	for _, want := range []string{`Calc.Twice(123456789)`, `@"[123456789]"`, `Calc.Pick('\\')`, `@"[""\\""]"`} {
		if !strings.Contains(src, want) {
			t.Errorf("generated C# lacks %q", want)
		}
	}
	for _, bad := range []string{"Calc.Twice(294)", "Calc.Other(", "Calc.Missing(", "Calc.Twice()"} {
		if strings.Contains(src, bad) {
			t.Errorf("generated C# contains rejected call %q", bad)
		}
	}
}

func TestCSharpRecordInputsEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("dotnet"); err != nil {
		t.Skip("dotnet is not on PATH")
	}
	root := t.TempDir()
	unitPath := filepath.Join(root, "src", "Calc.cs")
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		t.Fatal(err)
	}
	source := `using System;
namespace Probe {
public static class Calc {
    public static int Twice(int n) => n * 2;
    public static char Pick(char c) => c;
    public static string Echo(string s) => s;
    public static int Fail(int n) => throw new InvalidOperationException("bad " + n);
    public static ulong Wide(ulong n) => n;
}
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
		if u.ID == "src/Calc.cs" {
			unit = u
		}
	}
	if unit.ID == "" {
		t.Fatalf("C# unit not analyzed; units = %+v", rep.Units)
	}
	inputs := filepath.Join(root, "inputs.jsonl")
	raw := strings.Join([]string{
		`{"fn":"Twice","args":[21]}`,
		`{"fn":"Twice","args":[1.5]}`,
		`{"fn":"Twice","args":[9999999999]}`,
		`{"fn":"Pick","args":["\\"]}`,
		`{"fn":"Echo","args":["hi\n"]}`,
		`{"fn":"Fail","args":[3]}`,
		`{"fn":"Wide","args":[1099511627776]}`,
		`{"fn":"Nope","args":[1]}`,
		`{"fn":"Twice","args":[]}`,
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
		t.Fatalf("recording C# inputs: %v", err)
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
		`{"fn":"Twice","args":[21],"ok":42}`,
		`{"fn":"Pick","args":["\\"],"ok":"\\"}`,
		`{"fn":"Echo","args":["hi\n"],"ok":"hi\n"}`,
		`{"fn":"Fail","args":[3],"error":"InvalidOperationException: bad 3"}`,
		`{"fn":"Wide","args":[1099511627776],"ok":1099511627776}`,
	} {
		if !strings.Contains(cases, want) {
			t.Errorf("recording lacks %s", want)
		}
	}
	for _, bad := range []string{`"fn":"Nope"`, `"args":[1.5]`, `"args":[9999999999]`, `"args":[]`} {
		if strings.Contains(cases, bad) {
			t.Errorf("recording contains rejected input %s", bad)
		}
	}
}
