//go:build !cgo

package obligations

// scanPythonSurface has no parser without cgo. Build leaves command, flag, route and environment
// completeness unknown rather than claiming the files declare nothing.
func scanPythonSurface(path, source string) (pythonScan, bool) {
	return pythonScan{}, false
}
