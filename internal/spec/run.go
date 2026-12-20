package spec

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
func RunCases(dir string) (RunOutcome, error) {
	files, err := CaseFiles(dir)
	if err != nil {
		return RunOutcome{}, err
	}
	if len(files) == 0 {
		return RunOutcome{}, fmt.Errorf("spec: no cases in %s/spec/cases", dir)
	}
	out := RunOutcome{Cases: len(files)}
	for _, name := range files {
		raw, err := os.ReadFile(filepath.Join(dir, "spec", "cases", name+".json"))
		if err != nil {
			return RunOutcome{}, err
		}
		var c RunCase
		if err := json.Unmarshal(raw, &c); err != nil {
			return RunOutcome{}, fmt.Errorf("%s: %w", name, err)
		}
		cmd := exec.Command("go", append([]string{"run", "."}, c.Args...)...)
		cmd.Dir = dir
		got, err := cmd.Output()
		if err != nil || string(got) != c.Stdout {
			out.Failed = append(out.Failed, name)
			continue
		}
		out.Passed++
	}
	out.OK = len(out.Failed) == 0
	return out, nil
}
