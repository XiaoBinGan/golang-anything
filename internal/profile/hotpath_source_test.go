package profile

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestInstrumentHotpathSourceKeepsLineNumbers(t *testing.T) {
	source := `use std::fmt;

pub fn words(s: String) -> Vec<String> {
    s.split(' ').map(norm).collect()
}

/// Lower case.
#[inline]
fn norm(w: &str) -> String {
    w.to_lowercase()
}

pub(crate) const fn limit() -> usize {
    3
}

#[hotpath::measure]
fn already() {}

pub trait Shape {
    fn area(&self) -> f64;
    fn twice(&self) -> f64 {
        self.area() * 2.0
    }
}

impl Counter {
    pub fn add(
        &mut self,
        by: [f64; 2],
    ) -> f64 {
        by[0]
    }
}

macro_rules! m {
    () => { fn hidden() {} };
}

#[cfg(test)]
mod tests {
    fn helper() {}
}
`
	out, lines := instrumentHotpathSource(source)
	if want := []int{3, 9, 28}; !reflect.DeepEqual(lines, want) {
		t.Fatalf("measured lines = %v, want %v\n%s", lines, want, out)
	}
	if got, want := strings.Count(out, "\n"), strings.Count(source, "\n"); got != want {
		t.Fatalf("line count changed from %d to %d", want, got)
	}
	for _, want := range []string{
		"#[hotpath::measure] pub fn words(",
		"    #[hotpath::measure] pub fn add(",
		"\npub(crate) const fn limit",
		"\n    fn twice(",
		"\n    fn helper(",
		"\nmacro_rules! m {",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("instrumented source missing %q:\n%s", want, out)
		}
	}
	back, name := uninstrumentHotpathSource(out, 9)
	if name != "norm" {
		t.Fatalf("function name = %q, want norm", name)
	}
	if !strings.Contains(back, "\n#[inline]\nfn norm(") {
		t.Fatalf("measure was not removed from line 9:\n%s", back)
	}
	if strings.Count(back, "\n") != strings.Count(source, "\n") {
		t.Fatalf("uninstrumented line count changed:\n%s", back)
	}
	if !strings.Contains(back, "\n#[hotpath::measure] pub fn words(") ||
		!strings.Contains(back, "    #[hotpath::measure] pub fn add(") {
		t.Fatalf("uninstrumenting one line must leave the others measured:\n%s", back)
	}
}

func TestHotpathFunctionShapeDetection(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lines []string
		want  bool
	}{
		{"no body", []string{"    fn area(&self) -> f64;"}, false},
		{"array parameter", []string{"fn f(", "    a: [u8; 4],", ") -> u8 {"}, true},
		{"brace in parameter type", []string{"fn f(v: [u8; 4]) -> u8 {"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := hotpathHasBody(tc.lines); got != tc.want {
				t.Fatalf("has_body = %v, want %v", got, tc.want)
			}
		})
	}
	for _, line := range []string{
		`pub(crate) async unsafe extern "C" fn run() {`,
		"default unsafe fn go() {",
		"    pub fn it(&self) {",
	} {
		if !hotpathIsFn(line) {
			t.Errorf("is_fn(%q) = false, want true", line)
		}
	}
	for _, line := range []string{"const fn x() {}", "fn_name();", "pub const X: u8 = 1;", "fn"} {
		if hotpathIsFn(line) {
			t.Errorf("is_fn(%q) = true, want false", line)
		}
	}
}

func TestHotpathMeasuredAlreadyOnlyLooksAtAdjacentAttributes(t *testing.T) {
	source := `#[inline]
#[hotpath::measure]
fn a() {}

#[inline]
// a note
fn b() {}

#[inline]

#[hotpath::measure]
fn c() {}
`
	out, lines := instrumentHotpathSource(source)
	if want := []int{7}; !reflect.DeepEqual(lines, want) {
		t.Fatalf("measured lines = %v, want %v:\n%s", lines, want, out)
	}
	if strings.Count(out, "#[hotpath::measure]") != 3 {
		t.Fatalf("each of a and c keeps its existing measure and only b is added:\n%s", out)
	}
	if !strings.Contains(out, "\n#[hotpath::measure] fn b()") {
		t.Fatalf("b should have been measured:\n%s", out)
	}
	if strings.Contains(out, "#[hotpath::measure] fn a()") {
		t.Fatalf("a already had an adjacent hotpath attribute:\n%s", out)
	}
}

func TestHotpathInstrumentSourcePreservesMissingTrailingNewlineAndCRLF(t *testing.T) {
	out, lines := instrumentHotpathSource("fn a() {}")
	if out != "#[hotpath::measure] fn a() {}" || !reflect.DeepEqual(lines, []int{1}) {
		t.Fatalf("out = %q, lines = %v", out, lines)
	}
	back, name := uninstrumentHotpathSource(out, 1)
	if back != "fn a() {}" || name != "a" {
		t.Fatalf("back = %q, name = %q", back, name)
	}
	crlf := "fn a() {\r\n}\r\n"
	out, lines = instrumentHotpathSource(crlf)
	if want := []int{1}; !reflect.DeepEqual(lines, want) {
		t.Fatalf("measured lines = %v, want %v", lines, want)
	}
	if !strings.HasSuffix(out, "\n") || strings.Contains(out, "\r") {
		t.Fatalf("Rust-style lines normalize CRLF and keep the trailing newline: %q", out)
	}
	if got := strings.Count(out, "\n"); got != 2 {
		t.Fatalf("line count = %d, want 2: %q", got, out)
	}
}

func TestHotpathLibModulesLeavesBindingsOutAndKeepsPort(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "glue.rs"), []byte("#[napi]\npub fn x() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "wire.rs"), []byte("pub fn y() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lib := "use napi_derive::napi;\n\n#[path = \"wire.rs\"]\npub mod wire;\nmod glue;\n"
	mods := hotpathLibModules(lib, dir)
	want := []string{"#[path = \"wire.rs\"]\nmod wire;\n", "mod port;\n"}
	if !reflect.DeepEqual(mods, want) {
		t.Fatalf("modules = %#v, want %#v", mods, want)
	}
	if got := hotpathLibModules("mod port;\nmod other;\n", t.TempDir()); len(got) != 2 || got[0] != "mod port;\n" || got[1] != "mod other;\n" {
		t.Fatalf("explicit port module must not be added twice: %#v", got)
	}
}

func TestHotpathTopLevelUsesCopiesWholeItemsAndSkipsRelativeOnes(t *testing.T) {
	port := "use std::collections::{\n    BTreeMap,\n    HashMap,\n};\npub use serde_json::Value;\nuse super::x;\nfn f() {\n    use std::fmt;\n}\nuse self::y;\nuse std::sync::Arc;"
	want := []string{
		"use std::collections::{\n    BTreeMap,\n    HashMap,\n};\n",
		"use serde_json::Value;\n",
		"use std::sync::Arc;\n",
	}
	if got := hotpathTopLevelUses(port); !reflect.DeepEqual(got, want) {
		t.Fatalf("uses = %#v, want %#v", got, want)
	}
}
