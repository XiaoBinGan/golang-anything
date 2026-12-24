package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/audit"
)

// gateCheckOutcome is the stable outcome name upstream's Check serializes. Go checks carry only
// passed and skipped, which cover the upstream outcomes the Go gate can report.
func gateCheckOutcome(check audit.GateCheck) string {
	if check.Skipped {
		return "not_run"
	}
	if check.Passed {
		return "passed"
	}
	return "failed"
}

// gateChecksText renders the checks of a GateOutcome the way upstream's gate text does: one
// aligned line per check, continuation lines and advice indented under its detail, and the final
// verdict. Only a check that did not pass (or did not run) prints its fix and owner options, so a
// green gate does not offer instructions for work it already did.
func gateChecksText(checks []audit.GateCheck, passed bool) string {
	var out strings.Builder
	width := 0
	for _, check := range checks {
		if len(check.Name) > width {
			width = len(check.Name)
		}
	}
	for _, check := range checks {
		mark := "pass"
		switch {
		case check.Skipped:
			mark = "skip"
		case !check.Passed:
			mark = "FAIL"
		}
		lines := strings.Split(check.Detail, "\n")
		fmt.Fprintf(&out, "%s  %-*s %s\n", mark, width, check.Name, lines[0])
		if check.Passed && !check.Skipped {
			continue
		}
		indent := strings.Repeat(" ", len(mark)+2+width+1)
		for _, line := range lines[1:] {
			fmt.Fprintf(&out, "%s%s\n", indent, line)
		}
		if check.Fix != "" {
			fmt.Fprintf(&out, "%sfix: %s\n", indent, check.Fix)
		}
		if check.OwnerOptions != "" {
			fmt.Fprintf(&out, "%sonly the owner decides: %s\n", indent, check.OwnerOptions)
		}
	}
	if passed {
		out.WriteString("Gate passed.\n")
	} else {
		out.WriteString("Gate failed.\n")
	}
	return out.String()
}

// gateCheckEvent is one `gate --json-events` check line. The upstream stream carries only the
// check's name, pass state and detail; the final result line carries the complete outcome.
type gateCheckEvent struct {
	Event  string `json:"event"`
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	Detail string `json:"detail"`
}

// gateEventResult is the whole saved gate result with the `result` event discriminator. It is
// flattened so its fields are the same as `gate --json`, not nested under a result key.
type gateEventResult struct {
	lastGateResult
	Event string `json:"event"`
}

func printGateCheckEvent(check audit.GateCheck) error {
	raw, err := json.Marshal(gateCheckEvent{
		Event: "check", Name: check.Name, Passed: check.Passed, Detail: check.Detail,
	})
	if err != nil {
		return err
	}
	fmt.Println(string(raw))
	return nil
}

func printGateResultJSON(result lastGateResult) error {
	raw, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(raw))
	return nil
}

func printGateEventResult(result lastGateResult) error {
	raw, err := json.Marshal(gateEventResult{lastGateResult: result, Event: "result"})
	if err != nil {
		return err
	}
	fmt.Println(string(raw))
	return nil
}
