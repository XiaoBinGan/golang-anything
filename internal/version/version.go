// Package version answers what build this is, from the build info the go command stamps in.
//
// Both binaries use it: the front answers --version before loading the engine, and the engine answers it
// for the commands that ask later. One function, so the two cannot disagree.
package version

import (
	"fmt"
	"runtime"
	"runtime/debug"
)

// Package is the version used when launching through npx. A module build carries its version in
// build info; a development build falls back to the latest published package.
func Package() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		if v := info.Main.Version; v != "" && v != "(devel)" {
			return v
		}
	}
	return "latest"
}

// String is what `--version` prints.
func String() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "golang-anything (unknown build)"
	}
	v := info.Main.Version
	if v == "" || v == "(devel)" {
		v = "devel"
	}
	return fmt.Sprintf("golang-anything %s (%s)", v, runtime.Version())
}
