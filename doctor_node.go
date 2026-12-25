package main

import (
	"fmt"
	"os/exec"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

// doctorCheck is one line of doctor's report. It stays here so the project Node
// check can be tested directly, and runDoctor keeps the same JSON field names.
// Optional failures are reported but do not fail doctor, as upstream's optional checks do.
type doctorCheck struct {
	Name     string `json:"name"`
	OK       bool   `json:"ok"`
	Optional bool   `json:"optional,omitempty"`
	Version  string `json:"version,omitempty"`
	Note     string `json:"note,omitempty"`
	Fix      string `json:"fix,omitempty"`
}

func requirementParts(results []ts.RequirementResult) (met, missed, unread []string) {
	for _, result := range results {
		label := fmt.Sprintf("`%s` (%s in %s)", result.Spec, result.Source, result.File)
		switch result.Status {
		case ts.RequirementMet:
			met = append(met, label)
		case ts.RequirementMissed:
			missed = append(missed, label)
		default:
			unread = append(unread, label)
		}
	}
	return met, missed, unread
}

// nodeProjectCheck ports upstream doctor::node_project_check: a present Node is
// compared with every nearest requirement, and a missing Node or a project with
// no pins produces no check. Mismatches and unreadable ranges are optional
// failures in upstream; doctor's existing bool shape reports both as not OK.
func nodeProjectCheck(dir, nodeVersion string) (doctorCheck, bool) {
	nodeVersion = strings.TrimSpace(nodeVersion)
	if nodeVersion == "" {
		return doctorCheck{}, false
	}
	results := ts.CheckRequirements(dir, nodeVersion)
	if len(results) == 0 {
		return doctorCheck{}, false
	}
	met, missed, unread := requirementParts(results)
	check := doctorCheck{Name: "node for this project", OK: true}
	switch {
	case len(missed) > 0:
		check.OK = false
		check.Note = fmt.Sprintf("node %s, the first on PATH and the one `record`, `diff`, `gate` and `bench` start, does not match %s", nodeVersion, strings.Join(missed, ", "))
		check.Fix = "put a matching Node first on PATH (`nvm use`, `fnm use`, `mise use node@...`), then record again so the recording is made under it"
	case len(unread) > 0:
		check.OK = false
		check.Note = fmt.Sprintf("node %s: could not read %s", nodeVersion, strings.Join(unread, ", "))
		check.Fix = fmt.Sprintf("check by hand that node %s is the one the project asks for", nodeVersion)
	default:
		check.Note = fmt.Sprintf("node %s matches %s", nodeVersion, strings.Join(met, ", "))
	}
	return check, true
}

func runningNodeVersion() string {
	raw, err := exec.Command("node", "--version").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// analyzeNodeWarnings reports project Node pins that analyze cannot satisfy or
// read. It only starts Node when the project actually declares requirements.
func analyzeNodeWarnings(root string) []string {
	if len(ts.Requirements(root)) == 0 {
		return nil
	}
	nodeVersion := runningNodeVersion()
	if nodeVersion == "" {
		return nil
	}
	_, missed, unread := requirementParts(ts.CheckRequirements(root, nodeVersion))
	var warnings []string
	if len(missed) > 0 {
		warnings = append(warnings, "node "+nodeVersion+" does not match "+strings.Join(missed, ", ")+"; put a matching Node first on PATH before recording")
	}
	if len(unread) > 0 {
		warnings = append(warnings, "node "+nodeVersion+": could not read "+strings.Join(unread, ", ")+"; check by hand that it is the version the project asks for")
	}
	return warnings
}
