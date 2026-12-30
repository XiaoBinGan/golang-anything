package ts

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"sort"
	"strconv"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/gotypes"
)

// Go is parsed with go/parser rather than tree-sitter. The standard library parser has no cgo
// dependency, so a Go-only plan works in both build modes, and build constraints are handled by the
// caller that selects the files.
//
// P0 is deliberately narrow: exported package-level free functions with scalar, supported
// scalar-slice (including float32/float64), bounded string-keyed scalar-map, bounded two-layer
// slice/map collections, small fixed scalar array, package-defined scalar-type or package-defined
// struct parameters, 0 or 1 non-error result with the same shapes, and an optional trailing error.
// Fixed arrays are bounded to plain decimal lengths up to gotypes.FixedArrayMaxLen. A struct
// carries exported JSON-safe scalar fields or up to two scalar slice/string-keyed map layers.
// Every other shape is kept in the plan with a reason instead of being silently dropped.

// goScalarTypes are the predeclared scalar types a P0 export may carry. Exported defined scalar
// types are resolved across the package's files by gotypes.PackageNamedScalars; all other named
// types stay blocked.
var goScalarTypes = map[string]bool{
	"bool": true, "string": true,
	"int": true, "int8": true, "int16": true, "int32": true, "int64": true,
	"uint": true, "uint8": true, "uint16": true, "uint32": true, "uint64": true,
	"uintptr": true, "byte": true, "rune": true,
	"float32": true, "float64": true, "complex64": true, "complex128": true,
}

// goScalarSliceTypes are the scalar element types the Go bridge carries as slice parameters.
// Only the element types the recorder can spell without losing element values are listed; complex
// numbers, named types and nested collections stay blocked. float32/float64 values use the same
// $number wire markers as scalar floats for NaN, infinities and negative zero. byte is uint8's
// predeclared alias, so []byte crosses by the same array shape.
var goScalarSliceTypes = map[string]bool{
	"int": true, "int64": true, "uint8": true, "byte": true, "string": true, "bool": true,
	"float32": true, "float64": true,
}

// goScalarMapTypes are the string-keyed map spellings the bridge carries. The key is always the
// predeclared string type and the value is one of the scalar types the recorder can spell as a Go
// literal without losing its value. Nested maps, non-string keys, floats and named types stay blocked.
var goScalarMapTypes = map[string]bool{
	"map[string]int": true, "map[string]int64": true, "map[string]uint8": true,
	"map[string]byte": true, "map[string]string": true, "map[string]bool": true,
}

// GoSource is one selected file of a Go package handed to ParseGoPackage.
type GoSource struct {
	Path string
	Src  []byte
}

// goLoc counts lines without copying the whole source to string and trimming another copy: large
// repositories parse thousands of files and Loc only needs the newline count before the trailing
// run, which is what TrimRight + Count measured.
func goLoc(src []byte) int {
	if len(src) == 0 {
		return 0
	}
	end := len(src)
	for end > 0 && src[end-1] == '\n' {
		end--
	}
	return 1 + bytes.Count(src[:end], []byte{'\n'})
}

// ParseGoPackage parses the selected files of one Go package together. Exported functions may use
// defined scalar types and bounded structs declared in a sibling file, as they can in a real Go
// build; a codec method in one file blocks its type for the whole package. The answer per file is
// the same as ParseSource except for that package-wide lookup, and syntax errors still leave
// ParseOK false with the partial tree's declarations.
func ParseGoPackage(sources []GoSource) []*File {
	type parsedFile struct {
		fset *token.FileSet
		ast  *ast.File
		ok   bool
	}
	parsed := make([]parsedFile, len(sources))
	asts := make([]*ast.File, 0, len(sources))
	for i, source := range sources {
		fset := token.NewFileSet()
		astFile, err := parser.ParseFile(fset, source.Path, source.Src, parser.AllErrors|parser.SkipObjectResolution)
		parsed[i] = parsedFile{fset: fset, ast: astFile, ok: err == nil}
		if astFile != nil {
			asts = append(asts, astFile)
		}
	}
	named := gotypes.PackageNamedScalars(asts)
	structs := gotypes.PackageStructs(asts)
	out := make([]*File, len(sources))
	for i, source := range sources {
		if parsed[i].ast == nil {
			out[i] = &File{Path: source.Path, Fns: []Fn{}, Imports: []Import{}, Risks: []Risk{}, Loc: goLoc(source.Src)}
			continue
		}
		out[i] = goFile(parsed[i].fset, parsed[i].ast, parsed[i].ok, source.Src, source.Path, named, structs)
	}
	return out
}

