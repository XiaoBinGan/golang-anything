package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// doctorVersion is a major.minor.patch version read from a tool's banner.
type doctorVersion struct {
	Major int
	Minor int
	Patch int
}

func (v doctorVersion) String() string { return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch) }

func compareDoctorVersion(a, b doctorVersion) int {
	for _, pair := range [][2]int{{a.Major, b.Major}, {a.Minor, b.Minor}, {a.Patch, b.Patch}} {
		if pair[0] < pair[1] {
			return -1
		}
		if pair[0] > pair[1] {
			return 1
		}
	}
	return 0
}

// parseDoctorVersion ports upstream doctor::parse_version: it finds the first dotted number in a
// banner, so "go version go1.26.2 darwin/arm64", "v24.1.0" and "ruby 3.3.0p1" all read correctly.
// Swift banners lead with "Swift version " and are cut there first.
func parseDoctorVersion(text string) (doctorVersion, bool) {
	if at := strings.Index(text, "Swift version "); at >= 0 {
		text = text[at:]
	}
	start := -1
	for i, c := range text {
		if c >= '0' && c <= '9' {
			start = i
			break
		}
	}
	if start < 0 {
		return doctorVersion{}, false
	}
	end := start
	for end < len(text) && ((text[end] >= '0' && text[end] <= '9') || text[end] == '.') {
		end++
	}
	parts := strings.Split(strings.TrimRight(text[start:end], "."), ".")
	var version doctorVersion
	values := []*int{&version.Major, &version.Minor, &version.Patch}
	for i, part := range parts {
		if i >= len(values) || part == "" {
			break
		}
		n := 0
		for _, c := range part {
			if c < '0' || c > '9' {
				return doctorVersion{}, false
			}
			n = n*10 + int(c-'0')
		}
		*values[i] = n
	}
	if len(parts) == 0 || parts[0] == "" {
		return doctorVersion{}, false
	}
	return version, true
}

// parseJavaDoctorVersion reads the old 1.8.0 scheme as Java 8, the way upstream's
// parse_java_version does.
func parseJavaDoctorVersion(text string) (doctorVersion, bool) {
	v, ok := parseDoctorVersion(text)
	if !ok {
		return v, false
	}
	if v.Major == 1 {
		return doctorVersion{Major: v.Minor, Minor: v.Patch}, true
	}
	return v, true
}

// doctorGrade is the verdict for one runtime probe. A missing binary is Missing; a readable
// version below the minimum is Outdated; a minimum the banner cannot prove is Unknown, not OK.
// It returns the human detail doctor prints and whether the runtime is usable.
func doctorGrade(ran bool, banner string, minimum *doctorVersion, java bool) (bool, string) {
	if !ran {
		return false, "not found on PATH"
	}
	if minimum == nil {
		return true, banner
	}
	parse := parseDoctorVersion
	if java {
		parse = parseJavaDoctorVersion
	}
	version, ok := parse(banner)
	if !ok {
		return false, fmt.Sprintf("could not read a version from %q (need %s+)", banner, minimum)
	}
	if compareDoctorVersion(version, *minimum) < 0 {
		return false, fmt.Sprintf("version %s is older than %s", version, minimum)
	}
	return true, banner
}

type doctorRuntime struct {
	Name     string
	Program  string
	Args     []string
	Minimum  *doctorVersion
	Required bool
	Java     bool
	Fix      string
}

func doctorMinVersion(major, minor, patch int) *doctorVersion {
	return &doctorVersion{Major: major, Minor: minor, Patch: patch}
}

func installFix(darwin, linux, windows string) string {
	switch runtime.GOOS {
	case "darwin":
		return darwin
	case "windows":
		return windows
	default:
		return linux
	}
}

var doctorJavaFix = installFix(
	"brew install openjdk@21 && export PATH=\"$(brew --prefix openjdk@21)/bin:$PATH\"",
	"sudo apt install openjdk-21-jdk",
	"winget install EclipseAdoptium.Temurin.21.JDK")

