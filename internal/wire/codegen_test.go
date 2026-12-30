package wire

import (
	"strings"
	"testing"
)

func TestRustReadFitsPortTypes(t *testing.T) {
	stringsTy := TyList{Item: TyStr{}}
	if got, ok := RustRead(stringsTy, "Vec<String>", "S"); !ok || got != "r.list(|r| r.string())?" {
		t.Fatalf("RustRead(Vec<String>) = %q, %v", got, ok)
	}
	boxed := TyOpt{Inner: TyI64{Native: "int"}, Native: "Integer"}
	if got, ok := RustRead(boxed, "i64", "S"); !ok || got != "r.required(|r| r.i64())?" {
		t.Fatalf("RustRead(required i64) = %q, %v", got, ok)
	}
	if got, ok := RustRead(boxed, "Option<i64>", "S"); !ok || got != "r.opt(|r| r.i64())?" {
		t.Fatalf("RustRead(Option<i64>) = %q, %v", got, ok)
	}
	if got, ok := RustRead(stringsTy, "serde_json::Value", "S"); !ok || got != "wire::read_value(r, &S)?" {
		t.Fatalf("RustRead(Value) = %q, %v", got, ok)
	}
	// A port type that does not fit the wire type keeps the JSON bridge.
	if got, ok := RustRead(stringsTy, "Vec<i64>", "S"); ok {
		t.Fatalf("RustRead(Vec<i64>) = %q, want no fit", got)
	}

	for _, tc := range []struct {
		name string
		ty   Ty
		rust string
		want string
	}{
		{"i64", TyI64{}, "i64", "r.i64()?"},
		{"f64", TyF64{}, "f64", "r.f64()?"},
		{"bool", TyBool{}, "bool", "r.bool()?"},
		{"str", TyStr{}, "String", "r.string()?"},
		{"num f64", TyNum{}, "f64", "r.f64()?"},
		{"str16 String", TyStr16{}, "String", "r.string16()?"},
		{"str16 units", TyStr16{}, "Vec<u16>", "r.units()?"},
		{"map", TyMap{Value: TyStr{}}, "HashMap<String, String>", "r.map(|r| r.string())?.into_iter().collect()"},
		{"map std", TyMap{Value: TyI64{}}, "std::collections::BTreeMap<String, i64>", "r.map(|r| r.i64())?.into_iter().collect()"},
		{"map16", TyMap16{Value: TyI64{}}, "std::collections::BTreeMap<String, i64>", "r.map16(|r| r.i64())?.into_iter().collect()"},
		{"optjs", TyOptJs{Inner: TyNum{}}, "Option<f64>", "r.opt_js(|r| r.f64())?"},
		{"optjs required", TyOptJs{Inner: TyNum{}}, "f64", "r.required_js(|r| r.f64())?"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := RustRead(tc.ty, tc.rust, "S")
			if !ok || got != tc.want {
				t.Fatalf("RustRead = %q, %v; want %q", got, ok, tc.want)
			}
		})
	}

	// Pointer spellings are accepted the same as value spellings.
	ptrList := &TyList{Item: &TyStr{}}
	if got, ok := RustRead(ptrList, "Vec<String>", "S"); !ok || got != "r.list(|r| r.string())?" {
		t.Fatalf("RustRead(pointer Ty) = %q, %v", got, ok)
	}
}

func TestRustReadDyn(t *testing.T) {
	if got, ok := RustRead(TyDyn{}, "Option<Value>", "S"); !ok || got != "wire::read_dyn_opt(r)?" {
		t.Fatalf("RustRead(Option<Value>) = %q, %v", got, ok)
	}
	if got, ok := RustRead(TyDyn{}, "Option<serde_json::Value>", "S"); !ok || got != "wire::read_dyn_opt(r)?" {
		t.Fatalf("RustRead(Option<serde_json::Value>) = %q, %v", got, ok)
	}
	for _, tc := range []struct {
		spelled string
		want    string
	}{
		{"f64", "wire::read_dyn_f64(r)?"},
		{"std::primitive::f64", "wire::read_dyn_f64(r)?"},
		{"core::primitive::f64", "wire::read_dyn_f64(r)?"},
		{"f32", "wire::read_dyn_f32(r)?"},
		{"std::primitive::f32", "wire::read_dyn_f32(r)?"},
		{"core::primitive::f32", "wire::read_dyn_f32(r)?"},
	} {
		got, ok := RustRead(TyDyn{}, tc.spelled, "S")
		if !ok || got != tc.want {
			t.Fatalf("RustRead(%s) = %q, %v; want %q", tc.spelled, got, ok, tc.want)
		}
	}
	// Each helper reads tag 4's bits; any other value keeps serde's own message.
	for _, helper := range []string{
		"pub fn read_dyn_f64(r: &mut Reader) -> Result<f64, String> {",
		"pub fn read_dyn_f32(r: &mut Reader) -> Result<f32, String> {",
		"pub fn read_dyn_opt(r: &mut Reader) -> Result<Option<Value>, String> {",
	} {
		if !strings.Contains(WIRE_RS, helper) {
			t.Errorf("WIRE_RS lost %s", helper)
		}
	}
	// A Value port still reads the tagged value; a String port falls back to serde.
	if got, ok := RustRead(TyDyn{}, "Value", "S"); !ok || got != "wire::read_value(r, &S)?" {
		t.Fatalf("RustRead(Dyn, Value) = %q, %v", got, ok)
	}
	if got, ok := RustRead(TyDyn{}, "String", "S"); !ok || !strings.Contains(got, "from_value") {
		t.Fatalf("RustRead(Dyn, String) = %q, %v", got, ok)
	}
}

