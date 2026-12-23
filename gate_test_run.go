package main

import (
	"fmt"
	"os/exec"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/toolchain"
)

// goTestReview is the gate's test-execution check. Upstream gate runs the original's test
// command after comparing the saved test counts; Go ports have no cargo test, so run the
// counterpart that proves the port's own tests actually pass.
type goTestReview struct {
	Passed bool
	Detail string
	Fix    string
}

func (r *goTestReview) failureLine() string {
	if r == nil {
		return ""
	}
	line := r.Detail
	if r.Fix != "" {
		line += "; " + r.Fix
	}
	return strings.TrimSpace(line)
}

// checkGateGoTest runs the port module's tests without using the test result cache. The count
// review only notices tests being removed; this check notices the remaining ones failing.
func checkGateGoTest(crateDir string) *goTestReview {
	cmd := exec.Command(toolchain.Go(), "test", "-count=1", "./...")
	cmd.Dir = crateDir
	output, err := cmd.CombinedOutput()
	if err == nil {
		return &goTestReview{Passed: true, Detail: "go test ./... passed"}
	}
	detail := fmt.Sprintf("go test ./... failed: %v", err)
	if tail := lastCommandLines(output, 40); tail != "" {
		detail += "\n" + tail
	}
	return &goTestReview{
		Passed: false,
		Detail: detail,
		Fix:    "fix the failing tests, then run gate again",
	}
}

// lastCommandLines keeps the actionable end of a test failure instead of a whole build log.
func lastCommandLines(output []byte, max int) string {
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if max > 0 && len(lines) > max {
		lines = lines[len(lines)-max:]
	}
	return strings.Join(lines, "\n")
}