// doctorRuntimes follows upstream doctor's RUNTIMES list, narrowed to the toolchains this Go
// port's bridges and recorders actually start. Language runtimes are optional; Go, Node and the
// C compiler (cgo builds this tool and the TypeScript parser) are required.
func doctorRuntimes() []doctorRuntime {
	python := "python3"
	if runtime.GOOS == "windows" {
		python = "python"
	}
	return []doctorRuntime{
		{Name: "go", Program: "go", Args: []string{"version"}, Minimum: doctorMinVersion(1, 24, 0), Required: true,
			Fix: installFix("brew install go", "install Go 1.24+ from https://go.dev/dl/", "winget install GoLang.Go")},
		{Name: "node", Program: "node", Args: []string{"--version"}, Minimum: doctorMinVersion(22, 18, 0), Required: true,
			Fix: installFix("brew install node@24 && export PATH=\"$(brew --prefix node@24)/bin:$PATH\"", "fnm install 24 && fnm default 24", "winget install OpenJS.NodeJS")},
		{Name: "cc", Program: "cc", Args: []string{"--version"}, Required: true,
			Fix: installFix("xcode-select --install", "sudo apt install build-essential", "install Visual Studio Build Tools with the Desktop development with C++ workload")},
		{Name: "python3", Program: python, Args: []string{"--version"}, Minimum: doctorMinVersion(3, 9, 0),
			Fix: installFix("brew install python@3.13", "sudo apt install python3", "winget install Python.Python.3.13")},
		{Name: "ruby", Program: "ruby", Args: []string{"--version"}, Minimum: doctorMinVersion(3, 0, 0),
			Fix: installFix("brew install ruby", "sudo apt install ruby-full", "winget install RubyInstallerTeam.RubyWithDevKit.3.4")},
		{Name: "php", Program: "php", Args: []string{"--version"}, Minimum: doctorMinVersion(8, 0, 0),
			Fix: installFix("brew install php", "sudo apt install php-cli", "winget install PHP.PHP.8.4")},
		{Name: "java", Program: "java", Args: []string{"-version"}, Minimum: doctorMinVersion(17, 0, 0), Java: true, Fix: doctorJavaFix},
		{Name: "javac", Program: "javac", Args: []string{"-version"}, Minimum: doctorMinVersion(17, 0, 0), Java: true, Fix: doctorJavaFix},
		{Name: "kotlinc", Program: "kotlinc", Args: []string{"-version"},
			Fix: installFix("brew install kotlin", "sdk install kotlin", "winget install JetBrains.Kotlin")},
		{Name: "dotnet", Program: "dotnet", Args: []string{"--version"},
			Fix: installFix("brew install --cask dotnet-sdk", "install the .NET SDK from https://dotnet.microsoft.com/download", "winget install Microsoft.DotNet.SDK.8")},
		{Name: "pwsh", Program: "pwsh", Args: []string{"-NoProfile", "-NonInteractive", "-Version"}, Minimum: doctorMinVersion(7, 4, 0),
			Fix: installFix("brew install powershell", "install PowerShell 7.4+ from https://aka.ms/install-powershell", "winget install Microsoft.PowerShell")},
		{Name: "swiftc", Program: "swiftc", Args: []string{"--version"}, Minimum: doctorMinVersion(5, 9, 0),
			Fix: installFix("xcode-select --install", "install Swift 5.9+ from https://www.swift.org/install", "winget install Swift.Toolchain")},
		{Name: "rustc", Program: "rustc", Args: []string{"--version"},
			Fix: installFix("rustup update stable", "rustup update stable", "winget install Rustlang.Rustup")},
		{Name: "cargo", Program: "cargo", Args: []string{"--version"},
			Fix: installFix("rustup update stable", "rustup update stable", "winget install Rustlang.Rustup")},
		{Name: "adb", Program: "adb", Args: []string{"version"},
			Fix: "install Android platform-tools from https://developer.android.com/tools/releases/platform-tools"},
		{Name: "clang (bench)", Program: "clang", Args: []string{"--version"},
			Fix: installFix("xcode-select --install, or install LLVM: only needed to bench C and C++ units", "install clang: only needed to bench C and C++ units", "install LLVM: only needed to bench C and C++ units")},
	}
}