// parseGoSource reads one Go file. Syntax errors leave ParseOK false and return the partial tree's
// declarations rather than failing the whole repository walk.
func parseGoSource(src []byte, path string) *File {
	fset := token.NewFileSet()
	astFile, err := parser.ParseFile(fset, path, src, parser.AllErrors|parser.SkipObjectResolution)
	if astFile == nil {
		return &File{Path: path, Fns: []Fn{}, Imports: []Import{}, Risks: []Risk{}, Loc: goLoc(src)}
	}
	return goFile(fset, astFile, err == nil, src, path,
		gotypes.PackageNamedScalars([]*ast.File{astFile}), gotypes.ParseStructs(astFile))
}

func goFile(fset *token.FileSet, astFile *ast.File, parseOK bool, src []byte, path string, named map[string]string, structs gotypes.Set) *File {
	out := &File{Path: path, Fns: []Fn{}, Imports: []Import{}, Risks: []Risk{}, ParseOK: parseOK, Loc: goLoc(src)}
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
		out.Fns = append(out.Fns, goFn(fset, fn, named, structs))
	}
	return out
}

// goFn turns an exported function declaration into an Fn. The body is not inspected: P0 decides
// only whether the signature can cross as a scalar bridge call.
func goFn(fset *token.FileSet, fn *ast.FuncDecl, named map[string]string, structs gotypes.Set) Fn {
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
		typ, supported := goParamType(field.Type, named, structs)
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
				if issue := goStructIssue(typ, structs); issue != "" {
					out.Blocked = fmt.Sprintf("has parameter %s: %s", goParamName(p), issue)
				} else {
					out.Blocked = fmt.Sprintf("has parameter %s of type %s: P0 carries scalar, package-defined scalar, package-defined bounded-field struct, supported scalar slice, small fixed scalar array, string-keyed scalar map or bounded two-layer slice/map collection parameters only", goParamName(p), typ)
				}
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
		typ, supported := goResultType(nonError[0], named, structs)
		out.Returns = typ
		if !supported && out.Blocked == "" {
			if issue := goStructIssue(typ, structs); issue != "" {
				out.Blocked = "returns " + issue
			} else {
				out.Blocked = fmt.Sprintf("returns %s: P0 carries scalar, package-defined scalar, package-defined bounded-field struct, supported scalar slice, small fixed scalar array, string-keyed scalar map or bounded two-layer slice/map collection results only", typ)
			}
		}
	default:
		// No non-error result: either no results at all, or a single trailing error. Both cross as a
		// call with no answer value.
		out.Returns = ""
	}
	if out.Blocked == "" {
		out.ThrowLines = goThrowLines(fset, fn)
	}
	return out
}

// goThrowLines follows upstream error_paths::raise_lines for Go: a function whose trailing result is
// the predeclared error has an error path. Its explicit sites are errors.New, fmt.Errorf and a
// return that carries the identifier `err`; a function that returns an error without naming a site
// still has the signature as its path, the way upstream falls back to the start of the body.
func goThrowLines(fset *token.FileSet, fn *ast.FuncDecl) []int {
	if fn.Body == nil {
		return nil
	}
	results := goResultTypes(fn.Type.Results)
	if len(results) == 0 || !goIsErrorType(results[len(results)-1]) {
		return nil
	}
	lines := map[int]bool{}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			sel, ok := x.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel == nil {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			if (pkg.Name == "errors" && sel.Sel.Name == "New") || (pkg.Name == "fmt" && sel.Sel.Name == "Errorf") {
				lines[fset.Position(x.Pos()).Line] = true
			}
		case *ast.ReturnStmt:
			// Upstream matches `return [^\n]*\berr\b`; any `err` identifier in the result list is
			// that site, including one passed to a wrapper.
			for _, r := range x.Results {
				ast.Inspect(r, func(inner ast.Node) bool {
					if id, ok := inner.(*ast.Ident); ok && id.Name == "err" {
						lines[fset.Position(x.Pos()).Line] = true
					}
					return true
				})
			}
		}
		return true
	})
	if len(lines) == 0 {
		lines[fset.Position(fn.Pos()).Line] = true
	}
	out := make([]int, 0, len(lines))
	for line := range lines {
		out = append(out, line)
	}
	sort.Ints(out)
	return out
}

