package wire

import (
	"fmt"
	"strings"
	"unicode"
)

// Ty is a source-language type carried by the binary wire. Its variants mirror rust-anything's
// src/wire.rs Ty enum. Native holds the type as the source spells it; it does not affect encoding.
type Ty interface {
	ty()
}

type TyI64 struct{ Native string }
type TyF64 struct{ Native string }
type TyBool struct{}
type TyStr struct{}

// TyList is a list or, when Array is set, a Java array.
type TyList struct {
	Item   Ty
	Native string
	Array  bool
}

type TyMap struct {
	Value  Ty
	Native string
}

// TyField is a struct field: its source name, its JSON key, and its wire type.
type TyField struct {
	Name string
	Key  string
	Ty   Ty
}

type TyStruct struct {
	Name   string
	Fields []TyField
}

type TyOpt struct {
	Inner  Ty
	Native string
}

type TyTuple struct{ Items []Ty }

// The following variants are JavaScript (TypeScript) values.
type TyNum struct{}
type TyStr16 struct{}

type TyOptJs struct {
	Inner       Ty
	Nullable    bool
	Undefinable bool
}

type TyObjField struct {
	Key string
	Ty  Ty
}

type TyObj struct{ Fields []TyObjField }

type TyMap16 struct{ Value Ty }

type TyDyn struct{}

func (TyI64) ty()    {}
func (TyF64) ty()    {}
func (TyBool) ty()   {}
func (TyStr) ty()    {}
func (TyList) ty()   {}
func (TyMap) ty()    {}
func (TyStruct) ty() {}
func (TyOpt) ty()    {}
func (TyTuple) ty()  {}
func (TyNum) ty()    {}
func (TyStr16) ty()  {}
func (TyOptJs) ty()  {}
func (TyObj) ty()    {}
func (TyMap16) ty()  {}
func (TyDyn) ty()    {}

// SchemaKind is one variant of the schema passed to ReadValue and WriteValue.
type SchemaKind uint8

const (
	SchemaKindI64 SchemaKind = iota
	SchemaKindF64
	SchemaKindBool
	SchemaKindStr
	SchemaKindList
	SchemaKindMap
	SchemaKindOpt
	SchemaKindStruct
	SchemaKindTuple
	SchemaKindNum
	SchemaKindStr16
	SchemaKindOptJs
	SchemaKindObj
	SchemaKindMap16
	SchemaKindDyn
)

// Schema describes a wire type for schema-driven conversion of JSON-shaped Go values. Elem is the
// item of List, Map, Opt, OptJs and Map16. Fields is used by Struct and Obj; Items by Tuple.
//
// Schema values are treated as immutable. SchemaField holds the JSON key and the field schema.
type Schema struct {
	Kind   SchemaKind
	Elem   *Schema
	Fields []SchemaField
	Items  []*Schema
}

// SchemaField is a keyed child schema of a Struct or Obj.
type SchemaField struct {
	Key    string
	Schema *Schema
}

// Inner returns the item schema of a list, map or option, or s itself for every other container,
// matching wire::Schema::inner in the Rust runtime.
func (s *Schema) Inner() *Schema {
	if s == nil {
		return nil
	}
	switch s.Kind {
	case SchemaKindList, SchemaKindMap, SchemaKindOpt, SchemaKindOptJs, SchemaKindMap16:
		return s.Elem
	default:
		return s
	}
}