// jvmOptionsNotice reports a line the JVM prints about options it picked up from the environment,
// before the real banner. Without skipping it, numbers in proxy options look like a version.
func jvmOptionsNotice(line string) bool {
	line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "NOTE:"))
	if !strings.HasPrefix(line, "Picked up ") {
		return false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(line, "Picked up "))
	return strings.HasPrefix(rest, "JAVA_TOOL_OPTIONS:") || strings.HasPrefix(rest, "_JAVA_OPTIONS:") ||
		strings.HasPrefix(rest, "JDK_JAVA_OPTIONS:")
}

func doctorBanner(stdout, stderr string) string {
	for _, text := range []string{stdout, stderr} {
		for _, line := range strings.Split(text, "\n") {
			line = strings.TrimSpace(line)
			if line != "" && !jvmOptionsNotice(line) {
				return line
			}
		}
	}
	return ""
}

// probeDoctorRuntime runs one runtime with the arguments that runtime actually accepts. `go
// --version` is not a Go version flag; `go version`, `java -version` and `pwsh -Version` are.
func probeDoctorRuntime(spec doctorRuntime) (doctorCheck, string) {
	check := doctorCheck{Name: spec.Name, OK: true, Optional: !spec.Required, Fix: spec.Fix}
	path, err := exec.LookPath(spec.Program)
	if err != nil {
		check.OK = false
		check.Note = "not found on PATH"
		if check.Optional {
			check.Note += " (optional)"
		}
		return check, ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, spec.Args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	banner := doctorBanner(stdout.String(), stderr.String())
	if runErr != nil {
		// Upstream probe() requires a successful exit: a version-looking banner from a command
		// that then failed proves nothing about the toolchain.
		check.OK = false
		check.Version = banner
		check.Note = "version check failed: " + strings.TrimSpace(runErr.Error())
		return check, banner
	}
	check.Version = banner
	ok, detail := doctorGrade(true, banner, spec.Minimum, spec.Java)
	check.OK = ok
	check.Note = detail
	if !ok && detail == "not found on PATH" && check.Optional {
		check.Note += " (optional)"
	}
	return check, banner
}

func doctorFailed(checks []doctorCheck) int {
	failed := 0
	for _, c := range checks {
		if !c.OK && !c.Optional {
			failed++
		}
	}
	return failed
}

// doctorTestEnvironment ports the environment check: root, JVM option variables and (on Linux) a
// non-UTF-8 locale can make this tool's own tests fail for reasons unrelated to a port.
func doctorTestEnvironment(lookup func(string) string, root bool, goos string) doctorCheck {
	check := doctorCheck{Name: "test environment", OK: true, Optional: true}
	var traits, fixes []string
	if root {
		traits = append(traits, "running as root: tests that need a read-only file or folder skip")
		fixes = append(fixes, "run the tests as a user other than root")
	}
	var javaEnv []string
	for _, name := range []string{"JAVA_TOOL_OPTIONS", "_JAVA_OPTIONS", "JDK_JAVA_OPTIONS"} {
		if lookup(name) != "" {
			javaEnv = append(javaEnv, name)
		}
	}
	if len(javaEnv) > 0 {
		traits = append(traits, strings.Join(javaEnv, ", ")+" set: a JVM prints `Picked up ...` before its banner")
		fixes = append(fixes, "unset "+strings.Join(javaEnv, " "))
	}
	if goos == "linux" {
		locale := ""
		for _, name := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
			if v := lookup(name); v != "" {
				locale = v
				break
			}
		}
		if locale == "" || locale == "C" || locale == "POSIX" {
			if locale == "" {
				locale = "POSIX"
			}
			traits = append(traits, fmt.Sprintf("the locale is %s (LC_ALL, LC_CTYPE and LANG): a JVM decodes arguments as ASCII", locale))
			fixes = append(fixes, "export LANG=C.UTF-8")
		}
	}
	if len(traits) == 0 {
		check.Note = "nothing known to make the tool's own tests fail"
		return check
	}
	check.OK = false
	check.Note = strings.Join(traits, "; ")
	if len(fixes) > 0 {
		check.Fix = "only for golang-anything's own tests: " + strings.Join(fixes, "; ")
	}
	return check
}

