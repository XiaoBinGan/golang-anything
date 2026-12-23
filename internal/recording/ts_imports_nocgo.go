//go:build !cgo

package recording

import "regexp"

// Without cgo the tree-sitter TS scanner is unavailable. This fallback reads the literal
// imports that matter to the fingerprint: explicit type-only imports are skipped, and
// re-exports, side-effect imports, require and literal dynamic import are followed.
var (
	tsFromImport    = regexp.MustCompile(`(?ms)(?:^|[;\n])\s*(?:import|export)\s+(type\s+)?[^'"]*?\bfrom\s*['"]([^'"]+)['"]`)
	tsSideEffect    = regexp.MustCompile(`(?m)(?:^|[;\n])\s*import\s*['"]([^'"]+)['"]`)
	tsLiteralImport = regexp.MustCompile(`\b(?:require|import)\s*\(\s*['"]([^'"]+)['"]\s*\)`)
)

func tsClosureImports(file, text string) []tsClosureImport {
	var out []tsClosureImport
	for _, match := range tsFromImport.FindAllStringSubmatch(text, -1) {
		out = append(out, tsClosureImport{specifier: match[2], typeOnly: match[1] != ""})
	}
	for _, match := range tsSideEffect.FindAllStringSubmatch(text, -1) {
		out = append(out, tsClosureImport{specifier: match[1]})
	}
	for _, match := range tsLiteralImport.FindAllStringSubmatch(text, -1) {
		out = append(out, tsClosureImport{specifier: match[1]})
	}
	return out
}
