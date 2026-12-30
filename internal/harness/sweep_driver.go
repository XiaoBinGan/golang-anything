package harness

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/nodeflags"
)

// The sweep script is assembled from the upstream batch driver and the value
// codec it expects. Keeping the JavaScript in files makes the codec and the
// timing rules reviewable as JavaScript instead of Go string escapes.

//go:embed sweep_codec.mjs
var sweepCodecJS string

//go:embed batch_sweep.mjs
var batchSweepJS string

//go:embed sweep_driver.mjs
var sweepDriverJS string

//go:embed sweep_resolve.mjs
var sweepResolveJS string

const sweepRegisterJS = `import { register } from 'node:module'
register('./sweep-resolve.mjs', import.meta.url)
`

// runSweepTimings writes the same driver upstream's run_bench_js embeds, runs
// it against the crate's original sources and index.cjs, and returns the
// timings. The result path belongs to this run only, so a process that exits
// before writing cannot leave an earlier green timing to be accepted.
func runSweepTimings(opts BenchOptions, manifest SweepManifest, config SweepDriverConfig) ([]byte, error) {
	dir, err := filepath.Abs(opts.CrateDir)
	if err != nil {
		return nil, err
	}
	work := filepath.Join(dir, workDir)
	if err := os.MkdirAll(work, 0o755); err != nil {
		return nil, err
	}
	casesPath := filepath.Join(dir, "cases.jsonl")
	if _, err := os.Stat(casesPath); err != nil {
		return nil, fmt.Errorf("no cases.jsonl in %s (run `golang-anything record` first): %w", dir, err)
	}
	nativePath := filepath.Join(dir, "index.cjs")

	root := manifest.root
	if root == "" {
		root = dir
	}
	functions := make(map[string]string, len(manifest.Exports))
	for _, export := range manifest.Exports {
		file := export.File
		if file == "" {
			file = manifest.unit
		}
		if !filepath.IsAbs(file) {
			file = filepath.Join(root, file)
		}
		file, err = filepath.Abs(file)
		if err != nil {
			return nil, err
		}
		functions[export.Name] = file
	}
	settings := struct {
		Functions map[string]string `json:"functions"`
		Sweep     SweepDriverConfig `json:"sweep"`
	}{Functions: functions, Sweep: config}
	// An empty size ladder asks the driver to choose its defaults. JSON must
	// carry [] rather than null for the driver's Array.isArray check.
	if settings.Sweep.Sizes == nil {
		settings.Sweep.Sizes = []int{}
	}
	modules, err := json.Marshal(settings)
	if err != nil {
		return nil, err
	}
	modulesPath := filepath.Join(work, "batch-sweep-modules.json")
	if err := os.WriteFile(modulesPath, modules, 0o644); err != nil {
		return nil, err
	}

	scriptPath := filepath.Join(work, "batch-sweep.mjs")
	script := sweepCodecJS + "\n" + batchSweepJS + "\n" + sweepDriverJS
	if err := os.WriteFile(scriptPath, []byte(script), 0o644); err != nil {
		return nil, err
	}
	resolvePath := filepath.Join(work, "sweep-resolve.mjs")
	if err := os.WriteFile(resolvePath, []byte(sweepResolveJS), 0o644); err != nil {
		return nil, err
	}
	registerPath := filepath.Join(work, "sweep-register.mjs")
	if err := os.WriteFile(registerPath, []byte(sweepRegisterJS), 0o644); err != nil {
		return nil, err
	}
	out, err := FreshResult(dir, "batch-sweep")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(out) }()

	// The sweep runs many rounds; remember the flag probe under work/ instead of paying
	// node --help in every round. ArgsCached re-probes when the node executable changes.
	args := append([]string{}, nodeflags.ArgsCached(work)...)
	args = append(args, "--import", registerPath)
	args = append(args, opts.NodeArgs...)
	args = append(args, scriptPath, modulesPath, nativePath, casesPath, out, strconv.Itoa(opts.MinMS))
	cmd := exec.Command("node", args...)
	cleanup, err := ScratchCwd(cmd)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	if opts.ResolveFrom != "" {
		resolved, err := canonicalPath(opts.ResolveFrom)
		if err != nil {
			return nil, fmt.Errorf("resolving %s: %w", opts.ResolveFrom, err)
		}
		cmd.Env = append(os.Environ(), "GOLANG_ANYTHING_RESOLVE_FROM="+resolved)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		status := "could not start"
		if cmd.ProcessState != nil {
			status = cmd.ProcessState.String()
		}
		return nil, fmt.Errorf("node failed (%s):\n%s", status,
			strings.Join(lastStderrLines(stderr.String(), 25), "\n"))
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf(
				"the batch sweep driver wrote no timings this run, so nothing was timed: %w", err)
		}
		return nil, err
	}
	return raw, nil
}
