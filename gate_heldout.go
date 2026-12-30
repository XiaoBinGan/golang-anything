package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/audit"
	"github.com/XiaoBinGan/golang-anything/internal/diff"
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
	leftOut := ""
	if s.IllTyped > 0 {
		word := "inputs"
		if s.IllTyped == 1 {
			word = "input"
		}
		leftOut = fmt.Sprintf("; %d generated %s outside the declared parameter types left out", s.IllTyped, word)
	}
	if s.Prepared {
		return audit.GateCheck{
			Name: "held-out", Passed: true, Skipped: true,
			Detail: fmt.Sprintf(
				"nothing new to try (%.1fs): no fresh, explored or perturbed input received answers on both sides (%d skipped, %d nondeterministic, %d dropped); the recorded cases are the only inputs checked%s",
				s.Elapsed.Seconds(), s.Skipped, s.Nondeterministic, s.Dropped, leftOut,
			),
		}
	}
	return audit.GateCheck{
		Name: "held-out", Passed: true, Skipped: true,
		Detail: fmt.Sprintf(
			"nothing new to try (%.1fs): no fresh call was compared (%d skipped, %d nondeterministic, %d dropped); the recorded cases are the only inputs checked%s",
			s.Elapsed.Seconds(), s.Skipped, s.Nondeterministic, s.Dropped, leftOut,
		),
	}
}

// heldOutSummary is the Go form of upstream gate.rs's held-out outcome. Prepared draws
// separate fresh, explored and perturbed inputs, and count mismatches explained by
// known-diffs.json instead of recording them as failures. The legacy summarizer below keeps
// the old fresh-only shape for callers that only have fuzz.Result.
type heldOutSummary struct {
	Requested        int
	Seed             int64
	Compared         int
	Matched          int
	Failed           int
	Skipped          int
	Nondeterministic int
	Dropped          int
	Fresh            int
	FreshFailed      int
	Explored         int
	ExploredFailed   int
	Perturbed        int
	PerturbedFailed  int
	Accepted         int
	IllTyped         int
	Mismatches       []diff.Mismatch
	// Elapsed is the wall time of the prepared draw, reported in the check detail
	// the way upstream gate.rs logs it. It is excluded from comparisons so a
	// replay can still be compared with the first draw.
	Elapsed  time.Duration
	Prepared bool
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
		Fresh:            compared,
		FreshFailed:      compared - matched,
		Mismatches:       append([]diff.Mismatch(nil), res.Mismatch...),
	}
}

// summarizeHeldOutRun accounts for a prepared held-out draw. A call accepted through
// known-diffs.json is neither a match by computation nor a failure: it is named separately,
// exactly as upstream's HeldOutOutcome does. Only inputs with two stable original answers
// enter the compared totals.
func summarizeHeldOutRun(requested int, res fuzz.Result) heldOutSummary {
	if res.HeldOut == nil {
		return summarizeHeldOut(requested, res)
	}
	if requested < 0 {
		requested = 0
	}
	counts := res.HeldOut
	fresh, explored, perturbed := max(counts.Fresh, 0), max(counts.Explored, 0), max(counts.Perturbed, 0)
	freshFailed := min(max(counts.FreshFailed, 0), fresh)
	exploredFailed := min(max(counts.ExploredFailed, 0), explored)
	perturbedFailed := min(max(counts.PerturbedFailed, 0), perturbed)
	compared := fresh + explored + perturbed
	failed := freshFailed + exploredFailed + perturbedFailed
	accepted := min(max(counts.Accepted, 0), compared-failed)
	matched := compared - failed - accepted
	return heldOutSummary{
		Requested:        requested,
		Seed:             res.Seed,
		Compared:         compared,
		Matched:          matched,
		Failed:           failed,
		Skipped:          max(res.Skipped, 0),
		Nondeterministic: max(res.Nondeterministic, 0),
		Dropped:          max(res.Dropped, 0),
		Fresh:            fresh,
		FreshFailed:      freshFailed,
		Explored:         explored,
		ExploredFailed:   exploredFailed,
		Perturbed:        perturbed,
		PerturbedFailed:  perturbedFailed,
		Accepted:         accepted,
		Mismatches:       append([]diff.Mismatch(nil), res.Mismatch...),
		Prepared:         true,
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
		Fresh:            s.Fresh,
		Explored:         s.Explored,
		Perturbed:        s.Perturbed,
		Accepted:         s.Accepted,
		Failed:           s.Failed,
		IllTyped:         max(s.IllTyped, 0),
		Nondeterministic: nondeterministic,
		Unanswered:       unanswered,
	}
}

// kinds names the input classes that actually ran. Explored is omitted at zero, matching
// upstream's wording for a unit whose classes the explorer does not cover.
func (s heldOutSummary) kinds(fresh, explored, perturbed string) string {
	if s.Explored == 0 {
		return fmt.Sprintf("%s fresh and %s perturbed", fresh, perturbed)
	}
	return fmt.Sprintf("%s fresh, %s explored and %s perturbed", fresh, explored, perturbed)
}

func heldOutMismatchLine(m diff.Mismatch) string {
	args, _ := json.Marshal(m.Args)
	text := string(args)
	text = strings.TrimPrefix(text, "[")
	text = strings.TrimSuffix(text, "]")
	return fmt.Sprintf("%s(%s): expected %s, got %s", m.Fn, text, m.Expected, m.Got)
}

