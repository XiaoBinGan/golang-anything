//go:build !cgo

package obligations

// readCodeBodies has no parser without cgo. A source keeps its text only, so every id falls back
// to the whole-file digest; this is conservative, not an empty-body match.
func readCodeBodies(lang Language, file, text string) []codeBody { return nil }
