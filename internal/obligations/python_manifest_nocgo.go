//go:build !cgo

package obligations

// collectSetupPy keeps the no-cgo build compiling. Without the Python parser, setup.py
// declarations are not read; the Python surface reader is unavailable in this build as well.
func collectSetupPy(c *pyManifestCollect, manifest, source string) {}
