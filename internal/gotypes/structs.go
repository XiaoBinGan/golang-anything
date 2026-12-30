// Package gotypes holds the bounded Go type shapes that cross the JSON bridge. The analyzer, the
// recorder and the scaffold all read the same declaration rules here, so a type one stage accepts
// cannot become a later stage's surprise.
package gotypes

import (
	"go/ast"
	"go/token"
	"go/types"
	"reflect"
	"strconv"
	"strings"
)

// Field is one exported field of a supported struct. JSONName is the name encoding/json writes:
// the field name, or the name part of a `json:"name"` tag. Field tags with options are refused.
type Field struct {
	Name     string `json:"name"`
	JSONName string `json:"json"`
	Type     string `json:"type"`
}

// Struct is one exported, non-generic, package-defined struct.
type Struct struct {
	Name   string  `json:"name"`
	Fields []Field `json:"fields"`
}

// Set is the struct declarations one Go source file makes available to its exported functions.
// Issues holds the first reason a declaration of that name stays outside the bounded chunk.
type Set struct {
	Structs map[string]Struct
	Issues  map[string]string
}

// Supports reports whether name is a declared struct this file can carry.
func (s Set) Supports(name string) bool {
	_, ok := s.Structs[name]
	return ok
}

// Issue returns why a struct declaration is refused, or "" when the name is not a refused struct.
func (s Set) Issue(name string) string {
	return s.Issues[name]
}

// ParseStructs reads the exported struct declarations in one file. The supported shape is
// deliberately small: direct exported fields whose types are predeclared int, int64, uint8, byte,
// string or bool, or up to two collection layers made of scalar slices and string-keyed maps.
// Renamed JSON tags are preserved; embedded and named-scalar fields, deeper collections, nested
// byte slices, fixed arrays, options such as omitempty/string, json:"-", unexported fields,
// duplicates, generics, aliases and custom codecs stay blocked.
func ParseStructs(file *ast.File) Set {
	if file == nil {
		return Set{Structs: map[string]Struct{}, Issues: map[string]string{}}
	}
	return parseStructs([]*ast.File{file})
}

// PackageStructs reads the exported struct declarations across every file of one Go package. A
// codec method declared on a type in a sibling file blocks that type just as one in its own file
// does, so the analyzer, recorder and scaffold agree on which declarations the package provides.
func PackageStructs(files []*ast.File) Set {
	return parseStructs(files)
}

func parseStructs(files []*ast.File) Set {
	out := Set{Structs: map[string]Struct{}, Issues: map[string]string{}}
	custom := CodecTypes(files)
	for _, file := range files {
		if file == nil {
			continue
		}
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.TYPE {
				continue
			}
			for _, item := range gen.Specs {
				spec, ok := item.(*ast.TypeSpec)
				if !ok || spec.Assign.IsValid() || !ast.IsExported(spec.Name.Name) {
					continue
				}
				st, ok := unparen(spec.Type).(*ast.StructType)
				if !ok {
					continue
				}
				name := spec.Name.Name
				if isReservedPortName(name) {
					out.Issues[name] = "struct " + name + " collides with a fixed identifier in the generated Go port"
					continue
				}
				if spec.TypeParams != nil && len(spec.TypeParams.List) > 0 {
					out.Issues[name] = "struct " + name + " is generic: P0 carries concrete structs only"
					continue
				}
				if custom[name] {
					out.Issues[name] = "struct " + name + " declares a custom JSON/text codec: its wire shape is not the plain struct"
					continue
				}
				fields, issue := structFields(name, st)
				if issue != "" {
					out.Issues[name] = issue
					continue
				}
				out.Structs[name] = Struct{Name: name, Fields: fields}
			}
		}
	}
	return out
}

// CodecTypes reports every receiver type in these files that declares MarshalJSON, UnmarshalJSON,
// MarshalText or UnmarshalText. A method may live in another file of the package than its type,
// so callers that resolve package-wide declarations pass every file to this one function.
func CodecTypes(files []*ast.File) map[string]bool {
	out := map[string]bool{}
	for _, file := range files {
		if file == nil {
			continue
		}
		for name := range customCodecTypes(file) {
			out[name] = true
		}
	}
	return out
}

// reservedPortNames are identifiers every generated port defines. A struct with one of these names
// cannot be declared beside them, so it stays blocked from the analyzer onward.
func isReservedPortName(name string) bool {
	switch name {
	case "Fn", "Registry", "DecodeArgs", "UTF16", "AbortSignal", "Text":
		return true
	}
	return false
}

