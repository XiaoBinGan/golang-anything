package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/process"
)

// appSandbox is the host sandbox an app recording's original runs in. Only
// the original process is wrapped: the recorder, its HTTP driver, effect
// sinks and database helpers all stay outside.
type appSandbox struct {
	// Repo is the application's repository; it is readable, never writable.
	Repo string
	// Loopback keeps localhost open on systems whose sandbox supports it. An
	// HTTP server or effect sinks need it; on Linux it cannot be combined
	// with the sandbox and process.Sandbox.Wrap fails with upstream's message.
	Loopback bool
	// Scratch is a folder the original may write to, and its temporary
	// directory. Empty asks for a private temporary folder for one run, which
	// wrap removes when the run ends. HTTP servers pass the folder they already
	// own (and remove when the server stops).
	Scratch string
}

// wrap puts cmd inside the sandbox and returns a cleanup for the private
// scratch folder. The command's environment, stdio, working directory and
// cancellation stay the caller's: wrapping changes only how the original is
// started.
func (s *appSandbox) wrap(cmd *exec.Cmd) (func(), error) {
	if s == nil {
		return func() {}, nil
	}
	cleanup := func() {}
	scratch := s.Scratch
	if scratch == "" {
		dir, err := os.MkdirTemp("", "golang-anything-app-sandbox-*")
		if err != nil {
			return nil, err
		}
		scratch = dir
		cleanup = func() { _ = os.RemoveAll(dir) }
	}
	// The original may write its temporary files below the scratch folder on
	// every supported system, not only where bubblewrap sets TMPDIR itself.
	cmd.Env = replaceSandboxEnv(cmd.Env, "TMPDIR", scratch)
	writable := sandboxCacheDirs(s.Repo, cmd)
	sandbox := &process.Sandbox{
		ReadOnly: s.Repo,
		Scratch:  scratch,
		Writable: writable,
		Loopback: s.Loopback,
	}
	if err := sandbox.Wrap(cmd, true); err != nil {
		cleanup()
		return nil, err
	}
	return cleanup, nil
}

// replaceSandboxEnv sets name=value in env, replacing any earlier value so
// the sandbox's temporary directory wins over the recorder's environment.
func replaceSandboxEnv(env []string, name, value string) []string {
	entry := name + "=" + value
	out := make([]string, 0, len(env)+1)
	for _, item := range env {
		if strings.HasPrefix(item, name+"=") {
			continue
		}
		out = append(out, item)
	}
	return append(out, entry)
}

// sandboxCacheDirs lists the runtime cache folders needed to start an
// original inside a read-only file system. A cache folder that contains the
// repository is left out: allowing it would make the repository writable
// again, since the sandbox's later allow rules win over the repository deny.
func sandboxCacheDirs(repo string, cmd *exec.Cmd) []string {
	repoReal := canonicalSandboxPath(repo)
	var candidates []string
	for _, name := range []string{
		"GOCACHE", "GOMODCACHE", "GOPATH", "GOTMPDIR",
		"XDG_CACHE_HOME", "CARGO_HOME", "PIP_CACHE_DIR", "PYTHONPYCACHEPREFIX",
		"NPM_CONFIG_CACHE", "npm_config_cache", "NUGET_PACKAGES",
		"DOTNET_CLI_HOME", "GRADLE_USER_HOME",
	} {
		if value := os.Getenv(name); value != "" {
			candidates = append(candidates, value)
		}
	}
	if dir, err := os.UserCacheDir(); err == nil {
		candidates = append(candidates, dir)
	}
	if program := sandboxProgram(cmd); program == "go" || program == "go.exe" {
		// `go run` compiles as the original. Its default caches live outside the
		// environment; ask go itself where they are before wrapping it.
		if out, err := exec.Command("go", "env", "GOCACHE", "GOMODCACHE", "GOPATH").Output(); err == nil {
			for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
				candidates = append(candidates, strings.TrimSpace(line))
			}
		}
	}
	seen := map[string]bool{}
	var dirs []string
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		abs, err := filepath.Abs(candidate)
		if err != nil {
			continue
		}
		if err := os.MkdirAll(abs, 0o755); err != nil {
			continue
		}
		real := canonicalSandboxPath(abs)
		if real == repoReal || dirContainsSandbox(real, repoReal) {
			continue
		}
		if seen[real] {
			continue
		}
		seen[real] = true
		dirs = append(dirs, real)
	}
	return dirs
}

func canonicalSandboxPath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	return abs
}

func dirContainsSandbox(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)))
}

func sandboxProgram(cmd *exec.Cmd) string {
	program := cmd.Path
	if program == "" && len(cmd.Args) > 0 {
		program = cmd.Args[0]
	}
	return strings.ToLower(filepath.Base(program))
}
