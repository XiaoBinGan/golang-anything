package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/audit"
	"github.com/XiaoBinGan/golang-anything/internal/fuzz"
	"github.com/XiaoBinGan/golang-anything/internal/knownfailures"
)

// heldOutCasesDefault is upstream gate.rs's HELD_OUT_CASES: every gate asks for fresh
// inputs per export unless the caller turns that off. Existing fixtures whose original is not
// one of the languages the upstream gate exercises are reported as not run, so adopting the
// upstream default does not make unsupported crates fail or start an unexpected toolchain.
const heldOutCasesDefault = 50

// heldOutAutoSupported reports whether the default held-out check has a tested original-side
// runner for this unit. An explicit --heldout/--held-out-cases still runs the Go fuzz runner
// for other languages; this guard only keeps the new upstream default compatible with existing
// fixtures. TypeScript/JavaScript and Python are the two unit families upstream v6.3.0 tests.
func heldOutAutoSupported(crateDir string) bool {
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return false
	}
	var manifest struct {
		Unit string `json:"unit"`
	}
	if json.Unmarshal(raw, &manifest) != nil {
		return false
	}
	switch strings.ToLower(filepath.Ext(manifest.Unit)) {
	case ".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs", ".py", ".pyi":
		return true
	default:
		return false
	}
}

// heldOutNotRunDetail names the missing runner instead of pretending the unit had no fresh
// inputs. This mirrors upstream fuzz::unsupported, where the gate skips rather than fails.
func heldOutNotRunDetail(crateDir string) string {
	unit := "the unit"
	if raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json")); err == nil {
		var manifest struct {
			Unit string `json:"unit"`
		}
		if json.Unmarshal(raw, &manifest) == nil && manifest.Unit != "" {
			unit = filepath.ToSlash(manifest.Unit)
		}
	}
	return fmt.Sprintf(
		"skipped: held-out inputs are only tested by default for TypeScript/JavaScript and Python units, and this one is %s; the recorded cases are the only inputs checked",
		unit,
	)
}

// heldOutOffCheck keeps an explicitly disabled held-out check visible in the verdict. Upstream
// gate.rs reports it even when --held-out-cases 0 is used; omitting it would make JUnit silent.
func heldOutOffCheck() audit.GateCheck {
	return audit.GateCheck{
		Name: "held-out", Passed: true, Skipped: true,
		Detail: "off (--held-out-cases 0): only the recorded cases were checked, and a port that matches them but not other inputs passes",
	}
}

// heldOutUnsupportedCheck is the default-safe skip for a unit whose original-side runner the
// gate does not exercise. It passes, as upstream's unsupported held-out result does, but records
// that no fresh calls were compared.
func heldOutUnsupportedCheck(crateDir string) audit.GateCheck {
	return audit.GateCheck{Name: "held-out", Passed: true, Skipped: true, Detail: heldOutNotRunDetail(crateDir)}
}

// heldOutNoComparisonCheck is a draw with no comparable input. The original answered none of
// the fresh calls, so this is not a port failure; upstream reports it as not run.
func heldOutNoComparisonCheck(s heldOutSummary) audit.GateCheck {
	return audit.GateCheck{
		Name: "held-out", Passed: true, Skipped: true,
		Detail: fmt.Sprintf(
			"nothing new to try: no fresh call was compared (%d skipped, %d nondeterministic, %d dropped); the recorded cases are the only inputs checked",
			s.Skipped, s.Nondeterministic, s.Dropped,
		),
	}
}

// heldOutSummary is the Go form of the parts of upstream gate.rs's held-out outcome the Go fuzz
// runner can distinguish. The Go runner generates fresh calls only: it has no explored or
// perturbed classes, and it does not accept differences through known-diffs.jsonl, so those
// counts stay zero. Keeping the classification explicit stops a matching call from being
// recorded as an accepted known difference.
type heldOutSummary struct {
	Requested        int
	Seed             int64
	Compared         int
	Matched          int
	Failed           int
	Skipped          int
	Nondeterministic int
	Dropped          int
}