func TestRustWriteFitsPortTypes(t *testing.T) {
	floats := TyList{Item: TyF64{Native: "double"}}
	if got, ok := RustWrite(floats, "Vec<f64>", "out", "S", 0); !ok ||
		got != "w.tag(1); w.count(out.len()); for x0 in out.iter() { w.f64(*x0); }" {
		t.Fatalf("RustWrite(Vec<f64>) = %q, %v", got, ok)
	}

	for _, tc := range []struct {
		name string
		ty   Ty
		rust string
		expr string
		want string
	}{
		{"i64", TyI64{}, "i64", "out", "w.i64(*out);"},
		{"f64", TyF64{}, "f64", "out", "w.f64(*out);"},
		{"bool", TyBool{}, "bool", "out", "w.bool(*out);"},
		{"str", TyStr{}, "String", "out", "w.string(out);"},
		{"num f64", TyNum{}, "f64", "out", "w.f64(*out);"},
		{"str16 String", TyStr16{}, "String", "out", "w.string16(out);"},
		{"str16 units", TyStr16{}, "Vec<u16>", "out", "w.units(out);"},
		{"opt Option", TyOpt{Inner: TyI64{}}, "Option<i64>", "out", "match out { Some(x0) => { w.tag(1); w.i64(*x0); } None => w.tag(0) }"},
		{"opt required", TyOpt{Inner: TyI64{}}, "i64", "out", "w.tag(1); w.i64(*out);"},
		{"map", TyMap{Value: TyI64{}}, "std::collections::HashMap<String, i64>", "out", "w.tag(1); w.count(out.len()); for (k0, x0) in out.iter() { w.string(k0); w.i64(*x0); }"},
		{"map16", TyMap16{Value: TyStr{}}, "IndexMap<String, String>", "out", "w.tag(1); w.count(out.len()); for (k0, x0) in out.iter() { w.string16(k0); w.string(x0); }"},
		{"optjs Option undefined", TyOptJs{Inner: TyI64{}, Undefinable: true}, "Option<i64>", "out", "match out { Some(x0) => { w.tag(1); w.i64(*x0); } None => w.tag(0) }"},
		{"optjs Option null", TyOptJs{Inner: TyI64{}, Nullable: true}, "Option<i64>", "out", "match out { Some(x0) => { w.tag(1); w.i64(*x0); } None => w.tag(2) }"},
		{"optjs required", TyOptJs{Inner: TyI64{}}, "i64", "out", "w.tag(1); w.i64(*out);"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := RustWrite(tc.ty, tc.rust, tc.expr, "S", 0)
			if !ok || got != tc.want {
				t.Fatalf("RustWrite = %q, %v; want %q", got, ok, tc.want)
			}
		})
	}

	// A receiver starting with & is parenthesized.
	if got, ok := RustWrite(TyList{Item: TyI64{}}, "Vec<i64>", "&out", "S", 0); !ok ||
		got != "w.tag(1); w.count((&out).len()); for x0 in (&out).iter() { w.i64(*x0); }" {
		t.Fatalf("RustWrite(&out) = %q, %v", got, ok)
	}
	// Non-fitting port types keep the JSON bridge.
	if got, ok := RustWrite(TyList{Item: TyStr{}}, "Vec<i64>", "out", "S", 0); ok {
		t.Fatalf("RustWrite(Vec<i64>) = %q, want no fit", got)
	}
	// Pointer spellings are accepted the same as value spellings.
	if got, ok := RustWrite(&TyList{Item: &TyI64{}}, "Vec<i64>", "out", "S", 0); !ok ||
		got != "w.tag(1); w.count(out.len()); for x0 in out.iter() { w.i64(*x0); }" {
		t.Fatalf("RustWrite(pointer Ty) = %q, %v", got, ok)
	}
}