// SchemaFor converts a source Ty into the static-style Schema used by ReadValue and WriteValue.
func SchemaFor(t Ty) *Schema {
	switch t := t.(type) {
	case nil:
		return &Schema{Kind: SchemaKindDyn}
	case TyI64:
		return &Schema{Kind: SchemaKindI64}
	case *TyI64:
		return &Schema{Kind: SchemaKindI64}
	case TyF64:
		return &Schema{Kind: SchemaKindF64}
	case *TyF64:
		return &Schema{Kind: SchemaKindF64}
	case TyBool:
		return &Schema{Kind: SchemaKindBool}
	case *TyBool:
		return &Schema{Kind: SchemaKindBool}
	case TyStr:
		return &Schema{Kind: SchemaKindStr}
	case *TyStr:
		return &Schema{Kind: SchemaKindStr}
	case TyList:
		return &Schema{Kind: SchemaKindList, Elem: SchemaFor(t.Item)}
	case *TyList:
		return &Schema{Kind: SchemaKindList, Elem: SchemaFor(t.Item)}
	case TyMap:
		return &Schema{Kind: SchemaKindMap, Elem: SchemaFor(t.Value)}
	case *TyMap:
		return &Schema{Kind: SchemaKindMap, Elem: SchemaFor(t.Value)}
	case TyStruct:
		out := &Schema{Kind: SchemaKindStruct, Fields: make([]SchemaField, 0, len(t.Fields))}
		for _, f := range t.Fields {
			out.Fields = append(out.Fields, SchemaField{Key: f.Key, Schema: SchemaFor(f.Ty)})
		}
		return out
	case *TyStruct:
		if t == nil {
			return &Schema{Kind: SchemaKindDyn}
		}
		return SchemaFor(*t)
	case TyOpt:
		return &Schema{Kind: SchemaKindOpt, Elem: SchemaFor(t.Inner)}
	case *TyOpt:
		return &Schema{Kind: SchemaKindOpt, Elem: SchemaFor(t.Inner)}
	case TyTuple:
		out := &Schema{Kind: SchemaKindTuple, Items: make([]*Schema, 0, len(t.Items))}
		for _, item := range t.Items {
			out.Items = append(out.Items, SchemaFor(item))
		}
		return out
	case *TyTuple:
		if t == nil {
			return &Schema{Kind: SchemaKindDyn}
		}
		return SchemaFor(*t)
	case TyNum:
		return &Schema{Kind: SchemaKindNum}
	case *TyNum:
		return &Schema{Kind: SchemaKindNum}
	case TyStr16:
		return &Schema{Kind: SchemaKindStr16}
	case *TyStr16:
		return &Schema{Kind: SchemaKindStr16}
	case TyOptJs:
		return &Schema{Kind: SchemaKindOptJs, Elem: SchemaFor(t.Inner)}
	case *TyOptJs:
		if t == nil {
			return &Schema{Kind: SchemaKindDyn}
		}
		return SchemaFor(*t)
	case TyObj:
		out := &Schema{Kind: SchemaKindObj, Fields: make([]SchemaField, 0, len(t.Fields))}
		for _, f := range t.Fields {
			out.Fields = append(out.Fields, SchemaField{Key: f.Key, Schema: SchemaFor(f.Ty)})
		}
		return out
	case *TyObj:
		if t == nil {
			return &Schema{Kind: SchemaKindDyn}
		}
		return SchemaFor(*t)
	case TyMap16:
		return &Schema{Kind: SchemaKindMap16, Elem: SchemaFor(t.Value)}
	case *TyMap16:
		return &Schema{Kind: SchemaKindMap16, Elem: SchemaFor(t.Value)}
	case TyDyn:
		return &Schema{Kind: SchemaKindDyn}
	case *TyDyn:
		return &Schema{Kind: SchemaKindDyn}
	default:
		return &Schema{Kind: SchemaKindDyn}
	}
}

