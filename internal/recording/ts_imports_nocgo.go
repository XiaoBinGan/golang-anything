//go:build !cgo

package recording

import (
	"regexp"
	"sync"
)

// Without cgo the tree-sitter TS scanner is unavailable. This fallback reads the literal
// imports that matter to the fingerprint: explicit type-only imports are skipped, and
// re-exports, side-effect imports, require and literal dynamic import are followed.
var (
	tsFromImportOnce     sync.Once
	tsFromImportCache    *regexp.Regexp
	tsSideEffectOnce     sync.Once
	tsSideEffectCache    *regexp.Regexp
	tsLiteralImportOnce  sync.Once
	tsLiteralImportCache *regexp.Regexp
)

func tsFromImport() *regexp.Regexp {
	tsFromImportOnce.Do(func() {
		tsFromImportCache = regexp.MustCompile(`(?ms)(?:^|[;\n])\s*(?:import|export)\s+(type\s+)?[^'"]*?\bfrom\s*['"]([^'"]+)['"]`)
	})
	return tsFromImportCache
}

func tsSideEffect() *regexp.Regexp {
	tsSideEffectOnce.Do(func() { tsSideEffectCache = regexp.MustCompile(`(?m)(?:^|[;\n])\s*import\s*['"]([^'"]+)['"]`) })
	return tsSideEffectCache
}

func tsLiteralImport() *regexp.Regexp {
	tsLiteralImportOnce.Do(func() { tsLiteralImportCache = regexp.MustCompile(`\b(?:require|import)\s*\(\s*['"]([^'"]+)['"]\s*\)`) })
	return tsLiteralImportCache
}

func tsClosureImports(file, text string) []tsClosureImport {
	var out []tsClosureImport
	for _, match := range tsFromImport().FindAllStringSubmatch(text, -1) {
		out = append(out, tsClosureImport{specifier: match[2], typeOnly: match[1] != ""})
	}
	for _, match := range tsSideEffect().FindAllStringSubmatch(text, -1) {
		out = append(out, tsClosureImport{specifier: match[1]})
	}
	for _, match := range tsLiteralImport().FindAllStringSubmatch(text, -1) {
		out = append(out, tsClosureImport{specifier: match[1]})
	}
	return out
}
