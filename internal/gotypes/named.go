package gotypes

import (
	"go/ast"
	"go/token"
)

// PackageNamedScalars resolves the bounded defined scalar types across every file of one Go
// package: exported, non-generic defined types whose underlying type is one of the JSON-safe
// scalars int, int64, uint8, byte, string or bool. Type aliases, chains through another named
// type and types whose package declares a JSON/text codec anywhere (even in a sibling file) stay
// out. The analyzer, recorder and scaffold all call this so no stage resolves a different set from
// the stage before it.
func PackageNamedScalars(files []*ast.File) map[string]string {
	out := map[string]string{}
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
				if !ok || spec.Assign.IsValid() || !ast.IsExported(spec.Name.Name) || custom[spec.Name.Name] {
					continue
				}
				if spec.TypeParams != nil && len(spec.TypeParams.List) > 0 {
					continue
				}
				underlying, ok := unparen(spec.Type).(*ast.Ident)
				if ok && scalarField(underlying.Name) {
					out[spec.Name.Name] = underlying.Name
				}
			}
		}
	}
	return out
}