func TestRustWriteDynKeepsScalarFloatBits(t *testing.T) {
	for _, tc := range []struct {
		spelled string
		want    string
	}{
		{"f64", "w.tag(4); w.f64(*out);"},
		{"std::primitive::f64", "w.tag(4); w.f64(*out);"},
		{"core::primitive::f64", "w.tag(4); w.f64(*out);"},
		{"f32", "w.tag(4); w.f64(f64::from(*out));"},
		{"std::primitive::f32", "w.tag(4); w.f64(f64::from(*out));"},
		{"core::primitive::f32", "w.tag(4); w.f64(f64::from(*out));"},
	} {
		got, ok := RustWrite(TyDyn{}, tc.spelled, "out", "S", 0)
		if !ok || got != tc.want {
			t.Fatalf("RustWrite(%s) = %q, %v; want %q", tc.spelled, got, ok, tc.want)
		}
	}
	got, ok := RustWrite(TyDyn{}, "Value", "out", "S", 0)
	if !ok || got != "wire::write_value(w, out, &S)?;" {
		t.Fatalf("RustWrite(Dyn, Value) = %q, %v", got, ok)
	}
	got, ok = RustWrite(TyDyn{}, "String", "out", "S", 0)
	if !ok || !strings.Contains(got, "wire::write_dyn") || !strings.Contains(got, "to_value") {
		t.Fatalf("RustWrite(Dyn, String) = %q, %v", got, ok)
	}
}

func TestRustCodegenCustomTypes(t *testing.T) {
	stringsTy := TyList{Item: TyStr{}}
	for _, custom := range []string{"KeyValue", "Vec<MyValue>", "Option<ValueWrapper>"} {
		if got, ok := RustRead(stringsTy, custom, "S"); ok {
			t.Errorf("RustRead(%s) = %q, want no fit", custom, got)
		}
		if got, ok := RustWrite(stringsTy, custom, "out", "S", 0); ok {
			t.Errorf("RustWrite(%s) = %q, want no fit", custom, got)
		}
	}
	if got, ok := RustRead(stringsTy, "HashMap<String, Value>", "S"); !ok || !strings.Contains(got, "wire::read_value") {
		t.Errorf("RustRead(HashMap with Value) = %q, %v", got, ok)
	}
	if got, ok := RustWrite(stringsTy, "HashMap<String, serde_json::Value>", "out", "S", 0); !ok || !strings.Contains(got, "wire::write_value") {
		t.Errorf("RustWrite(HashMap with Value) = %q, %v", got, ok)
	}
	for _, customFloat := range []string{"my_mod::f64", "my_mod::f32"} {
		if got, ok := RustRead(TyDyn{}, customFloat, "S"); !ok || !strings.Contains(got, "wire::read_dyn") || strings.Contains(got, "read_dyn_f64") || strings.Contains(got, "read_dyn_f32") {
			t.Errorf("RustRead(%s) = %q, %v", customFloat, got, ok)
		}
		if got, ok := RustWrite(TyDyn{}, customFloat, "out", "S", 0); !ok || !strings.Contains(got, "wire::write_dyn") || strings.Contains(got, "w.f64(") {
			t.Errorf("RustWrite(%s) = %q, %v", customFloat, got, ok)
		}
	}
}

