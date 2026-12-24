package setup

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/version"
)

// npxPackage is the package spec used when setup runs from an npx cache. A module build uses
// the version stamped into it; a development build asks npx for the latest published package.
func npxPackage() string {
	return Name + "@" + version.Package()
}

// launcherFor is the command and argument vector written into agent settings. Running from an
// npx cache is temporary, so it starts the package through npx again instead of pinning the cache
// path; everywhere else it runs the executable with the mcp argument.
func launcherFor(exe string) launcher {
	return launcherOn(exe, runtime.GOOS)
}

func launcherOn(exe, goos string) launcher {
	if hasNpxComponent(exe) {
		args := []string{"-y", npxPackage(), "mcp"}
		if goos == "windows" {
			// Windows does not execute npx directly from a process table entry.
			return launcher{command: "cmd", args: append([]string{"/c", "npx"}, args...)}
		}
		return launcher{command: "npx", args: args}
	}
	return launcher{command: exe, args: []string{"mcp"}}
}

func hasNpxComponent(path string) bool {
	for _, part := range strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == "_npx" {
			return true
		}
	}
	return false
}

// commandPath is the command setup writes: the golang-anything on PATH when it runs this same
// executable (a Homebrew, Scoop or npm link that an upgrade keeps), otherwise the resolved
// executable. A versioned install path breaks at the next upgrade. An npx cache path is kept so
// launcherFor can turn it into an npx command.
func commandPath(exe string) string {
	return commandPathIn(exe, os.Getenv("PATH"))
}

func commandPathIn(exe, paths string) string {
	real := exe
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		real = resolved
	}
	if abs, err := filepath.Abs(real); err == nil {
		real = abs
	}
	if hasNpxComponent(real) {
		return real
	}
	if found, ok := findOnPath(Name, paths); ok && runsThis(found, real) {
		return found
	}
	return real
}

// findOnPath looks for command on PATH the way process spawning does. On Windows a bare name
// also matches the .exe beside it; on other platforms a Windows-suffixed file is a different
// command.
func findOnPath(command, paths string) (string, bool) {
	return findOnPathOn(command, paths, runtime.GOOS)
}

func findOnPathOn(command, paths, goos string) (string, bool) {
	for _, dir := range filepath.SplitList(paths) {
		if dir == "" {
			continue
		}
		candidate := filepath.Join(dir, command)
		if isRegularFile(candidate) {
			return candidate, true
		}
		if goos == "windows" && filepath.Ext(candidate) == "" && isRegularFile(candidate+".exe") {
			return candidate + ".exe", true
		}
	}
	return "", false
}

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// runsThis reports whether command starts the resolved executable: the same file through
// links, npm's JavaScript launcher for a binary under node_modules, or a Scoop shim whose .shim
// file names it.
func runsThis(command, exe string) bool {
	target, err := filepath.EvalSymlinks(command)
	if err != nil {
		return false
	}
	target, err = filepath.Abs(target)
	if err != nil {
		return false
	}
	resolved, err := filepath.EvalSymlinks(exe)
	if err != nil {
		resolved = exe
	}
	resolved, err = filepath.Abs(resolved)
	if err != nil {
		return false
	}
	if target == resolved {
		return true
	}
	if filepath.Base(target) == Name+".js" && hasPathComponent(resolved, "node_modules") {
		return true
	}
	return scoopShimTarget(command) == resolved
}

func hasPathComponent(path, want string) bool {
	for _, part := range strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == want {
			return true
		}
	}
	return false
}

// scoopShimTarget reads the `path = "..."` line from the .shim next to a Scoop command and
// returns the executable it names, resolved like command.
func scoopShimTarget(command string) string {
	shim := strings.TrimSuffix(command, filepath.Ext(command)) + ".shim"
	raw, err := os.ReadFile(shim)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(key) != "path" {
			continue
		}
		target := strings.Trim(strings.TrimSpace(value), `"`)
		resolved, err := filepath.EvalSymlinks(target)
		if err != nil {
			return ""
		}
		if abs, err := filepath.Abs(resolved); err == nil {
			return abs
		}
		return resolved
	}
	return ""
}

// Home is the home directory setup writes under: HOME, or USERPROFILE on Windows, matching the
// shell and the coding agents themselves.
func Home() (string, error) {
	if home := os.Getenv("HOME"); home != "" {
		return home, nil
	}
	if home := os.Getenv("USERPROFILE"); home != "" {
		return home, nil
	}
	return os.UserHomeDir()
}