// detail reports a prepared draw the way upstream gate.rs does: matches by class, accepted
// known differences separately, and for failures the shortest differing input plus per-class
// counts. The fresh-only legacy form stays unchanged for existing callers.
func (s heldOutSummary) detail() string {
	if !s.Prepared {
		return fmt.Sprintf("%d/%d fresh calls match (seed %d)", s.Matched, s.Compared, s.Seed)
	}
	leftOut := ""
	if s.IllTyped > 0 {
		word := "inputs"
		if s.IllTyped == 1 {
			word = "input"
		}
		leftOut = fmt.Sprintf("; %d generated %s outside the declared parameter types left out", s.IllTyped, word)
	}
	explained := ""
	if s.Accepted > 0 {
		explained = fmt.Sprintf(", %d accepted as known differences in known-diffs.json", s.Accepted)
	}
	if s.Failed == 0 {
		inputs := s.kinds(fmt.Sprint(s.Fresh), fmt.Sprint(s.Explored), fmt.Sprint(s.Perturbed))
		if s.Accepted == 0 {
			return fmt.Sprintf("%s inputs match the original (seed %d, %.1fs)%s",
				inputs, s.Seed, s.Elapsed.Seconds(), leftOut)
		}
		return fmt.Sprintf("%s inputs, %d match the original%s (seed %d, %.1fs)%s",
			inputs, s.Matched, explained, s.Seed, s.Elapsed.Seconds(), leftOut)
	}
	mismatches := append([]diff.Mismatch(nil), s.Mismatches...)
	sort.SliceStable(mismatches, func(i, j int) bool {
		a, _ := json.Marshal(mismatches[i].Args)
		b, _ := json.Marshal(mismatches[j].Args)
		return len(a) < len(b)
	})
	detail := fmt.Sprintf("%d of %d inputs the recording does not hold differ from the original", s.Failed, s.Compared)
	if len(mismatches) > 0 {
		detail += "; shortest: " + heldOutMismatchLine(mismatches[0])
	}
	inputs := s.kinds(
		fmt.Sprintf("%d of %d", s.FreshFailed, s.Fresh),
		fmt.Sprintf("%d of %d", s.ExploredFailed, s.Explored),
		fmt.Sprintf("%d of %d", s.PerturbedFailed, s.Perturbed),
	)
	detail += fmt.Sprintf("\n%s inputs differ%s (seed %d, %.1fs)%s",
		inputs, explained, s.Seed, s.Elapsed.Seconds(), leftOut)
	for i := 1; i < len(mismatches) && i < 5; i++ {
		detail += "\nalso: " + heldOutMismatchLine(mismatches[i])
	}
	return detail
}

// heldOutCounts turns the Go fuzz run into the counts the audit's held-out field carries.
func heldOutCounts(requested int, res fuzz.Result) *audit.HeldOutCounts {
	return summarizeHeldOut(requested, res).auditCounts()
}

// heldOutGateRun prepares and runs one reviewed held-out draw while the caller holds the
// recording lock. Known-diffs entries are passed into the runner, so a difference the owner
// already accepted is counted as accepted rather than rediscovered as a new failure. The
// returned identities are the entries that explained a held-out call and must not be stale.
func heldOutGateRun(crate string, requested int, seed int64, tolerance float64, shown int, known map[string]string) (heldOutSummary, []string, error) {
	started := time.Now()
	plan, err := fuzz.PlanHeldOut(crate, requested, seed)
	if err != nil {
		return heldOutSummary{}, nil, err
	}
	summary := summarizeHeldOutRun(requested, fuzz.Result{Seed: plan.Seed})
	summary.IllTyped = plan.IllTyped
	if len(plan.Calls) == 0 {
		summary.Elapsed = time.Since(started)
		return summary, nil, nil
	}
	if shown < 5 {
		shown = 5
	}
	accept := make(map[string]bool, len(known))
	for key := range known {
		accept[key] = true
	}
	res, err := fuzz.RunHoldingLock(fuzz.Options{
		CrateDir: crate, Calls: plan.Calls, CaseKinds: plan.Kinds, AcceptKnown: accept,
		Seed: plan.Seed, Tolerance: tolerance, Shown: shown,
	})
	// The draw is not the recording. The prepared calls and the original's answers
	// are scratch, so a passed gate does not leave held-out inputs under work/.
	for _, name := range []string{"fuzz-calls.jsonl", "fuzz-original.jsonl"} {
		_ = os.Remove(filepath.Join(crate, "work", name))
	}
	if err != nil {
		return heldOutSummary{}, nil, err
	}
	summary = summarizeHeldOutRun(requested, res)
	summary.IllTyped = plan.IllTyped
	summary.Elapsed = time.Since(started)
	return summary, res.UsedKnown, nil
}

// heldOutErrorDetail matches upstream's failed held-out check: the runner error,
// its last lines at most, and the seconds the draw took. The timing makes a slow
// original distinguishable from a wrong port.
func heldOutErrorDetail(err error, elapsed time.Duration) string {
	lines := strings.Split(strings.TrimRight(err.Error(), "\n"), "\n")
	if len(lines) > 15 {
		lines = lines[len(lines)-15:]
	}
	return fmt.Sprintf("%s (%.1fs)", strings.Join(lines, "\n"), elapsed.Seconds())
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
