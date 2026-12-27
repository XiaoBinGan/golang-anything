// Sandboxing for commands that run the original. It is a port of upstream's
// process::Sandbox: bubblewrap on Linux and sandbox-exec on macOS give the
// original no network and keep its repository read-only while a scratch folder
// and the recording work folder stay writable.
package process

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Sandbox is the environment an original runs in for `record --sandbox` and
// `fuzz --sandbox`. ReadOnly is its repository; Scratch is a folder of the
// run's own; Writable holds any further folders it may write (the recording's
// work folder). Loopback keeps localhost open for HTTP recordings and local
// effect sinks.
type Sandbox struct {
	ReadOnly string
	Scratch  string
	Writable []string
	Loopback bool
}

// SandboxInstall is the hint shown when the sandbox tool is missing.
const SandboxInstall = "sandbox-exec ships with macOS at /usr/bin/sandbox-exec"

func sandboxCPU() uint64 {
	for _, name := range []string{"GOLANG_ANYTHING_SANDBOX_CPU", "RUST_ANYTHING_SANDBOX_CPU"} {
		if value, err := strconv.ParseUint(os.Getenv(name), 10, 64); err == nil && value > 0 {
			return value
		}
	}
	return 600
}

func sandboxMemoryMB() uint64 {
	for _, name := range []string{"GOLANG_ANYTHING_SANDBOX_MEMORY_MB", "RUST_ANYTHING_SANDBOX_MEMORY_MB"} {
		if value, err := strconv.ParseUint(os.Getenv(name), 10, 64); err == nil && value > 0 {
			return value
		}
	}
	return 4096
}

func sandboxTool() (string, error) {
	switch runtime.GOOS {
	case "darwin":
		const tool = "/usr/bin/sandbox-exec"
		if info, err := os.Stat(tool); err != nil || info.IsDir() {
			return "", fmt.Errorf("`--sandbox` needs sandbox-exec, which is missing: %s", SandboxInstall)
		}
		return tool, nil
	case "linux":
		tool, err := exec.LookPath("bwrap")
		if err != nil {
			return "", fmt.Errorf("`--sandbox` needs bubblewrap (`bwrap`), which is not on PATH; install it with `%s`, or run `golang-anything doctor`",
				"sudo apt install bubblewrap  (or `sudo dnf install bubblewrap`, `sudo pacman -S bubblewrap`)")
		}
		return tool, nil
	default:
		return "", fmt.Errorf("`--sandbox` runs on Linux (bubblewrap) and macOS (sandbox-exec), not on this system; record without it")
	}
}

// realDir is the absolute, symlink-free path used in the sandbox profile.
func realDir(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", path, err)
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", path, err)
	}
	return real, nil
}

// Wrap puts cmd inside the sandbox in place. The policy is built from absolute,
// symlink-free paths; a writable folder below the repository stays writable
// after the broader repository deny, because the later allow rule wins.
func (s *Sandbox) Wrap(cmd *exec.Cmd, inheritEnv bool) error {
	tool, err := sandboxTool()
	if err != nil {
		return err
	}
	if s.Loopback && runtime.GOOS == "linux" {
		return fmt.Errorf("`--sandbox` gives the original a network of its own on Linux (bubblewrap's --unshare-net), so no loopback is shared with golang-anything: it cannot reach a server's port (`--http`) or let the original reach local effect sinks (`--effects`). Record those without `--sandbox`; on macOS loopback stays open")
	}
	if cmd == nil {
		return fmt.Errorf("sandbox: nil command")
	}
	program := cmd.Path
	if program == "" && len(cmd.Args) > 0 {
		program = cmd.Args[0]
	}
	if program == "" {
		return fmt.Errorf("sandbox: the command has no program")
	}
	if strings.Contains(program, "=") {
		return fmt.Errorf("cannot run %s in the sandbox: `env` would read a program path with `=` as a variable", program)
	}
	if !filepath.IsAbs(program) {
		if found, err := exec.LookPath(program); err == nil {
			program = found
		} else if abs, absErr := filepath.Abs(program); absErr == nil {
			program = abs
		}
	}
	readOnly, err := realDir(s.ReadOnly)
	if err != nil {
		return err
	}
	scratch, err := realDir(s.Scratch)
	if err != nil {
		return err
	}
	dirs := []string{scratch}
	seen := map[string]bool{scratch: true}
	for _, dir := range s.Writable {
		real, realErr := realDir(dir)
		if realErr != nil {
			return realErr
		}
		if seen[real] {
			continue
		}
		dirs = append(dirs, real)
		seen[real] = true
	}
	originalArgs := append([]string{}, cmd.Args...)
	var argv []string
	var workingDir string
	if cmd.Dir != "" {
		if real, realErr := realDir(cmd.Dir); realErr == nil {
			workingDir = real
		} else {
			workingDir = cmd.Dir
		}
	}
	if runtime.GOOS == "darwin" {
		profile := `(version 1)(allow default)(deny network*)(deny file-write* (subpath (param "REPO")))`
		if s.Loopback {
			profile += `(allow network-outbound (remote ip "localhost:*"))` +
				`(allow network-inbound (local ip "localhost:*"))` +
				`(allow network-bind (local ip "localhost:*"))`
		}
		argv = append(argv, "-D", "REPO="+readOnly)
		for i, dir := range dirs {
			profile += fmt.Sprintf(`(allow file-write* (subpath (param "W%d")))`, i)
			argv = append(argv, "-D", fmt.Sprintf("W%d=%s", i, dir))
		}
		argv = append(argv, "-p", profile)
	} else {
		argv = append(argv, "--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc")
		for _, dir := range dirs {
			argv = append(argv, "--bind", dir, dir)
		}
		argv = append(argv, "--unshare-net", "--unshare-pid", "--unshare-ipc", "--die-with-parent", "--new-session")
		argv = append(argv, "--setenv", "TMPDIR", scratch)
		if workingDir != "" {
			argv = append(argv, "--chdir", workingDir)
		}
		argv = append(argv, "--")
	}
	script := fmt.Sprintf("ulimit -t %d", sandboxCPU())
	if runtime.GOOS == "linux" {
		script += fmt.Sprintf(" && ulimit -d %d", sandboxMemoryMB()*1024)
	}
	script += ` || exit 126; exec /usr/bin/env "$@"`
	argv = append(argv, "/bin/sh", "-c", script, "sh", program)
	if len(originalArgs) > 1 {
		argv = append(argv, originalArgs[1:]...)
	}
	env := cmd.Env
	if !inheritEnv && env == nil {
		env = []string{}
	}
	cmd.Path = tool
	cmd.Args = append([]string{tool}, argv...)
	cmd.Env = env
	if workingDir != "" {
		cmd.Dir = workingDir
	}
	return nil
}

// SandboxReady reports what `--sandbox` runs with on this machine, or why it
// cannot start. It wraps `true` the same way a recording is wrapped, so a
// sandbox tool that is installed but cannot create its sandbox fails before
// the recording starts.
func SandboxReady() (string, error) {
	tool, err := sandboxTool()
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "golang-anything-sandbox-check-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	cmd := exec.Command("true")
	cmd.Dir = dir
	sandbox := Sandbox{ReadOnly: dir, Scratch: dir}
	if err := sandbox.Wrap(cmd, true); err != nil {
		return "", err
	}
	out, err := RunOutput(cmd, 60*time.Second)
	if err != nil {
		return "", err
	}
	if !out.Success() {
		return "", fmt.Errorf("%s is installed but could not start a sandbox: %s", tool, strings.TrimSpace(out.StderrText()))
	}
	return tool, nil
}
