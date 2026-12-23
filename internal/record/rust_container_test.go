package record

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRustLiteralSpellsContainersAndReferences(t *testing.T) {
	bytes := []any{int64(104), int64(105)}
	cases := []struct {
		v             any
		dialect, raw  string
		lit, jsonWant string
	}{
		{bytes, "bytes", "&[u8]", "&[104_u8, 105_u8]", "[104,105]"},
		{bytes, "bytes", "Vec<u8>", "vec![104_u8, 105_u8]", "[104,105]"},
		{bytes, "bytes", "&Vec<u8>", "&vec![104_u8, 105_u8]", "[104,105]"},
		{"hi", "String", "&String", `&"hi".to_string()`, `"hi"`},
		{nil, "String", "&String", `&String::new()`, `null`},
		{int64(7), "long", "i128", "7_i128", "7"},
		{int64(7), "long", "u128", "7_u128", "7"},
	}
	for _, c := range cases {
		lit, gotJSON, err := rustLiteral(c.v, c.dialect, c.raw)
		if err != nil {
			t.Errorf("rustLiteral(%v, %s, %s): %v", c.v, c.dialect, c.raw, err)
			continue
		}
		if lit != c.lit || gotJSON != c.jsonWant {
			t.Errorf("rustLiteral(%v, %s, %s) = (%q, %q), want (%q, %q)",
				c.v, c.dialect, c.raw, lit, gotJSON, c.lit, c.jsonWant)
		}
	}
	if _, _, err := rustLiteral([]any{int64(256)}, "bytes", "&[u8]"); err == nil {
		t.Error("a byte above 255 must be refused, not written as a u8 literal")
	}
	if _, _, err := rustLiteral(int64(-1), "long", "u128"); err == nil {
		t.Error("-1 must be refused as u128")
	}
	for _, typ := range []string{"i128", "u128"} {
		if got := dialectType(typ); got != "long" {
			t.Errorf("dialectType(%s) = %q, want long", typ, got)
		}
	}
}

func TestRustReturnKindListsAndNesting(t *testing.T) {
	cases := []struct{ in, ok, err string }{
		{"Vec<i64>", "list:i64", ""},
		{"Vec<String>", "list:string", ""},
		{"Vec<bool>", "list:bool", ""},
		{"Vec<f64>", "list:f64", ""},
		{"Vec<char>", "list:char", ""},
		{"Vec<Vec<u8>>", "list:bytes", ""},
		{"Result<Vec<i64>, String>", "list:i64", "result"},
		{"Option<Vec<i64>>", "option:list:i64", ""},
		{"&Vec<u8>", "bytes", ""},
		{"&String", "string", ""},
		{"Vec<Option<i64>>", "unknown", ""},
		{"Vec<Vec<i64>>", "unknown", ""},
		{"Vec<Result<i64, String>>", "unknown", ""},
		{"Option<Result<i64, String>>", "unknown", ""},
	}
	for _, c := range cases {
		ok, errKind := rustReturnKind(c.in)
		if ok != c.ok || errKind != c.err {
			t.Errorf("rustReturnKind(%s) = (%q, %q), want (%q, %q)", c.in, ok, errKind, c.ok, c.err)
		}
	}
}

