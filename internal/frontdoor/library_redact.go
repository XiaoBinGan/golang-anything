package frontdoor

import "strings"

// redactLibraryReplay keeps the failure count and problem fields while replacing
// case names, arguments and replay detail with stable hashes or shapes. The
// report written from this outcome therefore cannot repeat recorded values.
func redactLibraryReplay(outcome LibraryReplayOutcome) LibraryReplayOutcome {
	for i := range outcome.Failures {
		failure := &outcome.Failures[i]
		failure.Case = fnv1a64Hex([]byte(failure.Case))
		if len(failure.Args) > 0 {
			failure.Args = []string{fnv1a64Hex([]byte(strings.Join(failure.Args, "\x00")))}
		}
		for j := range failure.Problems {
			failure.Problems[j].Detail = "shape differs\n"
		}
	}
	return outcome
}