func structFields(typeName string, st *ast.StructType) ([]Field, string) {
	var out []Field
	if st == nil || st.Fields == nil {
		return out, ""
	}
	seen := map[string]bool{}
	for _, field := range st.Fields.List {
		if len(field.Names) == 0 {
			return nil, "struct " + typeName + " has an embedded field: P0 carries direct exported fields only"
		}
		jsonName, issue := fieldJSONName(field)
		if issue != "" {
			return nil, "struct " + typeName + " " + issue
		}
		typ, ok := structFieldType(field.Type)
		if !ok {
			return nil, "struct " + typeName + " has field " + field.Names[0].Name + " of type " + exprString(field.Type) +
				": struct fields carry predeclared int, int64, uint8, byte, string or bool, or at most two collection layers of scalar slices and string-keyed maps; deeper collections, nested byte slices, fixed arrays, named scalar and nested struct fields stay blocked"
		}
		for _, name := range field.Names {
			if name.Name == "_" {
				continue
			}
			if !ast.IsExported(name.Name) {
				return nil, "struct " + typeName + " has unexported field " + name.Name +
					": JSON cannot carry it"
			}
			key := jsonName
			if key == "" {
				key = name.Name
			}
			if seen[key] {
				return nil, "struct " + typeName + " has two fields with JSON name " + key +
					": encoding/json drops both"
			}
			seen[key] = true
			out = append(out, Field{Name: name.Name, JSONName: key, Type: typ})
		}
	}
	return out, ""
}

// structFieldType recognizes a predeclared JSON-safe scalar or a bounded scalar collection. Two
// collection layers admit shapes such as [][]int, map[string][]string and []map[string]bool while
// keeping the recursive literal writers finite. A []byte inside another collection is refused:
// encoding/json turns every byte slice into a base64 string, not the number array the outer shape
// suggests. The source spelling is returned so every later stage builds exactly what the original
// declares.
func structFieldType(expr ast.Expr) (string, bool) {
	return structFieldTypeLayers(expr, 0)
}

func structFieldTypeLayers(expr ast.Expr, layers int) (string, bool) {
	expr = unparen(expr)
	switch t := expr.(type) {
	case *ast.Ident:
		return t.Name, layers <= 2 && scalarField(t.Name)
	case *ast.ArrayType:
		if t.Len != nil || layers >= 2 {
			return "", false
		}
		if layers > 0 {
			if elem, ok := unparen(t.Elt).(*ast.Ident); ok && (elem.Name == "byte" || elem.Name == "uint8") {
				return "", false
			}
		}
		elem, ok := structFieldTypeLayers(t.Elt, layers+1)
		if !ok {
			return "", false
		}
		return "[]" + elem, true
	case *ast.MapType:
		if layers >= 2 {
			return "", false
		}
		key, ok := unparen(t.Key).(*ast.Ident)
		if !ok || key.Name != "string" {
			return "", false
		}
		value, ok := structFieldTypeLayers(t.Value, layers+1)
		if !ok {
			return "", false
		}
		return "map[string]" + value, true
	}
	return "", false
}

// SplitCollection separates one canonical collection layer from the rest of a bounded Go type.
// The recorder and synth use it on the spellings ParseStructs emitted, so they walk exactly the
// same field grammar as the analyzer. ok is false for a scalar or a non-canonical spelling.
func SplitCollection(typ string) (elem string, isMap bool, ok bool) {
	switch {
	case strings.HasPrefix(typ, "[]"):
		return strings.TrimPrefix(typ, "[]"), false, len(typ) > 2
	case strings.HasPrefix(typ, "map[string]"):
		return strings.TrimPrefix(typ, "map[string]"), true, len(typ) > len("map[string]")
	}
	return "", false, false
}

// fieldJSONName reads one field's JSON tag. An empty result keeps the field name. A json tag may
// rename the field, but options (omitempty, string, ...) and "-" are outside this bounded chunk.
func fieldJSONName(field *ast.Field) (string, string) {
	if field.Tag == nil {
		return "", ""
	}
	tag, err := strconv.Unquote(field.Tag.Value)
	if err != nil {
		return "", "has a field tag that is not a Go string literal"
	}
	value, ok := reflect.StructTag(tag).Lookup("json")
	if !ok {
		return "", ""
	}
	parts := strings.Split(value, ",")
	name := parts[0]
	if name == "-" {
		return "", "has a field tagged json:\"-\": JSON cannot carry it"
	}
	for _, option := range parts[1:] {
		if option != "" {
			return "", "has a field with json tag option " + strconv.Quote(option) +
				": P0 carries a renamed JSON key only"
		}
	}
	return name, ""
}

func scalarField(t string) bool {
	switch t {
	case "int", "int64", "uint8", "byte", "string", "bool":
		return true
	}
	return false
}

func customCodecTypes(file *ast.File) map[string]bool {
	out := map[string]bool{}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || fn.Name == nil || len(fn.Recv.List) == 0 {
			continue
		}
		switch fn.Name.Name {
		case "MarshalJSON", "UnmarshalJSON", "MarshalText", "UnmarshalText":
		default:
			continue
		}
		recv := unparen(fn.Recv.List[0].Type)
		if ptr, ok := recv.(*ast.StarExpr); ok {
			recv = unparen(ptr.X)
		}
		if id, ok := recv.(*ast.Ident); ok {
			out[id.Name] = true
		}
	}
	return out
}

func unparen(expr ast.Expr) ast.Expr {
	for {
		p, ok := expr.(*ast.ParenExpr)
		if !ok {
			return expr
		}
		expr = p.X
	}
}

func exprString(expr ast.Expr) string {
	if expr == nil {
		return "any"
	}
	return types.ExprString(expr)
}
