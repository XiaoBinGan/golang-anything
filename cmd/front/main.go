// Command front answers --help and --version, and hands everything else to the engine.
//
// It exists for one number: a process that only prints a constant starts in about 1.8 ms, while the
// engine — twenty-seven commands, a hundred and eighteen packages — takes about 2.0 ms before it prints
// anything. `--help` is what people and scripts time, so it should not pay for the tool it describes.
//
// The handover is exec, not fork: the engine replaces this process, so a real command costs one extra
// exec (~1.5 ms on this machine) and nothing else.
package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"github.com/XiaoBinGan/golang-anything/internal/usage"
	"github.com/XiaoBinGan/golang-anything/internal/version"
)

func main() {
	if len(os.Args) < 2 {
		os.Stderr.WriteString(usage.Text)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "--help", "-h", "help":
		os.Stdout.WriteString(usage.Text)
		return
	case "--version", "-version", "version":
		// `--version --json` is a different answer (the schema bundle), so only the
		// one-word form is fast-pathed; multi-argument forms go to the engine.
		if len(os.Args) == 2 {
			os.Stdout.WriteString(version.String() + "\n")
			return
		}
	}

	engine, err := findEngine()
	if err != nil {
		os.Stderr.WriteString("golang-anything: " + err.Error() + "\n")
		os.Exit(1)
	}
	// exec, so there is no second process to wait for and no signal forwarding to get wrong.
	if err := syscall.Exec(engine, append([]string{engine}, os.Args[1:]...), os.Environ()); err != nil {
		os.Stderr.WriteString("golang-anything: cannot start the engine: " + err.Error() + "\n")
		os.Exit(1)
	}
}

// parserHeavyCommands read source trees and must pay for a parser anyway. The cgo build parses
// them in-process; the no-cgo build starts the same cgo executable as a helper and pays its
// startup plus an IPC round trip. Analyze prefers the lean analyze-only build (when installed)
// because the full engine also initializes every other command's packages.
var parserHeavyCommands = map[string]bool{"map": true, "profile": true}

// findEngine looks beside this binary for the build that matches the command. The ordinary
// engine is non-cgo; map and profile prefer the cgo build when it is installed and fall back to the
// ordinary engine when a distribution ships only one of them.
func findEngine() (string, error) {
	names := []string{"golang-anything-engine"}
	if len(os.Args) > 1 && os.Args[1] == "analyze" {
		names = []string{"golang-anything-analyze", "golang-anything-cgo", "golang-anything-engine"}
	} else if len(os.Args) > 1 && parserHeavyCommands[os.Args[1]] {
		names = []string{"golang-anything-cgo", "golang-anything-engine"}
	}
	if self, err := os.Executable(); err == nil {
		if found := engineBeside(filepath.Dir(self), names); found != "" {
			return found, nil
		}
	}
	if path, err := filepath.Abs(os.Args[0]); err == nil {
		if found := engineBeside(filepath.Dir(path), names); found != "" {
			return found, nil
		}
	}
	return "", errors.New("cannot find golang-anything-engine beside " + os.Args[0])
}

func engineBeside(dir string, names []string) string {
	for _, name := range names {
		candidate := filepath.Join(dir, name)
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			return candidate
		}
	}
	return ""
}