// SchemaExpr returns the Rust wire::Schema constant expression for t, for read_value/write_value.
// It ports schema_expr from src/wire.rs. The expression uses the upstream wire::Schema names, not
// this package's Go names.
func SchemaExpr(t Ty) string {
	switch t := t.(type) {
	case nil:
		return "wire::Schema::Dyn"
	case TyI64, *TyI64:
		return "wire::Schema::I64"
	case TyF64, *TyF64:
		return "wire::Schema::F64"
	case TyBool, *TyBool:
		return "wire::Schema::Bool"
	case TyStr, *TyStr:
		return "wire::Schema::Str"
	case TyList:
		return "wire::Schema::List(&" + SchemaExpr(t.Item) + ")"
	case *TyList:
		if t == nil {
			return "wire::Schema::Dyn"
		}
		return "wire::Schema::List(&" + SchemaExpr(t.Item) + ")"
	case TyMap:
		return "wire::Schema::Map(&" + SchemaExpr(t.Value) + ")"
	case *TyMap:
		if t == nil {
			return "wire::Schema::Dyn"
		}
		return "wire::Schema::Map(&" + SchemaExpr(t.Value) + ")"
	case TyOpt:
		return "wire::Schema::Opt(&" + SchemaExpr(t.Inner) + ")"
	case *TyOpt:
		if t == nil {
			return "wire::Schema::Dyn"
		}
		return "wire::Schema::Opt(&" + SchemaExpr(t.Inner) + ")"
	case TyStruct:
		return "wire::Schema::Struct(&[" + schemaExprStructFields(t.Fields) + "])"
	case *TyStruct:
		if t == nil {
			return "wire::Schema::Dyn"
		}
		return "wire::Schema::Struct(&[" + schemaExprStructFields(t.Fields) + "])"
	case TyTuple:
		return "wire::Schema::Tuple(&[" + schemaExprItems(t.Items) + "])"
	case *TyTuple:
		if t == nil {
			return "wire::Schema::Dyn"
		}
		return "wire::Schema::Tuple(&[" + schemaExprItems(t.Items) + "])"
	case TyNum, *TyNum:
		return "wire::Schema::Num"
	case TyStr16, *TyStr16:
		return "wire::Schema::Str16"
	case TyOptJs:
		return "wire::Schema::OptJs(&" + SchemaExpr(t.Inner) + ")"
	case *TyOptJs:
		if t == nil {
			return "wire::Schema::Dyn"
		}
		return "wire::Schema::OptJs(&" + SchemaExpr(t.Inner) + ")"
	case TyObj:
		return "wire::Schema::Obj(&[" + schemaExprObjFields(t.Fields) + "])"
	case *TyObj:
		if t == nil {
			return "wire::Schema::Dyn"
		}
		return "wire::Schema::Obj(&[" + schemaExprObjFields(t.Fields) + "])"
	case TyMap16:
		return "wire::Schema::Map16(&" + SchemaExpr(t.Value) + ")"
	case *TyMap16:
		if t == nil {
			return "wire::Schema::Dyn"
		}
		return "wire::Schema::Map16(&" + SchemaExpr(t.Value) + ")"
	case TyDyn, *TyDyn:
		return "wire::Schema::Dyn"
	default:
		return "wire::Schema::Dyn"
	}
}

func schemaExprStructFields(fields []TyField) string {
	parts := make([]string, 0, len(fields))
	for _, f := range fields {
		parts = append(parts, "("+rustString(f.Key)+", "+SchemaExpr(f.Ty)+")")
	}
	return strings.Join(parts, ", ")
}

func schemaExprItems(items []Ty) string {
	parts := make([]string, 0, len(items))
	for _, item := range items {
		parts = append(parts, SchemaExpr(item))
	}
	return strings.Join(parts, ", ")
}

func schemaExprObjFields(fields []TyObjField) string {
	parts := make([]string, 0, len(fields))
	for _, f := range fields {
		parts = append(parts, "("+rustString(f.Key)+", "+SchemaExpr(f.Ty)+")")
	}
	return strings.Join(parts, ", ")
}

// rustString formats s as Rust's Debug formatting does for a string literal, close enough to the
// format!("{key:?}") used by schema_expr upstream.
func rustString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case 0:
			b.WriteString(`\0`)
		default:
			if r < 0x20 || r == 0x7f || !unicode.IsPrint(r) {
				fmt.Fprintf(&b, `\u{%x}`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}