func TestSchemaRef(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"S", "&S"},
		{"schema_0", "&schema_0"},
		{"S.inner()", "S.inner()"},
		{"wire::Schema::Dyn", "&wire::Schema::Dyn"},
		{"&S", "&&S"},
	} {
		if got := SchemaRef(tc.in); got != tc.want {
			t.Errorf("SchemaRef(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestRustReadArgs(t *testing.T) {
	params := []TyParam{{Name: "d", Ty: TyDyn{}}, {Name: "n", Ty: TyI64{}}}
	ports := []PortParam{{Name: "v", Rust: "Value"}, {Name: "n", Rust: "i64"}}
	var statics strings.Builder
	got, ok := RustReadArgs(params, ports, "schema", &statics)
	if !ok {
		t.Fatal("RustReadArgs did not fit")
	}
	want := "        let v: Value = wire::read_value(r, &schema_0)?;\n" +
		"        let n: i64 = r.i64()?;\n"
	if got != want {
		t.Fatalf("RustReadArgs =\n%q\nwant\n%q", got, want)
	}
	if statics.String() != "static schema_0: wire::Schema = wire::Schema::Dyn;\n" {
		t.Fatalf("statics = %q", statics.String())
	}

	// A schema used inside a nested reader is declared too.
	statics.Reset()
	got, ok = RustReadArgs(
		[]TyParam{{Name: "xs", Ty: TyList{Item: TyDyn{}}}},
		[]PortParam{{Name: "xs", Rust: "Vec<Value>"}},
		"schema", &statics,
	)
	if !ok || got != "        let xs: Vec<Value> = r.list(|r| wire::read_value(r, schema_0.inner()))?;\n" {
		t.Fatalf("nested RustReadArgs = %q, %v", got, ok)
	}
	if statics.String() != "static schema_0: wire::Schema = wire::Schema::List(&wire::Schema::Dyn);\n" {
		t.Fatalf("nested statics = %q", statics.String())
	}

	// Zips params with portParams and stops at the shorter list.
	statics.Reset()
	got, ok = RustReadArgs(
		[]TyParam{{Name: "a", Ty: TyStr{}}, {Name: "b", Ty: TyI64{}}},
		[]PortParam{{Name: "a", Rust: "String"}},
		"S", &statics,
	)
	if !ok || got != "        let a: String = r.string()?;\n" || statics.Len() != 0 {
		t.Fatalf("zip RustReadArgs = %q, %v, statics %q", got, ok, statics.String())
	}

	// A non-fitting argument fails; a nil statics builder does not panic.
	if got, ok := RustReadArgs(
		[]TyParam{{Name: "a", Ty: TyStr{}}},
		[]PortParam{{Name: "a", Rust: "i64"}},
		"S", nil,
	); ok || got != "" {
		t.Fatalf("failing RustReadArgs = %q, %v", got, ok)
	}
	if _, ok := RustReadArgs(
		[]TyParam{{Name: "a", Ty: TyDyn{}}},
		[]PortParam{{Name: "a", Rust: "Value"}},
		"S", nil,
	); !ok {
		t.Fatal("RustReadArgs with nil statics did not fit")
	}
}

func TestWireRSOnlyJSCratesGetJSONTextAndDate(t *testing.T) {
	js := WireRS(true)
	other := WireRS(false)
	if js != WIRE_RS+WIRE_JSON_TEXT_RS || other != WIRE_RS+WIRE_NO_JSON_TEXT_RS {
		t.Fatal("WireRS did not append the matching tail")
	}
	for _, want := range []string{
		"const JSON_TEXT: bool = true;",
		"disable_recursion_limit",
		"fn iso_date(",
		"fn date_time(",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("JS WireRS lost %q", want)
		}
	}
	if !strings.Contains(other, "const JSON_TEXT: bool = false;") {
		t.Error("non-JS WireRS lost JSON_TEXT = false")
	}
	if strings.Contains(other, "disable_recursion_limit") {
		t.Error("non-JS WireRS mentions disable_recursion_limit")
	}
	if strings.Contains(other, "fn iso_date(") {
		t.Error("non-JS WireRS contains iso_date")
	}
	if !strings.Contains(other, `Err("TypeError: unknown value tag 9".to_string())`) {
		t.Error("non-JS WireRS lost the unknown tag 9 error")
	}
	if strings.Contains(WIRE_RS, "disable_recursion_limit") {
		t.Error("WIRE_RS base mentions disable_recursion_limit")
	}
	for _, helper := range []string{
		"pub enum Schema",
		"pub struct Reader<'a>",
		"pub struct Writer(pub Vec<u8>);",
		"fn read_value(r: &mut Reader, schema: &Schema) -> Result<Value, String>",
		"fn write_value(w: &mut Writer, v: &Value, schema: &Schema) -> Result<(), String>",
		"pub fn read_dyn(r: &mut Reader) -> Result<Value, String>",
		"pub fn write_dyn(w: &mut Writer, v: &Value)",
		"pub fn write_dyn_plain(w: &mut Writer, v: &Value)",
		"pub const MISMATCH: &str = \"TypeError: the port returned \";",
	} {
		if !strings.Contains(WIRE_RS, helper) {
			t.Errorf("WIRE_RS lost %q", helper)
		}
	}
}

func TestWireTemplateBoundsI64FloatsAndFieldIndex(t *testing.T) {
	if !strings.Contains(WIRE_RS, "f >= (i64::MIN as f64)") ||
		!strings.Contains(WIRE_RS, "f < 9_223_372_036_854_775_808.0") {
		t.Error("WIRE_RS must bound f64 to i64's range before casting")
	}
	if !strings.Contains(WIRE_RS, "if index < 255") {
		t.Error("WIRE_RS must reserve tag 255 as the unknown-field sentinel")
	}
}
