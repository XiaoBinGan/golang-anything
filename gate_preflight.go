package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/audit"
	"github.com/XiaoBinGan/golang-anything/internal/diff"
	"github.com/XiaoBinGan/golang-anything/internal/knownfailures"
)

// gatePreflightFailure turns every recording, manifest, driver and generated-file error found
// before replay into one failed gate check. Upstream reports broken recordings as a "recording"
// check and still emits a complete GateOutcome; gate must not drop its JSON/JUnit receipt just
// because the replay cannot start. The error lines retain their own command-specific wording.
func gatePreflightFailure(crate string, problems []error, junitOut string, asJSON, jsonEvents bool) error {
	lines := make([]string, 0, len(problems))
	for _, problem := range problems {
		if problem == nil {
			continue
		}
		line := strings.TrimSpace(problem.Error())
		line = strings.TrimPrefix(line, "gate: ")
		if line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return nil
	}
	detail := strings.Join(lines, "\n")
	checks := []audit.GateCheck{
		{
			Name: "recording", Passed: false, Detail: detail,
			Fix: "restore the recording and generated files as `record` wrote them, or record again, then gate again",
		},
		{
			Name: "behavior", Passed: false,
			Detail: "not run: the pre-replay checks failed, so no recorded case was compared",
			Fix:    "clear the recording problems above, then gate again",
		},
	}
	return emitEarlyGateVerdict(crate, checks, junitOut, asJSON, jsonEvents, fmt.Errorf("gate: recording: %s", detail))
}

// gateReplayFailure keeps a failed replay (missing port, a driver that cannot build, or a
// harness error) inside the same complete verdict shape. Without it a JSON consumer gets a bare
// command error and no failed behavior check, unlike upstream's gate.
func gateReplayFailure(crate string, replayErr error, junitOut string, asJSON, jsonEvents bool) error {
	if replayErr == nil {
		return nil
	}
	checks := []audit.GateCheck{{
		Name: "behavior", Passed: false, Detail: replayErr.Error(),
		Fix: "fix the replay error, then gate again",
	}}
	return emitEarlyGateVerdict(crate, checks, junitOut, asJSON, jsonEvents, fmt.Errorf("gate: behavior: %w", replayErr))
}

// emitEarlyGateVerdict saves and prints a complete failed gate outcome for errors that occur
// before the normal post-replay check pipeline. JUnit output is still produced when possible,
// and its write error becomes another failed check.
func emitEarlyGateVerdict(crate string, checks []audit.GateCheck, junitOut string, asJSON, jsonEvents bool, verdict error) error {
	if junitOut != "" {
		if err := os.WriteFile(junitOut, gateJUnitForChecks(checks), 0o644); err != nil {
			checks = append(checks, audit.GateCheck{
				Name: "junit", Passed: false, Detail: err.Error(),
				Fix: "make the JUnit output path writable, then gate again",
			})
		}
	}
	outcome := gateAuditOutcome(diff.Outcome{}, checks, nil, nil, false)
	// No recorded case was compared, so there is no progress summary to save. Upstream's
	// converter rejects a zero-case progress object rather than guessing what it means.
	result := saveLastGateOutcome(crate, outcome)
	_ = knownfailures.Append(crate, knownfailures.Run{
		At:      time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		Passing: 0, KnownFailing: 0, Failing: 0, Total: 0, Passed: false,
	})
	switch {
	case jsonEvents:
		for _, check := range checks {
			_ = printGateCheckEvent(check)
		}
		_ = printGateEventResult(result)
	case asJSON:
		_ = printGateResultJSON(result)
	default:
		fmt.Print(gateChecksText(checks, false))
	}
	audit.Gate(crate, outcome)
	return verdictError{verdict}
}
