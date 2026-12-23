package ts

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"strconv"
	"strings"
)

// Go is parsed with go/parser rather than tree-sitter. The standard library parser has no cgo
// dependency, so a Go-only plan works in both build modes, and build constraints are handled by the
// caller that selects the files.
//
// P0 is deliberately narrow: exported package-level free functions, scalar, supported scalar-slice or
// bounded string-keyed scalar-map parameters, 0 or 1 non-error result (scalar, supported scalar slice
// or bounded string-keyed scalar map), and an optional trailing error. Every other shape is kept in
// the plan with a reason instead of being silently dropped.

// goScalarTypes are the predeclared scalar types a P0 export may carry. Named types are not here
// even when their underlying type is scalar: the signature does not say what values are legal.
var goScalarTypes = map[string]bool{
	"bool": true, "string": true,
	"int": true, "int8": true, "int16": true, "int32": true, "int64": true,
	"uint": true, "uint8": true, "uint16": true, "uint32": true, "uint64": true,
	"uintptr": true, "byte": true, "rune": true,
	"float32": true, "float64": true, "complex64": true, "complex128": true,
}

// goScalarSliceTypes are the scalar element types the Go bridge carries as slice parameters.
// Only the element types the recorder can spell with JSON-compatible literals without losing the
// element values are listed; floats, complex numbers, named types and nested collections stay
// blocked. byte is uint8's predeclared alias, so []byte crosses by the same array shape.
var goScalarSliceTypes = map[string]bool{
	"int": true, "int64": true, "uint8": true, "byte": true, "string": true, "bool": true,
}

// goScalarMapTypes are the string-keyed map spellings the bridge carries. The key is always the
// predeclared string type and the value is one of the scalar types the recorder can spell as a Go
// literal without losing its value. Nested maps, non-string keys, floats and named types stay blocked.
var goScalarMapTypes = map[string]bool{
	"map[string]int": true, "map[string]int64": true, "map[string]uint8": true,
	"map[string]byte": true, "map[string]string": true, "map[string]bool": true,
}

// parseGoSource reads one Go file. Syntax errors leave ParseOK false and return the partial tree's
// declarations rather than failing the whole repository walk.
func parseGoSource(src []byte, path string) *File {
	out := &File{Path: path, Fns: []Fn{}, Imports: []Import{}, Risks: []Risk{}}
	if len(src) > 0 {
		out.Loc = 1 + strings.Count(strings.TrimRight(string(src), "\n"), "\n")
	}
	fset := token.NewFileSet()
	astFile, err := parser.ParseFile(fset, path, src, parser.AllErrors|parser.SkipObjectResolution)
	if astFile == nil {
		return out
	}
	out.ParseOK = err == nil
	for _, imp := range astFile.Imports {
		spec, unquoteErr := strconv.Unquote(imp.Path.Value)
		if unquoteErr != nil {
			spec = strings.Trim(imp.Path.Value, `"`)
		}
		out.Imports = append(out.Imports, Import{Specifier: spec, Line: fset.Position(imp.Pos()).Line})
	}
	for _, decl := range astFile.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil {
			continue
		}
		if fn.Name == nil || !ast.IsExported(fn.Name.Name) {
			continue
		}
		out.Fns = append(out.Fns, goFn(fset, fn))
	}
	return out
}

// goFn turns an exported function declaration into an Fn. The body is not inspected: P0 decides
// only whether the signature can cross as a scalar bridge call.
func goFn(fset *token.FileSet, fn *ast.FuncDecl) Fn {
	out := Fn{
		Name:    fn.Name.Name,
		Line:    fset.Position(fn.Pos()).Line,
		EndLine: fset.Position(fn.End()).Line,
		Params:  []Param{},
	}
	if fn.Type.TypeParams != nil && len(fn.Type.TypeParams.List) > 0 {
		out.Generic = true
		out.Blocked = "is generic: P0 carries concrete functions only"
	}
	if out.Blocked == "" && fn.Body == nil {
		out.Blocked = "has no body: the implementation is outside the Go source"
	}
	for _, field := range fn.Type.Params.List {
		typ, supported := goParamType(field.Type)
		_, variadic := field.Type.(*ast.Ellipsis)
		names := field.Names
		if len(names) == 0 {
			names = []*ast.Ident{nil}
		}
		for _, name := range names {
			p := Param{Type: typ, Rest: variadic}
			if name != nil {
				p.Name = name.Name
			}
			out.Params = append(out.Params, p)
			if out.Blocked != "" {
				continue
			}
			switch {
			case variadic:
				out.Blocked = fmt.Sprintf("has variadic parameter %s: P0 carries fixed scalar parameters only", goParamName(p))
			case !supported:
				out.Blocked = fmt.Sprintf("has parameter %s of type %s: P0 carries scalar, supported scalar slice or string-keyed scalar map parameters only", goParamName(p), typ)
			}
		}
	}

	results := goResultTypes(fn.Type.Results)
	nonError := results
	if len(nonError) > 0 && goIsErrorType(nonError[len(nonError)-1]) {
		nonError = nonError[:len(nonError)-1]
	}
	switch {
	case len(nonError) > 1:
		if out.Blocked == "" {
			out.Blocked = fmt.Sprintf("returns %d values: P0 carries at most one non-error result, with an optional trailing error", len(results))
		}
	case len(nonError) == 1:
		typ, supported := goResultType(nonError[0])
		out.Returns = typ
		if !supported && out.Blocked == "" {
			out.Blocked = fmt.Sprintf("returns %s: P0 carries scalar, supported scalar slice or string-keyed scalar map results only", typ)
		}
	default:
		// No non-error result: either no results at all, or a single trailing error. Both cross as a
		// call with no answer value.
		out.Returns = ""
	}
	return out
}

