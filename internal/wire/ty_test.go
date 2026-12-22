package wire

import "testing"

func TestSchemaExprMatchesUpstream(t *testing.T) {
	tests := []struct {
		name string
		ty   Ty
		want string
	}{
		{"i64", TyI64{Native: "int64"}, "wire::Schema::I64"},
		{"f64", TyF64{Native: "double"}, "wire::Schema::F64"},
		{"bool", TyBool{}, "wire::Schema::Bool"},
		{"str", TyStr{}, "wire::Schema::Str"},
		{"list", TyList{Item: TyStr{}, Native: "[]string"}, "wire::Schema::List(&wire::Schema::Str)"},
		{"java array", TyList{Item: TyI64{Native: "int"}, Native: "int[]", Array: true}, "wire::Schema::List(&wire::Schema::I64)"},
		{"map", TyMap{Value: TyF64{Native: "double"}, Native: "map[string]double"}, "wire::Schema::Map(&wire::Schema::F64)"},
		{"opt", TyOpt{Inner: TyI64{Native: "long"}, Native: "*int64"}, "wire::Schema::Opt(&wire::Schema::I64)"},
		{
			"struct",
			TyStruct{Name: "User", Fields: []TyField{
				{Name: "UserID", Key: "user_id", Ty: TyI64{Native: "int64"}},
				{Name: "Names", Key: "names", Ty: TyList{Item: TyStr{}}},
			}},
			`wire::Schema::Struct(&[("user_id", wire::Schema::I64), ("names", wire::Schema::List(&wire::Schema::Str))])`,
		},
		{"tuple", TyTuple{Items: []Ty{TyStr{}, TyI64{Native: "int64"}}}, "wire::Schema::Tuple(&[wire::Schema::Str, wire::Schema::I64])"},
		{"num", TyNum{}, "wire::Schema::Num"},
		{"str16", TyStr16{}, "wire::Schema::Str16"},
		{"opt js", TyOptJs{Inner: TyNum{}, Nullable: true, Undefinable: true}, "wire::Schema::OptJs(&wire::Schema::Num)"},
		{
			"obj",
			TyObj{Fields: []TyObjField{
				{Key: "a", Ty: TyStr16{}},
				{Key: "b", Ty: TyOptJs{Inner: TyNum{}, Undefinable: true}},
			}},
			`wire::Schema::Obj(&[("a", wire::Schema::Str16), ("b", wire::Schema::OptJs(&wire::Schema::Num))])`,
		},
		{"map16", TyMap16{Value: TyDyn{}}, "wire::Schema::Map16(&wire::Schema::Dyn)"},
		{"dyn", TyDyn{}, "wire::Schema::Dyn"},
		{"nil", nil, "wire::Schema::Dyn"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := SchemaExpr(tc.ty); got != tc.want {
				t.Fatalf("SchemaExpr = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSchemaExprEscapesKeys(t *testing.T) {
	ty := TyStruct{Fields: []TyField{{Key: "a\"b\nc", Ty: TyBool{}}}}
	const want = "wire::Schema::Struct(&[(\"a\\\"b\\nc\", wire::Schema::Bool)])"
	if got := SchemaExpr(ty); got != want {
		t.Fatalf("SchemaExpr = %q, want %q", got, want)
	}
}

func TestSchemaForAndInner(t *testing.T) {
	ty := TyObj{Fields: []TyObjField{
		{Key: "name", Ty: TyStr16{}},
		{Key: "count", Ty: TyOptJs{Inner: TyNum{}, Nullable: true}},
	}}
	schema := SchemaFor(ty)
	if schema.Kind != SchemaKindObj || len(schema.Fields) != 2 {
		t.Fatalf("SchemaFor(obj) = %#v", schema)
	}
	if schema.Fields[0].Key != "name" || schema.Fields[0].Schema.Kind != SchemaKindStr16 {
		t.Fatalf("first field = %#v", schema.Fields[0])
	}
	inner := schema.Fields[1].Schema
	if inner.Kind != SchemaKindOptJs || inner.Elem.Kind != SchemaKindNum {
		t.Fatalf("second field = %#v", inner)
	}
	if inner.Inner() != inner.Elem {
		t.Fatal("OptJs.Inner did not return its item schema")
	}
	if schema.Inner() != schema {
		t.Fatal("Obj.Inner should return the schema itself")
	}
	if (*Schema)(nil).Inner() != nil {
		t.Fatal("nil Schema.Inner should be nil")
	}
	if got := SchemaFor(TyList{Item: TyMap{Value: TyDyn{}}}).Elem.Kind; got != SchemaKindMap {
		t.Fatalf("List item kind = %d, want Map", got)
	}
}
