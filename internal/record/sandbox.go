package record

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/process"
)

// recordScratch is the folder a recorder runs in when the caller did not name
// one. It keeps an original that writes a relative path from writing into the
// folder the person ran the command from.
func recordScratch(work string) (string, error) {
	dir := filepath.Join(work, "scratch")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

// prepareRecordCommand gives a recorder its own working directory and, when
// asked, puts it inside the sandbox.
func prepareRecordCommand(cmd *exec.Cmd, opts Options, work string) error {
	if cmd.Dir == "" {
		dir, err := recordScratch(work)
		if err != nil {
			return err
		}
		cmd.Dir = dir
	}
	return sandboxRecordCommand(cmd, opts, work)
}

// sandboxRecordCommand puts a recorder about to run the original inside the
// host sandbox. The unit's repository is read-only; the recording work folder
// and a scratch folder below it stay writable, as do the caches and build
// folders the language runtime needs to start the already-built harness.
func sandboxRecordCommand(cmd *exec.Cmd, opts Options, work string) error {
	if !opts.Sandbox {
		return nil
	}
	if len(opts.Unit.Files) == 0 {
		return fmt.Errorf("record --sandbox needs the unit's file to know which repository to keep read-only")
	}
	scratch, err := recordScratch(work)
	if err != nil {
		return err
	}
	root := planRoot(opts.CrateDir, opts.Unit.Files[0])
	writable := []string{work}
	existing := func(path string) {
		if path == "" {
			return
		}
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			writable = append(writable, path)
		}
	}
	runtimeName, _ := runtimeFor(opts.Unit.Files[0])
	switch runtimeName {
	case "go":
		// `go run` compiles the generated recorder for the original package. Its caches
		// live outside the repository; denying those writes would stop the recorder
		// before it could call the original.
		if raw, err := exec.Command("go", "env", "GOCACHE", "GOMODCACHE", "GOPATH").Output(); err == nil {
			for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
				existing(strings.TrimSpace(line))
			}
		}
	case "rust":
		// A cargo harness builds inside .golang-anything and runs from there. Only that
		// generated folder and its target directory are writable; the unit's source
		// tree stays read-only.
		harness := filepath.Join(root, harnessDir)
		existing(harness)
		target := filepath.Join(harness, "target")
		if err := os.MkdirAll(target, 0o755); err == nil {
			writable = append(writable, target)
		}
		existing(filepath.Join(root, "target"))
	}
	sandbox := &process.Sandbox{
		ReadOnly: root,
		Scratch:  scratch,
		Writable: writable,
	}
	return sandbox.Wrap(cmd, true)
}