// goParamName names a parameter in a blocking sentence, falling back to its type for an unnamed one.
func goParamName(p Param) string {
	if p.Name != "" {
		return p.Name
	}
	return p.Type
}

// goResultTypes flattens a result list. A field such as `n int` declares one result, and
// `a, b int` declares two; neither changes the type of the results themselves.
func goResultTypes(list *ast.FieldList) []ast.Expr {
	if list == nil {
		return nil
	}
	var out []ast.Expr
	for _, field := range list.List {
		n := len(field.Names)
		if n == 0 {
			n = 1
		}
		for i := 0; i < n; i++ {
			out = append(out, field.Type)
		}
	}
	return out
}

// goIsErrorType recognizes Go's predeclared error result. A custom error type is deliberately not
// accepted: the bridge needs the exact trailing error convention of the original.
func goIsErrorType(expr ast.Expr) bool {
	expr = goUnparen(expr)
	id, ok := expr.(*ast.Ident)
	return ok && id.Name == "error"
}

// goParamType accepts a predeclared scalar, a slice of one of the supported scalar element types,
// or one of the bounded string-keyed scalar maps.
func goParamType(expr ast.Expr) (string, bool) {
	expr = goUnparen(expr)
	if typ, ok := goMapType(expr); ok {
		return typ, true
	}
	if typ, ok := goSliceType(expr); ok {
		return typ, true
	}
	return goScalarType(expr)
}

// goResultType accepts the scalar results P0 always carried, the bounded map results and the same
// bounded scalar slices that cross as parameters.
func goResultType(expr ast.Expr) (string, bool) {
	expr = goUnparen(expr)
	if typ, ok := goMapType(expr); ok {
		return typ, true
	}
	if typ, ok := goSliceType(expr); ok {
		return typ, true
	}
	return goScalarType(expr)
}

// goSliceType recognizes exactly the scalar slice spellings goScalarSliceTypes lists. Nested,
// array and unsupported-element spellings return false and keep their source spelling for the reason.
func goSliceType(expr ast.Expr) (string, bool) {
	slice, ok := goUnparen(expr).(*ast.ArrayType)
	if !ok || slice.Len != nil {
		return "", false
	}
	elem, ok := goUnparen(slice.Elt).(*ast.Ident)
	if !ok || !goScalarSliceTypes[elem.Name] {
		return "", false
	}
	return "[]" + elem.Name, true
}

// goMapType recognizes exactly the map spellings goScalarMapTypes lists. Unsupported maps return
// false and are named by goScalarType's source-spelling fallback in the blocking reason.
func goMapType(expr ast.Expr) (string, bool) {
	m, ok := goUnparen(expr).(*ast.MapType)
	if !ok {
		return "", false
	}
	key, ok := goUnparen(m.Key).(*ast.Ident)
	if !ok || key.Name != "string" {
		return "", false
	}
	elem, ok := goUnparen(m.Value).(*ast.Ident)
	if !ok {
		return "", false
	}
	spelling := "map[string]" + elem.Name
	return spelling, goScalarMapTypes[spelling]
}

// goScalarType answers the source spelling of a scalar type and whether it is one of the
// predeclared scalar types. Non-scalar expressions keep their source spelling for the reason.
func goScalarType(expr ast.Expr) (string, bool) {
	expr = goUnparen(expr)
	switch t := expr.(type) {
	case *ast.Ellipsis:
		return "..." + goExprString(t.Elt), false
	case *ast.Ident:
		return t.Name, goScalarTypes[t.Name]
	}
	return goExprString(expr), false
}

func goUnparen(expr ast.Expr) ast.Expr {
	for {
		p, ok := expr.(*ast.ParenExpr)
		if !ok {
			return expr
		}
		expr = p.X
	}
}

func goExprString(expr ast.Expr) string {
	if expr == nil {
		return "any"
	}
	return types.ExprString(expr)
}
