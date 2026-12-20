package spec

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"sort"
	"strings"
)

// RunCase is a spec/cases JSON file.
type RunCase struct {
	Name   string   `json:"name"`
	Args   []string `json:"args"`
	Stdout string   `json:"stdout"`
}

// RunOutcome is the result of running the app's cases.
type RunOutcome struct {
	Cases  int      `json:"cases"`
	Passed int      `json:"passed"`
	Failed []string `json:"failed,omitempty"`
	OK     bool     `json:"ok"`
}

// RunCases executes `go run .` in dir for every spec case and compares stdout.
func RunCases(dir string) (RunOutcome, error) { return RunCasesFor(dir, nil) }

// RunCasesFor is RunCases restricted to the named cases (all when only is
// empty). Unknown names are rejected rather than silently skipped.
func RunCasesFor(dir string, only []string) (RunOutcome, error) {
	files, err := CaseFiles(dir)
	if err != nil {
		return RunOutcome{}, err
	}
	if len(files) == 0 {
		return RunOutcome{}, fmt.Errorf("spec: no cases in %s/spec/cases", dir)
	}
	selected := make(map[string]bool, len(only))
	for _, name := range only {
		selected[name] = true
	}
	if len(selected) > 0 {
		existing := make(map[string]bool, len(files))
		for _, name := range files {
			existing[name] = true
		}
		var unknown []string
		seen := make(map[string]bool, len(only))
		for _, name := range only {
			if !existing[name] && !seen[name] {
				seen[name] = true
				unknown = append(unknown, name)
			}
		}
		if len(unknown) > 0 {
			sort.Strings(unknown)
			return RunOutcome{}, fmt.Errorf("spec: named cases not found: %s", strings.Join(unknown, ", "))
		}
	}
	var out RunOutcome
	for _, name := range files {
		if len(selected) > 0 && !selected[name] {
			continue
		}
		_, c, err := loadCaseFile(dir, name)
		if err != nil {
			return RunOutcome{}, err
		}
		out.Cases++
		cmd := exec.Command("go", append([]string{"run", "."}, c.Args...)...)
		cmd.Dir = dir
		got, err := cmd.Output()
		if err != nil || string(got) != c.Stdout {
			out.Failed = append(out.Failed, name)
			continue
		}
		out.Passed++
	}
	out.OK = len(out.Failed) == 0 && out.Cases > 0
	return out, nil
}

// CheckResult is the structured result of a spec check, optionally including
// the executed cases. Callers can render JSON() once as the whole output.
type CheckResult struct {
	Check Outcome     `json:"check"`
	Run   *RunOutcome `json:"run,omitempty"`
}

// OK reports whether the check passed and, when cases were run, every case
// passed.
func (r CheckResult) OK() bool {
	if !r.Check.OK {
		return false
	}
	return r.Run == nil || r.Run.OK
}

// JSON renders the result.
func (r CheckResult) JSON() ([]byte, error) { return json.MarshalIndent(r, "", "  ") }

// CheckWithRun verifies the spec and, when run is true and the check passes,
// executes the selected approved cases. It prints nothing; a caller can emit
// JSON() as one document. A failed check leaves Run nil and does not execute
// unapproved or changed cases.
func CheckWithRun(dir string, only []string, run bool) (CheckResult, error) {
	o, err := Check(dir, only)
	if err != nil {
		return CheckResult{}, err
	}
	res := CheckResult{Check: o}
	if !run || !o.OK {
		return res, nil
	}
	ro, err := RunCasesFor(dir, only)
	if err != nil {
		return CheckResult{}, err
	}
	res.Run = &ro
	return res, nil
}
