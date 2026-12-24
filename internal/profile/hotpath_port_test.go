package profile

import (
	"reflect"
	"testing"
)

func TestParseHotpathPortReadsGeneratedFunctionsAndClasses(t *testing.T) {
	source := `/// Port of ` + "`add`" + `
pub fn add(a: i64, b: Option<&str>) -> i64 {
    a
}

/// Port of ` + "`obj.parse_http_2_xml`" + `
pub async fn parse_http_2_xml(
    input: &str,
    mut out: String,
) -> Result<Vec<String>, String> {
    Ok(Vec::new())
}

pub fn r#type(r#match: String) -> bool {
    true
}

/// Port of class ` + "`Counter`" + `
pub struct Counter {
    n: i64,
}

impl Counter {
    /// Port of ` + "`Counter.new`" + `
    pub fn new(n: i64) -> Result<Self, String> {
        Ok(Self { n })
    }

    /// Port of ` + "`Counter.bump`" + `
    pub fn bump(&mut self, by: [f64; 2]) -> f64 {
        by[0]
    }

    pub async fn reset(&mut self) {}
}

pub struct NotAClass {
    value: i64,
}
`
	api := parseHotpathPort(source)
	if len(api.Functions) != 3 {
		t.Fatalf("functions = %+v, want 3", api.Functions)
	}
	add := api.Functions[0]
	if add.JSName != "add" || add.RustName != "add" || add.Async || add.Fallible ||
		!reflect.DeepEqual(add.Params, []hotpathPortParam{{Name: "a", Type: "i64"}, {Name: "b", Type: "Option<&str>"}}) ||
		add.Ret != "i64" {
		t.Fatalf("add = %+v", add)
	}
	parse := api.Functions[1]
	if parse.JSName != "parse_http_2_xml" || !parse.Async || !parse.Fallible || parse.Ret != "Vec<String>" {
		t.Fatalf("parse = %+v", parse)
	}
	// A multi-line signature joins with spaces exactly as upstream does; the mutable binding is
	// stripped from the parameter name.
	if !reflect.DeepEqual(parse.Params, []hotpathPortParam{{Name: "input", Type: "&str"}, {Name: "out", Type: "String"}}) {
		t.Fatalf("parse params = %+v", parse.Params)
	}
	raw := api.Functions[2]
	if raw.JSName != "type" || raw.RustName != "r#type" {
		t.Fatalf("raw identifier = %+v", raw)
	}
	if len(api.Classes) != 1 {
		t.Fatalf("classes = %+v, want only the documented class with a constructor", api.Classes)
	}
	c := api.Classes[0]
	if c.JSName != "Counter" || c.RustName != "Counter" || c.Constructor.RustName != "new" || !c.Constructor.Fallible {
		t.Fatalf("class = %+v", c)
	}
	if len(c.Methods) != 2 || c.Methods[0].JSName != "bump" || c.Methods[1].JSName != "reset" {
		t.Fatalf("methods = %+v", c.Methods)
	}
	if c.Methods[0].RustName != "bump" || c.Methods[1].RustName != "reset" || !c.Methods[1].Async {
		t.Fatalf("methods = %+v", c.Methods)
	}
}

func TestParseHotpathPortFallsBackToCamelCaseAndSkipsUnnamedClasses(t *testing.T) {
	api := parseHotpathPort(`pub fn parse_http_2_xml() -> usize { 1 }
pub fn name_() {}
pub fn r#match_all() {}

pub struct Hidden {
    n: i64,
}
impl Hidden {
    pub fn new() -> Self { Self { n: 0 } }
}
`)
	if len(api.Functions) != 3 {
		t.Fatalf("functions = %+v", api.Functions)
	}
	got := []string{api.Functions[0].JSName, api.Functions[1].JSName, api.Functions[2].JSName}
	want := []string{"parseHttp2Xml", "name", "matchAll"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("JS names = %v, want %v", got, want)
	}
	if len(api.Classes) != 0 {
		t.Fatalf("undocumented classes = %+v, want none", api.Classes)
	}
}

func TestHotpathPythonWireAndDirectTypes(t *testing.T) {
	for _, tc := range []struct {
		ty   string
		wire hotpathWireKind
	}{
		{"String", hotpathWireNative},
		{" &mut String ", hotpathWireNative},
		{"Option<f64>", hotpathWireNative},
		{"Vec<u16>", hotpathWireUnits},
		{"Vec<u8>", hotpathWireJSON},
		{"Option<Vec<String>>", hotpathWireJSON},
	} {
		if got := hotpathWire(tc.ty); got != tc.wire {
			t.Errorf("hotpathWire(%q) = %v, want %v", tc.ty, got, tc.wire)
		}
	}
	for _, ty := range []string{
		"String", "Option<HashMap<String, Value>>", "Vec<u8>", "serde_json::Value",
		"std::path::PathBuf", "crate::pynum::Num", "Vec<Option<i64>>",
	} {
		if !hotpathPythonDirect(ty) {
			t.Errorf("hotpathPythonDirect(%q) = false, want true", ty)
		}
	}
	for _, ty := range []string{"MyType", "Vec<u64>", "Vec<MyType>", "HashMap<String, RegExp>"} {
		if hotpathPythonDirect(ty) {
			t.Errorf("hotpathPythonDirect(%q) = true, want false", ty)
		}
	}
}
