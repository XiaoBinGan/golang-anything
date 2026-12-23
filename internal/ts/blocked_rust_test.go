//go:build cgo

package ts

import (
	"strings"
	"testing"
)

func TestRustUnsupportedExportsAreBlocked(t *testing.T) {
	src := `pub struct Row { pub n: i64 }
pub fn first(xs: Vec<i64>) -> i64 { xs.len() as i64 }
pub fn build(n: i64) -> Row { Row { n } }
pub fn twice(n: i64) -> i64 { n * 2 }
pub fn echo(s: &str) -> String { s.to_string() }
pub fn pick(n: i64) -> Option<i64> { if n > 0 { Some(n) } else { None } }
impl Row { pub fn width(&self) -> i64 { self.n } }
`
	file, err := ParseSource([]byte(src), Rust, "m.rs")
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Fn{}
	for _, fn := range file.Fns {
		byName[fn.Name] = fn
	}
	for name, want := range map[string]string{
		"first": "parameter type",
		"build": "returns a type",
		"width": "takes &self",
	} {
		fn, ok := byName[name]
		if !ok {
			t.Fatalf("%s not found in %v", name, byName)
		}
		if fn.Blocked == "" || !strings.Contains(fn.Blocked, want) {
			t.Errorf("%s blocked = %q, want %q", name, fn.Blocked, want)
		}
	}
	for _, name := range []string{"twice", "echo", "pick"} {
		if fn, ok := byName[name]; !ok || fn.Blocked != "" {
			t.Errorf("%s should stay unblocked: %+v", name, fn)
		}
	}
}

func TestRustReturnShapesMatchRecorder(t *testing.T) {
	cases := []struct {
		typ string
		ok  bool
	}{
		{"Vec<i64>", true},
		{"Vec<Option<i64>>", false},
		{"Vec<Vec<i64>>", false},
		{"Vec<Vec<u8>>", true},
		{"Vec<i128>", true},
		{"Option<Vec<i64>>", true},
		{"Option<Result<i64, String>>", false},
		{"Result<Vec<i64>, String>", true},
		{"Result<Result<i64, String>, String>", false},
		{"&Vec<u8>", true},
		{"&String", true},
	}
	for _, c := range cases {
		if got := rustReturnPrintable(c.typ); got != c.ok {
			t.Errorf("rustReturnPrintable(%s) = %v, want %v", c.typ, got, c.ok)
		}
	}
}
