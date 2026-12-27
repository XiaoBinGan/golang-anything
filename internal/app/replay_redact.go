package app

import "strings"

// redactOutcomeFailures replaces every failed case name by its stable hash and
// keeps only the category of the difference. Recorded outputs, arguments, file
// contents and fixture paths never enter a redacted result or its report.
func redactOutcomeFailures(out *Outcome) {
	if out == nil {
		return
	}
	for i, failure := range out.Failed {
		out.Failed[i] = redactReplayFailure(failure)
	}
}

func redactReplayFailure(failure string) string {
	name, why, _ := strings.Cut(failure, ": ")
	if name == "" {
		name = failure
	}
	return shadowHash(name) + ": " + replayFailureShape(why)
}

// replayFailureShape names the kind of difference without any value. These
// categories are the stable part of the CLI and HTTP replay diagnostics.
func replayFailureShape(why string) string {
	lower := strings.ToLower(why)
	switch {
	case strings.Contains(lower, "stdout"):
		return "stdout differs"
	case strings.Contains(lower, "stderr"):
		return "stderr differs"
	case strings.Contains(lower, "effects"):
		return "effects differs"
	case strings.Contains(lower, "header"):
		return "header differs"
	case strings.Contains(lower, "body"):
		return "body differs"
	case strings.Contains(lower, "status"):
		return "status differs"
	case strings.Contains(lower, "exit"):
		return "exit differs"
	default:
		return "differs"
	}
}