// doctorPathCheck is upstream's optional "mcp on PATH" check: an MCP config that starts
// `golang-anything mcp` by name runs whatever PATH finds, which should be this binary.
func doctorPathCheck(exe, pathEnv, program string) doctorCheck {
	check := doctorCheck{Name: "mcp on PATH", OK: true, Optional: true}
	if info, err := os.Stat(exe); err != nil || !info.Mode().IsRegular() {
		check.OK = false
		check.Note = "this executable could not be resolved"
		return check
	}
	found := ""
	for _, dir := range filepath.SplitList(pathEnv) {
		if dir == "" {
			continue
		}
		candidate := filepath.Join(dir, program)
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			found = candidate
			break
		}
	}
	if found == "" {
		check.OK = false
		check.Note = fmt.Sprintf("`%s` is not on PATH, so an MCP config that starts `%s mcp` by name cannot find it", program, program)
		check.Fix = fmt.Sprintf("put the directory holding golang-anything on PATH (this binary: %s)", exe)
		return check
	}
	same := false
	if a, err := os.Stat(exe); err == nil {
		if b, err := os.Stat(found); err == nil {
			same = os.SameFile(a, b)
		}
	}
	if !same {
		check.OK = false
		check.Note = fmt.Sprintf("`%s` on PATH is %s, not this binary (%s)", program, found, exe)
		check.Fix = fmt.Sprintf("put the directory holding golang-anything on PATH (this binary: %s)", exe)
		return check
	}
	check.Note = fmt.Sprintf("`%s` on PATH is this binary (%s)", program, found)
	return check
}

// doctorMCPCheck is a lightweight version of upstream's mcp_self_test: start this binary's MCP
// server, send initialize, and check for a JSON-RPC result. It is optional and skipped when the
// current executable is a Go test binary, which has no mcp subcommand.
func doctorMCPCheck(exe string) doctorCheck {
	check := doctorCheck{Name: "mcp self-test", OK: true, Optional: true}
	if strings.HasSuffix(exe, ".test") {
		check.Note = "skipped in a test binary"
		return check
	}
	if exe == "" {
		check.OK = false
		check.Note = "the current executable could not be resolved"
		return check
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "mcp")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		check.OK = false
		check.Note = "could not open MCP stdin: " + err.Error()
		return check
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		check.OK = false
		check.Note = "could not open MCP stdout: " + err.Error()
		return check
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		check.OK = false
		check.Note = "could not start `mcp`: " + err.Error()
		return check
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	_, _ = io.WriteString(stdin, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"golang-anything-doctor","version":"1"}}}`+"\n")
	_ = stdin.Close()
	type reply struct {
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	lines := make(chan string, 1)
	go func() {
		reader := bufio.NewReader(stdout)
		line, _ := reader.ReadString('\n')
		lines <- line
	}()
	select {
	case <-ctx.Done():
		check.OK = false
		check.Note = "MCP server did not answer initialize in 4s"
	case line := <-lines:
		if strings.TrimSpace(line) == "" {
			check.OK = false
			check.Note = "MCP server closed before answering initialize"
			break
		}
		var got reply
		if err := json.Unmarshal([]byte(line), &got); err != nil {
			check.OK = false
			check.Note = "MCP server answered with invalid JSON"
			break
		}
		if len(got.Result) == 0 || string(got.Result) == "null" {
			check.OK = false
			check.Note = "MCP initialize did not return a result"
			if len(got.Error) > 0 {
				check.Note += ": " + string(got.Error)
			}
			break
		}
		check.Note = "initialize answered"
	}
	return check
}