// summarizeHeldOut separates the calls that received answers on both sides from those the
// original skipped, dropped, or answered differently on two observations. Only the first group
// can prove or disprove the port, and only a real mismatch is a held-out failure.
func summarizeHeldOut(requested int, res fuzz.Result) heldOutSummary {
	if requested < 0 {
		requested = 0
	}
	skipped := res.Skipped
	if skipped < 0 {
		skipped = 0
	}
	nondeterministic := res.Nondeterministic
	if nondeterministic < 0 {
		nondeterministic = 0
	}
	dropped := res.Dropped
	if dropped < 0 {
		dropped = 0
	}
	compared := res.Calls - skipped
	if compared < 0 {
		compared = 0
	}
	matched := res.Matched
	if matched < 0 {
		matched = 0
	}
	if matched > compared {
		matched = compared
	}
	return heldOutSummary{
		Requested:        requested,
		Seed:             res.Seed,
		Compared:         compared,
		Matched:          matched,
		Failed:           compared - matched,
		Skipped:          skipped,
		Nondeterministic: nondeterministic,
		Dropped:          dropped,
	}
}

// auditCounts is the held-out evidence saved with the gate run. `accepted` means a difference
// explained by known-diffs.jsonl, as it does upstream; a matching fresh call is not accepted.
// Skipped and dropped calls had no comparable answer from the original and are recorded as
// unanswered.
func (s heldOutSummary) auditCounts() *audit.HeldOutCounts {
	var seed uint64
	if s.Seed > 0 {
		seed = uint64(s.Seed)
	}
	unanswered := s.Skipped + s.Dropped
	if unanswered < 0 {
		unanswered = 0
	}
	nondeterministic := s.Nondeterministic
	if nondeterministic < 0 {
		nondeterministic = 0
	}
	return &audit.HeldOutCounts{
		Requested:        s.Requested,
		Seed:             seed,
		Fresh:            s.Compared,
		Accepted:         0,
		Failed:           s.Failed,
		Nondeterministic: nondeterministic,
		Unanswered:       unanswered,
	}
}

// detail reports the compared calls the way gate prints them: matches against all fresh calls
// that received answers on both sides.
func (s heldOutSummary) detail() string {
	return fmt.Sprintf("%d/%d fresh calls match (seed %d)", s.Matched, s.Compared, s.Seed)
}

// heldOutCounts turns the Go fuzz run into the counts the audit's held-out field carries.
func heldOutCounts(requested int, res fuzz.Result) *audit.HeldOutCounts {
	return summarizeHeldOut(requested, res).auditCounts()
}

// heldOutKnownFailureCheck is the Go form of upstream gate.rs's
// held_out_known_failures_check. Held-out inputs would rediscover listed failures, so they do
// not run while the list is non-empty. A replay with an explicit seed must fail instead of
// claiming a skip: the requested inputs were never compared.
type heldOutKnownFailureCheck struct {
	Passed  bool
	Skipped bool
	Detail  string
	Fix     string
}

func checkHeldOutKnownFailures(knownFailing int, seed int64) *heldOutKnownFailureCheck {
	if knownFailing <= 0 {
		return nil
	}
	word := "cases"
	verb := "still fail"
	if knownFailing == 1 {
		word = "case"
		verb = "still fails"
	}
	listed := fmt.Sprintf("%d listed %s", knownFailing, word)
	if seed != 0 {
		return &heldOutKnownFailureCheck{
			Passed: false,
			Detail: fmt.Sprintf(
				"not run: %s in %s %s; --heldout-seed %d cannot be replayed until the list is empty",
				listed, knownfailures.File, verb, seed,
			),
			Fix: fmt.Sprintf(
				"resolve the listed failures in %s before replaying held-out inputs",
				knownfailures.File,
			),
		}
	}
	return &heldOutKnownFailureCheck{
		Passed:  true,
		Skipped: true,
		Detail: fmt.Sprintf(
			"skipped: %s in %s %s, and held-out inputs would only find them again; it runs once the list is empty",
			listed, knownfailures.File, verb,
		),
	}
}
