//go:build !cgo

package translate

// Without cgo there is no tree-sitter, so no source is translated: every export falls back to the decision table,
// which is the same answer the tool gave before the translator existed. Saying so here keeps a cgo-free build
// compiling without pretending the translator ran.

func translateRust(src []byte) Unit {
	return Unit{Funcs: map[string]Func{}, Skipped: map[string]string{}}
}

func translatePython(src []byte) Unit {
	return Unit{Funcs: map[string]Func{}, Skipped: map[string]string{}}
}
