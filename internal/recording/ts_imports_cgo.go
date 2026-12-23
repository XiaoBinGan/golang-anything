//go:build cgo

package recording

import "github.com/XiaoBinGan/golang-anything/internal/ts"

func tsClosureImports(file, text string) []tsClosureImport {
	facts := ts.Scan(file, text)
	out := make([]tsClosureImport, 0, len(facts.Imports))
	for _, imp := range facts.Imports {
		out = append(out, tsClosureImport{specifier: imp.Specifier, typeOnly: imp.TypeOnly})
	}
	return out
}
