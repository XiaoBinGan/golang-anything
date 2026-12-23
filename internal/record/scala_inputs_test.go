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

func scalaSameWire(got, want any) bool {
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

func TestScalaInputLiteralConvertsAndRejects(t *testing.T) {
	tests := []struct {
		name    string
		value   any
		dialect string
		lit     string
		wire    any
		ok      bool
	}{
		{"json int", float64(123456789), "int", "123456789", int64(123456789), true},
		{"Scala Int spelling", float64(21), "Int", "21", int64(21), true},
		{"int fraction", 1.5, "int", "", nil, false},
		{"string for int", "abc", "int", "", nil, false},
		{"bool for int", true, "int", "", nil, false},
		{"null for int", nil, "int", "", nil, false},
		{"int out of range", float64(2147483648), "int", "", nil, false},
		{"int min", float64(math.MinInt32), "Int", "-2147483648", int64(math.MinInt32), true},
		{"long min", int64(math.MinInt64), "long", "Long.MinValue", int64(math.MinInt64), true},
		{"long max from int64", int64(math.MaxInt64), "Long", "9223372036854775807L", int64(math.MaxInt64), true},
		{"long wide from JSON", float64(1099511627776), "long", "1099511627776L", int64(1099511627776), true},
		{"long min from JSON", float64(-9223372036854775808), "long", "Long.MinValue", int64(math.MinInt64), true},
		{"long over", float64(9223372036854775808), "long", "", nil, false},
		{"short min", float64(-32768), "short", "(-32768).toShort", int64(-32768), true},
		{"short Scala spelling", float64(12), "Short", "(12).toShort", int64(12), true},
		{"short over", float64(32768), "short", "", nil, false},
		{"byte min", float64(-128), "byte", "(-128).toByte", int64(-128), true},
		{"byte Scala spelling", float64(127), "Byte", "(127).toByte", int64(127), true},
		{"byte over", float64(128), "byte", "", nil, false},
		{"byte fraction", 1.5, "byte", "", nil, false},
		{"bool", true, "boolean", "true", true, true},
		{"Scala Boolean spelling", false, "Boolean", "false", false, true},
		{"null bool", nil, "boolean", "", nil, false},
		{"int for bool", float64(1), "boolean", "", nil, false},
		{"string", "a\"b\n", "String", `"a\"b\n"`, "a\"b\n", true},
		{"string NUL", "a\x00b", "String", `"a\u0000b"`, "a\x00b", true},
		{"string line separator", "a\u2028b", "String", `"a\u2028b"`, "a\u2028b", true},
		{"null string", nil, "String", "", nil, false},
		{"char", "é", "char", "'é'", "é", true},
		{"char Scala spelling", "Z", "Char", "'Z'", "Z", true},
		{"char backslash", `\`, "Char", `'\\'`, `\`, true},
		{"char quote", "'", "char", `'\''`, "'", true},
		{"char newline", "\n", "char", `'\n'`, "\n", true},
		{"char NUL", "\x00", "char", `'\u0000'`, "\x00", true},
		{"char empty", "", "char", "", nil, false},
		{"char two runes", "ab", "char", "", nil, false},
		{"char emoji above BMP", "😀", "Char", "", nil, false},
		{"double", 0.5, "float", "0.5", 0.5, true},
		{"double Scala spelling", float64(2), "Double", "2.0", float64(2), true},
		{"double negative zero", math.Copysign(0, -1), "float", "-0.0", math.Copysign(0, -1), true},
		{"double huge", 1.5e308, "float", "1.5e+308", 1.5e308, true},
		{"double NaN", math.NaN(), "float", "Double.NaN", math.NaN(), true},
		{"double positive infinity", math.Inf(1), "float", "Double.PositiveInfinity", math.Inf(1), true},
		{"double negative infinity", math.Inf(-1), "float", "Double.NegativeInfinity", math.Inf(-1), true},
		{"float32 rounds", 0.1, "Float", "0.1f", float64(float32(0.1)), true},
		{"float32 half", 0.5, "float32", "0.5f", 0.5, true},
		{"float32 whole", float64(2), "float32", "2.0f", float64(2), true},
		{"float32 negative zero", math.Copysign(0, -1), "float32", "-0.0f", math.Copysign(0, -1), true},
		{"float32 overflow", 1e300, "float32", "Float.PositiveInfinity", math.Inf(1), true},
		{"float32 negative overflow", -1e300, "float32", "Float.NegativeInfinity", math.Inf(-1), true},
		{"float32 underflow", 1e-300, "float32", "0.0f", float64(0), true},
		{"float32 NaN", math.NaN(), "float32", "Float.NaN", math.NaN(), true},
		{"string for float", "0.5", "float", "", nil, false},
		{"array for float", []any{1}, "float", "", nil, false},
		{"any null", nil, "any", "null", nil, true},
		{"any string", "hello", "Any", `"hello"`, "hello", true},
		{"any number", float64(2.5), "any", "2.5", 2.5, true},
		{"any int64", int64(7), "any", "7", int64(7), true},
		{"any wide int64", int64(math.MaxInt64), "any", "9223372036854775807L", int64(math.MaxInt64), true},
		{"any bool", true, "any", "true", true, true},
		{"array for any", []any{1}, "any", "", nil, false},
		{"unsupported decimal", 1.5, "decimal", "", nil, false},
		{"unsupported list", []any{1}, "List[Int]", "", nil, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			wire, lit, ok := scalaInputLiteral(tc.value, tc.dialect)
			if ok != tc.ok || lit != tc.lit {
				t.Fatalf("scalaInputLiteral(%#v, %q) = (%#v, %s, %v), want (%#v, %s, %v)",
					tc.value, tc.dialect, wire, lit, ok, tc.wire, tc.lit, tc.ok)
			}
			if tc.ok && !scalaSameWire(wire, tc.wire) {
				t.Fatalf("scalaInputLiteral(%#v, %q) wire = %#v, want %#v", tc.value, tc.dialect, wire, tc.wire)
			}
		})
	}
}

func TestScalaRecorderInputsAreValidatedAndConverted(t *testing.T) {
	plan := map[string]planEntry{
		"twice":  {Path: "Calc.twice", Types: []string{"int"}, Raw: []string{"Int"}, Returns: "int"},
		"pick":   {Path: "Calc.pick", Types: []string{"any"}, Raw: []string{"Char"}, Returns: "char"},
		"echo":   {Path: "Calc.echo", Types: []string{"String"}, Raw: []string{"String"}, Returns: "String"},
		"wide":   {Path: "Calc.wide", Types: []string{"long"}, Raw: []string{"Long"}, Returns: "long"},
		"narrow": {Path: "Calc.narrow", Types: []string{"any"}, Raw: []string{"Short"}, Returns: "Short"},
		"tiny":   {Path: "Calc.tiny", Types: []string{"any"}, Raw: []string{"Byte"}, Returns: "Byte"},
		"half":   {Path: "Calc.half", Types: []string{"float"}, Raw: []string{"Double"}, Returns: "Double"},
		"scale":  {Path: "Calc.scale", Types: []string{"any"}, Raw: []string{"Float"}, Returns: "Float"},
		"other":  {Path: "Calc.other", Types: []string{"int"}, Raw: []string{"Int"}, Returns: "Int"},
	}
	only := map[string]bool{"twice": true, "pick": true, "echo": true, "wide": true,
		"narrow": true, "tiny": true, "half": true, "scale": true}
	src := scalaRecorderSource(plan, only, false, []inputCall{
		{Fn: "twice", Args: []any{float64(123456789)}},
		{Fn: "twice", Args: []any{"abc"}},
		{Fn: "twice", Args: []any{1.5}},
		{Fn: "twice", Args: []any{float64(2147483648)}},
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
		{Fn: "narrow", Args: []any{float64(-32768)}},
		{Fn: "narrow", Args: []any{float64(32768)}},
		{Fn: "tiny", Args: []any{float64(127)}},
		{Fn: "tiny", Args: []any{float64(128)}},
		{Fn: "half", Args: []any{0.5}},
		{Fn: "half", Args: []any{float64(2)}},
		{Fn: "scale", Args: []any{0.1}},
		{Fn: "scale", Args: []any{1e300}},
		{Fn: "other", Args: []any{float64(5)}},
		{Fn: "missing", Args: []any{float64(5)}},
	})
	for _, want := range []string{
		`Calc.twice(123456789)`,
		`Calc.pick('\\')`,
		`Calc.pick('\n')`,
		`Calc.pick('\u0000')`,
		`Calc.echo("a\u0000b")`,
		`Calc.echo("a\nb")`,
		`Calc.wide(Long.MinValue)`,
		`Calc.narrow((-32768).toShort)`,
		`Calc.tiny((127).toByte)`,
		`Calc.half(0.5)`,
		`Calc.half(2.0)`,
		`Calc.scale(0.1f)`,
		`Calc.scale(Float.PositiveInfinity)`,
		`[123456789]`,
		`[-32768]`,
		`[127]`,
		`[0.10000000149011612]`,
		`[{\"$number\":\"Infinity\"}]`,
		`[\"a\\nb\"]`,
		`[\"a\\u0000b\"]`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("generated Scala lacks %q", want)
		}
	}
	for _, bad := range []string{
		`Calc.twice(1.5)`, `Calc.twice(2147483648)`, `Calc.twice("abc")`, `Calc.twice()`,
		`Calc.pick("")`, `Calc.pick("😀")`, `Calc.pick("ab")`, `Calc.pick()`,
		`Calc.narrow(32768)`, `Calc.tiny(128)`, `Calc.other(`, `Calc.missing(`,
		`[2147483648]`, `[32768]`, `[128]`,
	} {
		if strings.Contains(src, bad) {
			t.Errorf("generated Scala contains rejected call %q", bad)
		}
	}
}

func TestScalaAnswersSourceConvertsSuppliedScalars(t *testing.T) {
	if _, err := exec.LookPath("scala-cli"); err != nil {
		t.Skip("scala-cli is not installed")
	}
	dir := t.TempDir()
	unit := filepath.Join(dir, "Calc.scala")
	source := `object Calc:
  def pick(c: Char): Char = c
  def narrow(n: Short): Int = n.toInt
  def tiny(n: Byte): Int = n.toInt
  def scale(x: Float): Float = x * 2
  def widen(n: Long): Long = n
  def echo(s: String): String = s
  def half(x: Double): Double = x / 2
  def flip(b: Boolean): Boolean = !b
`
	if err := os.WriteFile(unit, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out.jsonl")
	script := filepath.Join(dir, "answers.scala")
	src := ScalaAnswersSource([]ScalaCall{
		{Fn: "pick", Path: "Calc.pick", Args: []any{"\n"}, Types: []string{"Char"}},
		{Fn: "narrow", Path: "Calc.narrow", Args: []any{float64(-32768)}, Types: []string{"Short"}},
		{Fn: "narrowBad", Path: "Calc.narrow", Args: []any{float64(32768)}, Types: []string{"Short"}},
		{Fn: "tiny", Path: "Calc.tiny", Args: []any{float64(127)}, Types: []string{"Byte"}},
		{Fn: "scale", Path: "Calc.scale", Args: []any{0.1}, Types: []string{"Float"}},
		{Fn: "widen", Path: "Calc.widen", Args: []any{int64(math.MinInt64)}, Types: []string{"Long"}},
		{Fn: "echo", Path: "Calc.echo", Args: []any{"a\x00b\n"}, Types: []string{"String"}},
		{Fn: "half", Path: "Calc.half", Args: []any{0.5}, Types: []string{"Double"}},
		{Fn: "flip", Path: "Calc.flip", Args: []any{true}, Types: []string{"Boolean"}},
	})
	if err := os.WriteFile(script, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("scala-cli", "run", "--server=false", script, unit, "--", out)
	cmd.Env = append(os.Environ(), ScalaEnv()...)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("scala-cli: %v\n%s", err, b)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	got := string(raw)
	for _, want := range []string{
		`"fn":"pick","args":["\n"],"ok":"\n"`,
		`"fn":"narrow","args":[-32768],"ok":-32768}`,
		`"fn":"tiny","args":[127],"ok":127}`,
		`"fn":"scale","args":[0.10000000149011612],"ok":0.2}`,
		`"fn":"widen","args":[-9223372036854775808],"ok":-9223372036854775808}`,
		`"fn":"echo","args":["a\u0000b\n"],"ok":"a\u0000b\n"}`,
		`"fn":"half","args":[0.5],"ok":0.25}`,
		`"fn":"flip","args":[true],"ok":false}`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("Scala answers lack %q\noutput:\n%s", want, got)
		}
	}
	if strings.Contains(got, `"fn":"narrowBad"`) || strings.Contains(got, `"args":[32768]`) {
		t.Errorf("Scala answers contain rejected input:\n%s", got)
	}
}

func TestScalaRecordInputsEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("scala-cli"); err != nil {
		t.Skip("scala-cli is not installed")
	}
	root := t.TempDir()
	unitPath := filepath.Join(root, "src", "Calc.scala")
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		t.Fatal(err)
	}
	source := `object Calc:
  def twice(n: Int): Int = n * 2
  def length(s: String): Int = s.length
  def widen(n: Long): Long = n
  def half(x: Double): Double = x / 2
  def flip(b: Boolean): Boolean = !b
`
	if err := os.WriteFile(unitPath, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	param := func(name, typ string) ts.Param { return ts.Param{Name: name, Type: typ} }
	unit := analyze.Unit{ID: "src/Calc.scala", Files: []string{"src/Calc.scala"}, Exports: []analyze.Export{
		{Name: "twice", Method: true, Receiver: "Calc", Params: []ts.Param{param("n", "Int")}, Returns: "Int"},
		{Name: "length", Method: true, Receiver: "Calc", Params: []ts.Param{param("s", "String")}, Returns: "Int"},
		{Name: "widen", Method: true, Receiver: "Calc", Params: []ts.Param{param("n", "Long")}, Returns: "Long"},
		{Name: "half", Method: true, Receiver: "Calc", Params: []ts.Param{param("x", "Double")}, Returns: "Double"},
		{Name: "flip", Method: true, Receiver: "Calc", Params: []ts.Param{param("b", "Boolean")}, Returns: "Boolean"},
	}}
	inputs := filepath.Join(root, "inputs.jsonl")
	raw := strings.Join([]string{
		`{"fn":"twice","args":[21]}`,
		`{"fn":"twice","args":[1.5]}`,
		`{"fn":"twice","args":[2147483648]}`,
		`{"fn":"twice","args":["abc"]}`,
		`{"fn":"length","args":["hi\n"]}`,
		`{"fn":"length","args":["a\u0000b"]}`,
		`{"fn":"length","args":["quote \" and \\ slash"]}`,
		`{"fn":"length","args":["😀"]}`,
		`{"fn":"widen","args":[-9223372036854775808]}`,
		`{"fn":"widen","args":[1099511627776]}`,
		`{"fn":"widen","args":[1.5]}`,
		`{"fn":"half","args":[0.5]}`,
		`{"fn":"half","args":[2]}`,
		`{"fn":"half","args":["0.5"]}`,
		`{"fn":"flip","args":[true]}`,
		`{"fn":"flip","args":[1]}`,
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
		t.Fatalf("recording Scala inputs: %v", err)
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
		`{"fn":"length","args":["hi\n"],"ok":3}`,
		`{"fn":"length","args":["a\u0000b"],"ok":3}`,
		`{"fn":"length","args":["quote \" and \\ slash"],"ok":19}`,
		`{"fn":"length","args":["😀"],"ok":2}`,
		`{"fn":"widen","args":[-9223372036854775808],"ok":-9223372036854775808}`,
		`{"fn":"widen","args":[1099511627776],"ok":1099511627776}`,
		`{"fn":"half","args":[0.5],"ok":0.25}`,
		`{"fn":"half","args":[2],"ok":1.0}`,
		`{"fn":"flip","args":[true],"ok":false}`,
	} {
		if !strings.Contains(cases, want) {
			t.Errorf("recorded Scala cases lack %q\ncases:\n%s", want, cases)
		}
	}
	for _, bad := range []string{
		`{"fn":"twice","args":[1.5]`,
		`{"fn":"twice","args":[2147483648]`,
		`{"fn":"twice","args":["abc"]`,
		`{"fn":"twice","args":[]`,
		`{"fn":"widen","args":[1.5]`,
		`{"fn":"half","args":["0.5"]`,
		`{"fn":"flip","args":[1]`,
		`"fn":"nope"`,
	} {
		if strings.Contains(cases, bad) {
			t.Errorf("recorded Scala cases contain rejected input %q", bad)
		}
	}
}