// TestRustRecordContainersEndToEnd compiles and runs a recorder over the containers the analyzer offers.
// Before this, Vec returns called helpers that were never emitted and byte arguments were always slices.
func TestRustRecordContainersEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("rustc"); err != nil {
		t.Skip("no rustc on this machine")
	}
	dir := t.TempDir()
	unit := `pub fn evens(n: i64) -> Vec<i64> {
    let k = n.clamp(0, 8) as usize;
    (0..k).filter(|x| x % 2 == 0).map(|x| x as i64).collect()
}
pub fn words(n: i64) -> Vec<String> {
    let k = n.clamp(0, 4) as usize;
    (0..k).map(|x| format!("w{}", x)).collect()
}
pub fn flags(n: i64) -> Vec<bool> {
    let k = n.clamp(0, 4) as usize;
    (0..k).map(|x| x % 2 == 0).collect()
}
pub fn ratios(n: i64) -> Vec<f64> {
    let k = n.clamp(0, 4) as usize;
    (0..k).map(|x| x as f64 / 2.0).collect()
}
pub fn specials() -> Vec<f64> {
    vec![f64::NAN, f64::INFINITY, f64::NEG_INFINITY, -0.0]
}
pub fn chars(s: &str) -> Vec<char> {
    s.chars().collect()
}
pub fn nested(n: i64) -> Vec<Vec<u8>> {
    vec![vec![n.clamp(0, 255) as u8, 255]]
}
pub fn optional(n: i64) -> Option<Vec<i64>> {
    if n > 0 { Some(vec![n]) } else { None }
}
pub fn checked(n: i64) -> Result<Vec<i64>, String> {
    if n < 0 { Err(format!("neg {}", n)) } else { Ok(vec![n]) }
}
pub fn bytes_ref(data: &[u8]) -> Vec<u8> {
    data.to_vec()
}
pub fn bytes_owned(data: Vec<u8>) -> Vec<u8> {
    data
}
pub fn bytes_vec_ref(data: &Vec<u8>) -> u64 {
    data.len() as u64
}
pub fn label(name: &String) -> String {
    name.clone()
}
pub fn wide(n: i128) -> i128 {
    n
}
pub fn uwide(n: u128) -> u128 {
    n
}
`
	if err := writeFile(filepath.Join(dir, "lib.rs"), unit); err != nil {
		t.Fatal(err)
	}
	plan := map[string]planEntry{
		"evens":         {Path: "evens", Types: []string{"long"}, Raw: []string{"i64"}, RawReturns: "Vec<i64>"},
		"words":         {Path: "words", Types: []string{"long"}, Raw: []string{"i64"}, RawReturns: "Vec<String>"},
		"flags":         {Path: "flags", Types: []string{"long"}, Raw: []string{"i64"}, RawReturns: "Vec<bool>"},
		"ratios":        {Path: "ratios", Types: []string{"long"}, Raw: []string{"i64"}, RawReturns: "Vec<f64>"},
		"specials":      {Path: "specials", Types: []string{}, Raw: []string{}, RawReturns: "Vec<f64>"},
		"chars":         {Path: "chars", Types: []string{"String"}, Raw: []string{"&str"}, RawReturns: "Vec<char>"},
		"nested":        {Path: "nested", Types: []string{"long"}, Raw: []string{"i64"}, RawReturns: "Vec<Vec<u8>>"},
		"optional":      {Path: "optional", Types: []string{"long"}, Raw: []string{"i64"}, RawReturns: "Option<Vec<i64>>"},
		"checked":       {Path: "checked", Types: []string{"long"}, Raw: []string{"i64"}, RawReturns: "Result<Vec<i64>, String>"},
		"bytes_ref":     {Path: "bytes_ref", Types: []string{"bytes"}, Raw: []string{"&[u8]"}, RawReturns: "Vec<u8>"},
		"bytes_owned":   {Path: "bytes_owned", Types: []string{"bytes"}, Raw: []string{"Vec<u8>"}, RawReturns: "Vec<u8>"},
		"bytes_vec_ref": {Path: "bytes_vec_ref", Types: []string{"bytes"}, Raw: []string{"&Vec<u8>"}, RawReturns: "u64"},
		"label":         {Path: "label", Types: []string{"String"}, Raw: []string{"&String"}, RawReturns: "String"},
		"wide":          {Path: "wide", Types: []string{"long"}, Raw: []string{"i128"}, RawReturns: "i128"},
		"uwide":         {Path: "uwide", Types: []string{"long"}, Raw: []string{"u128"}, RawReturns: "u128"},
	}
	body, err := rustRecorder(plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	src := fmt.Sprintf("#[path = %q]\nmod unit;\n\n%s", filepath.ToSlash(filepath.Join(dir, "lib.rs")), body)
	if err := writeFile(filepath.Join(dir, "record.rs"), src); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "recorder")
	out, err := exec.Command("rustc", "--edition", "2021", "-A", "warnings", "-o", bin, filepath.Join(dir, "record.rs")).CombinedOutput()
	if err != nil {
		t.Fatalf("rustc: %v\n%s", err, out)
	}
	got, err := exec.Command(bin).Output()
	if err != nil {
		t.Fatalf("running the recorder: %v", err)
	}
	seen := map[string]int{}
	for _, line := range strings.Split(strings.TrimSpace(string(got)), "\n") {
		if line == "" {
			continue
		}
		if !json.Valid([]byte(line)) {
			t.Fatalf("recorder wrote invalid JSON: %q", line)
		}
		var row struct {
			Fn string `json:"fn"`
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatalf("decoding %q: %v", line, err)
		}
		seen[row.Fn]++
	}
	for name := range plan {
		if seen[name] == 0 {
			t.Errorf("%s recorded no cases", name)
		}
	}
}
