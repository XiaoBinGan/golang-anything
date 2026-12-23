//go:build !cgo

package obligations

// scanTSSurface needs the tree-sitter TypeScript parser, which is built with cgo. A build
// without it leaves TS surface families unknown rather than reporting an empty surface.
func scanTSSurface(path, source string) (tsScan, bool) {
	return tsScan{}, false
}
