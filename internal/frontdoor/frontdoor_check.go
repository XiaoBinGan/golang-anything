package frontdoor

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/XiaoBinGan/golang-anything/internal/app"
	"github.com/XiaoBinGan/golang-anything/internal/process"
)

// CheckOutcome is the result of building a generated front door and replaying
// the recorded cases against the binary. The library scaffold keeps its own
// richer LibraryReplayOutcome; CLI and HTTP front doors report this shape.
type CheckOutcome struct {
	Kind    AppKind  `json:"kind"`
	Binary  string   `json:"binary"`
	Cases   int      `json:"cases"`
	Passed  int      `json:"passed"`
	Failed  []string `json:"failed,omitempty"`
	Seconds float64  `json:"seconds"`
}

// BuildFrontDoorBinary compiles a generated CLI or HTTP front door in dir and
// returns the executable path. The binary name follows the library package
// naming rule so spaces and punctuation in a project name stay valid.
func BuildFrontDoorBinary(dir, name string) (string, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	binaryName := LibraryPackageName(name)
	if binaryName == "" {
		binaryName = "frontdoor"
	}
	if runtime.GOOS == "windows" {
		binaryName += ".exe"
	}
	binary := filepath.Join(root, binaryName)
	cmd := exec.Command("go", "build", "-o", binary, ".")
	cmd.Dir = root
	out, err := process.RunOutput(cmd, process.Build)
	if err != nil {
		return "", fmt.Errorf("building front door in %s: %w", root, err)
	}
	if !out.Success() {
		return "", fmt.Errorf("building front door in %s failed:\n%s", root, out.StderrText())
	}
	if _, err := os.Stat(binary); err != nil {
		return "", fmt.Errorf("building front door in %s produced no binary: %w", root, err)
	}
	return binary, nil
}

// CheckFrontDoor builds a generated CLI or HTTP front door and replays the
// repository's recorded cases against it. A failed case is returned in the
// outcome; only a build or replay setup error is returned as an error.
func CheckFrontDoor(repo, frontDoor string) (CheckOutcome, error) {
	dir, err := filepath.Abs(frontDoor)
	if err != nil {
		return CheckOutcome{}, err
	}
	state, err := loadStateDir(dir)
	if err != nil {
		return CheckOutcome{}, err
	}
	outcome := CheckOutcome{Kind: state.Kind}
	switch state.Kind {
	case AppLibrary:
		built, err := BuildLibrary(dir, "")
		if err != nil {
			return outcome, err
		}
		outcome.Binary = built.Target
		replay, err := ReplayLibrary(dir, LibraryReplayOptions{})
		if err != nil {
			return outcome, err
		}
		outcome.Cases, outcome.Passed = replay.Total, replay.Passed
		for _, failure := range replay.Failures {
			outcome.Failed = append(outcome.Failed, failure.Case)
		}
		return outcome, nil
	case AppHTTP, AppCLI:
	default:
		return outcome, fmt.Errorf("front door in %s has unknown kind %q", dir, state.Kind)
	}
	binary, err := BuildFrontDoorBinary(dir, state.Name)
	if err != nil {
		return outcome, err
	}
	outcome.Binary = binary
	if state.Kind == AppHTTP {
		res, err := app.ReplayHTTP(repo, app.HTTPReplayOptions{Build: app.ShellQuote(binary)})
		if err != nil {
			return outcome, err
		}
		outcome.Cases, outcome.Passed, outcome.Failed = res.Cases, res.Passed, res.Failed
		outcome.Seconds = res.Seconds
		return outcome, nil
	}
	res, err := app.Replay(app.Options{Repo: repo, Command: binary})
	if err != nil {
		return outcome, err
	}
	outcome.Cases, outcome.Passed, outcome.Failed = res.Cases, res.Passed, res.Failed
	outcome.Seconds = res.Seconds
	return outcome, nil
}
