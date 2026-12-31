// Package app holds the golang-anything application. The root package is a thin
// main that calls Run, so the repository root stays free of application source.
package app

// Run dispatches the command line exactly as the program always has.
func Run() { realMain() }
