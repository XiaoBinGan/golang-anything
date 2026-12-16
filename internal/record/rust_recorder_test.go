package record

import (
	"math"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestRustReturnKindSplitsResultAndOption(t *testing.T) {
	cases := []struct{ in, ok, err string }{
		{"bool", "bool", ""},
		{"String", "string", ""},
		{"&str", "string", ""},
		{"i64", "i64", ""},
		{"usize", "i64", ""},
		{"f64", "f64", ""},
		{"()", "unit", ""},
		{"Result<bool, String>", "bool", "result"},
		{"Result<i64, crate::FormatError>", "i64", "result"},
		{"Option<u32>", "option:i64", ""},
		{"Option<&str>", "option:string", ""},
		{"Vec<u8>", "bytes", ""},
		{"Vec<i64>", "list:i64", ""},
		{"Vec<Vec<u8>>", "list:bytes", ""},
		{"Row", "unknown", ""},
	}
	for _, c := range cases {
		ok, err := rustReturnKind(c.in)
		if ok != c.ok || err != c.err {
			t.Errorf("%s: got (%q, %q), want (%q, %q)", c.in, ok, err, c.ok, c.err)
		}
	}
}

func TestRustLiteralKeepsTheSourcesOwnTypes(t *testing.T) {
	// `&str` and `String` are one dialect and two literals: the first version wrote `"x"` for both and rustc
	// answered E0308 on every case of a `String` parameter.
	lit, json, err := rustLiteral("hi", "String", "&str")
	if err != nil || lit != `"hi"` || json != `"hi"` {
		t.Errorf("&str: %q %q %v", lit, json, err)
	}
	lit, _, err = rustLiteral("hi", "String", "String")
	if err != nil || lit != `"hi".to_string()` {
		t.Errorf("String: %q %v", lit, err)
	}
	// A width suffix is what makes a literal compile: `7` is not a `u8` parameter.
	if lit, _, _ = rustLiteral(int64(7), "int", "u8"); lit != "7_u8" {
		t.Errorf("u8 literal: %q", lit)
	}
	if lit, _, _ = rustLiteral(int64(7), "long", "i64"); lit != "7_i64" {
		t.Errorf("i64 literal: %q", lit)
	}
	// A quoted character, and the escape that keeps one a character.
	if lit, _, _ = rustLiteral("'", "char", "char"); lit != `'\''` {
		t.Errorf("char literal: %q", lit)
	}
}

func TestRustRecorderSkipsWhatItCannotPrint(t *testing.T) {
	plan := map[string]planEntry{
		"free":     {Path: "free", Types: []string{"String"}, Raw: []string{"&str"}, Returns: "bool", RawReturns: "bool"},
		"method":   {Path: "Row.width", Types: []string{}, Raw: []string{"self"}, Returns: "int", RawReturns: "usize"},
		"structed": {Path: "build", Types: []string{}, Raw: []string{}, Returns: "any", RawReturns: "Row"},
	}
	src, err := rustRecorder(plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	// A `&self` method and a struct-returning function are named on stderr, where the case file cannot see them.
	if !strings.Contains(src, "eprintln!(\"note: method takes &self") {
		t.Error("a &self method should be reported, not silently dropped")
	}
	if !strings.Contains(src, "eprintln!(\"note: structed returns Row") {
		t.Error("an unprintable return type should be reported")
	}
	if strings.Contains(src, "unit::Row::width") {
		t.Error("a &self method must not be called: no receiver exists")
	}
	if !strings.Contains(src, "unit::free(") {
		t.Error("the free function should be called")
	}
}

// TestRustRecordEndToEnd runs the real toolchain, and skips where there is none: CI has no rustc, and a test that
// fails there would be a test that lies about this repository.
func TestRustRecordEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("rustc"); err != nil {
		t.Skip("no rustc on this machine")
	}
	dir := t.TempDir()
	unit := `pub fn notice(name: &str) -> bool {
    name == "README.md"
}

pub fn parse(value: &str) -> Result<i64, String> {
    let n: i64 = value.parse().unwrap();
    Ok(n)
}
`
	if err := writeFile(dir+"/lib.rs", unit); err != nil {
		t.Fatal(err)
	}
	plan := map[string]planEntry{
		"notice": {Path: "notice", Types: []string{"String"}, Raw: []string{"&str"}, Returns: "boolean", RawReturns: "bool"},
		"parse":  {Path: "parse", Types: []string{"String"}, Raw: []string{"&str"}, Returns: "long", RawReturns: "Result<i64, String>"},
	}
	body, err := rustRecorder(plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	src := "#[path = \"" + dir + "/lib.rs\"]\nmod unit;\n\n" + body
	if err := writeFile(dir+"/record.rs", src); err != nil {
		t.Fatal(err)
	}
	bin := dir + "/recorder"
	out, err := exec.Command("rustc", "--edition", "2021", "-A", "warnings", "-o", bin, dir+"/record.rs").CombinedOutput()
	if err != nil {
		t.Fatalf("rustc: %v\n%s", err, out)
	}
	got, err := exec.Command(bin).Output()
	if err != nil {
		t.Fatalf("running the recorder: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(got)), "\n")
	if len(lines) < 2 {
		t.Fatalf("expected cases, got %q", got)
	}
	for _, line := range lines {
		if strings.HasPrefix(line, "note:") {
			t.Fatalf("a note leaked into the case file: %q", line)
		}
		if !strings.HasPrefix(line, `{"fn":`) {
			t.Fatalf("not a case line: %q", line)
		}
	}
	// The generated inputs come from the shared value pool, so the exact strings are not this test's business:
	// what matters is that real answers came back and no note leaked into the case file.
	if !strings.Contains(string(got), `"ok":`) {
		t.Error("no case carried an answer")
	}
}

func writeFile(path, body string) error {
	return os.WriteFile(path, []byte(body), 0o644)
}

func TestRustRecorderOnlyFiltersPlanAndExtras(t *testing.T) {
	plan := map[string]planEntry{
		"twice":  {Path: "twice", Types: []string{"long"}, Raw: []string{"i64"}, Returns: "int", RawReturns: "i64"},
		"triple": {Path: "triple", Types: []string{"long"}, Raw: []string{"i64"}, Returns: "int", RawReturns: "i64"},
	}
	src, err := rustRecorder(plan, map[string]bool{"twice": true}, []inputCall{
		{Fn: "twice", Args: []any{int64(5)}},
		{Fn: "triple", Args: []any{int64(5)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(src, `"twice"`) {
		t.Errorf("twice is missing from the Rust harness:\n%s", src)
	}
	if strings.Contains(src, `"triple"`) {
		t.Errorf("--only twice still emitted a triple call:\n%s", src)
	}
}

func TestRustLiteralWritesNaNAndInfinity(t *testing.T) {
	cases := []struct {
		v       float64
		lit, js string
	}{
		{math.NaN(), "f64::NAN", `{"$number":"NaN"}`},
		{math.Inf(1), "f64::INFINITY", `{"$number":"Infinity"}`},
		{math.Inf(-1), "f64::NEG_INFINITY", `{"$number":"-Infinity"}`},
		{2.0, "2.0_f64", "2.0"},
	}
	for _, c := range cases {
		lit, js, err := rustLiteral(c.v, "float", "f64")
		if err != nil {
			t.Fatalf("rustLiteral(%v): %v", c.v, err)
		}
		if lit != c.lit || js != c.js {
			t.Errorf("rustLiteral(%v) = (%s, %s), want (%s, %s)", c.v, lit, js, c.lit, c.js)
		}
	}
}

func TestRustLiteralRefusesValuesOutsideTheRawWidth(t *testing.T) {
	if _, _, err := rustLiteral(int64(-1), "int", "u8"); err == nil {
		t.Error("-1 as u8 must be refused, not written as -1_u8")
	}
	if _, _, err := rustLiteral(int64(1000000), "int", "i8"); err == nil {
		t.Error("1000000 as i8 must be refused")
	}
	lit, js, err := rustLiteral(int64(7), "int", "u32")
	if err != nil || lit != "7_u32" || js != "7" {
		t.Errorf("rustLiteral(7, u32) = (%s, %s, %v)", lit, js, err)
	}
	if kind, _ := rustReturnKind("char"); kind != "char" {
		t.Errorf("rustReturnKind(char) = %q, want char", kind)
	}
}