// goStructIssue resolves the declaration reason for a struct name or an instantiation such as
// Box[int], so a generic declaration's own explanation survives the source spelling.
func goStructIssue(typ string, structs gotypes.Set) string {
	if issue := structs.Issue(typ); issue != "" {
		return issue
	}
	if i := strings.IndexByte(typ, '['); i > 0 {
		return structs.Issue(typ[:i])
	}
	return ""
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

// goParamType accepts a predeclared scalar, a package-defined scalar type, a package-defined bounded
// struct, a slice of one of the supported scalar element types, a small fixed array of one of the
// supported scalar element types, or one of the bounded string-keyed scalar maps.
func goParamType(expr ast.Expr, named map[string]string, structs gotypes.Set) (string, bool) {
	expr = goUnparen(expr)
	if typ, ok := goMapType(expr); ok {
		return typ, true
	}
	if typ, ok := goSliceType(expr); ok {
		return typ, true
	}
	if typ, ok := gotypes.FixedArrayType(expr); ok {
		return typ, true
	}
	return goScalarType(expr, named, structs)
}

// goResultType accepts the scalar results P0 always carried, the bounded map results, the same
// bounded scalar slices that cross as parameters, package-defined scalar results and package-defined
// bounded struct results.
func goResultType(expr ast.Expr, named map[string]string, structs gotypes.Set) (string, bool) {
	expr = goUnparen(expr)
	if typ, ok := goMapType(expr); ok {
		return typ, true
	}
	if typ, ok := goSliceType(expr); ok {
		return typ, true
	}
	if typ, ok := gotypes.FixedArrayType(expr); ok {
		return typ, true
	}
	return goScalarType(expr, named, structs)
}

// goSliceType recognizes exactly the one-layer scalar slice spellings goScalarSliceTypes lists
// and the bounded two-layer slice/map collections gotypes.NestedCollection admits. Nested arrays
// and unsupported-element spellings return false and keep their source spelling for the reason.
func goSliceType(expr ast.Expr) (string, bool) {
	slice, ok := goUnparen(expr).(*ast.ArrayType)
	if !ok || slice.Len != nil {
		return "", false
	}
	if elem, ok := goUnparen(slice.Elt).(*ast.Ident); ok && goScalarSliceTypes[elem.Name] {
		return "[]" + elem.Name, true
	}
	spelling := goExprString(slice)
	return spelling, gotypes.NestedCollection(spelling)
}

// goMapType recognizes exactly the one-layer map spellings goScalarMapTypes lists and the
// bounded two-layer slice/map collections gotypes.NestedCollection admits. Unsupported maps return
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
	if elem, ok := goUnparen(m.Value).(*ast.Ident); ok {
		spelling := "map[string]" + elem.Name
		if goScalarMapTypes[spelling] {
			return spelling, true
		}
	}
	spelling := goExprString(m)
	return spelling, gotypes.NestedCollection(spelling)
}

// goScalarType answers the source spelling of a scalar type and whether it is one of the
// predeclared scalar types, a package-defined scalar, or a package-defined supported struct.
// Non-scalar expressions keep their source spelling for the reason.
func goScalarType(expr ast.Expr, named map[string]string, structs gotypes.Set) (string, bool) {
	expr = goUnparen(expr)
	switch t := expr.(type) {
	case *ast.Ellipsis:
		return "..." + goExprString(t.Elt), false
	case *ast.Ident:
		if goScalarTypes[t.Name] {
			return t.Name, true
		}
		if named[t.Name] != "" || structs.Supports(t.Name) {
			return t.Name, true
		}
		return t.Name, false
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
