package analyze

import (
	"fmt"
	"strings"
)

// Next is the recommendation shown by rust-anything's analyze next.
type Next struct {
	About     string   `json:"about"`
	Why       string   `json:"why"`
	Undecided []string `json:"undecided,omitempty"`
	LookAt    []string `json:"look_at,omitempty"`
	Plan      *Plan    `json:"plan,omitempty"`
}

// Advice returns the remediation sentence for a check.
func Advice(check Check) string {
	switch check {
	case CheckParse:
		return "Fix the parse errors and rerun analyze before relying on the export list."
	case CheckNameCollision:
		return "Rename one export. If they are in separate files, you can bridge a file alone."
	case CheckBlocked:
		return "Resolve the blocker or isolate this dependency behind a data-only interface."
	case CheckKeep:
		return "Keep the host code in place and isolate a call with plain inputs and outputs."
	case CheckUnresolved:
		return "Resolve the missing imports and check the dependency order again."
	case CheckOutsideScope:
		return "Include the omitted runtime imports or document how they will stay in the host."
	case CheckWorkspace:
		return "Locate the imported workspace entry point and verify its contract first."
	case CheckUnknownPackage:
		return "Verify the external package boundary before choosing a Rust replacement."
	case CheckCycle:
		return "Trace one entry through the cycle and test that boundary before splitting it."
	case CheckState:
		return "Check for shared state on this path. Compare repeated calls and a fresh run."
	case CheckClockOrRandom:
		return "Check for time or randomness on this path. Pin those inputs before recording."
	case CheckConcurrency:
		return "Check concurrent access and verify ordering under repeated runs."
	case CheckMutation:
		return "Compare arguments after each call as well as the return value."
	case CheckStdout:
		return "Capture and compare stdout. Check constructor output separately from class replay."
	case CheckCaution:
		return "Review this dependency's risks before relying on it."
	}
	return ""
}

const (
	closePriority  = 2
	maxDeferred    = 5
	maxLookAt      = 5
	previewLimit   = 4
	highRiskWeight = 6
	riskSamples    = 3
)

// NextSteps recommends what to port first, in rank order. StartHere supplies the ranked picks;
// ready or caution units that carry exports but must wait on hard checks are listed as deferred
// candidates. The returned Plan is derived from the fields a Go Unit records today.
func NextSteps(r *Report) []Next {
	if r == nil {
		return []Next{}
	}
	plans := make([]Plan, len(r.Units))
	for i := range r.Units {
		plans[i] = planFor(&r.Units[i])
	}
	return steps(r, plans)
}

// steps is the upstream shape: recommendations read plans computed for every unit. The exported
// wrapper derives those plans from Unit today; a future order pass can call this directly.
func steps(r *Report, plans []Plan) []Next {
	byID := make(map[string]int, len(r.Units))
	for i := range r.Units {
		if _, exists := byID[r.Units[i].ID]; !exists {
			byID[r.Units[i].ID] = i
		}
	}
	var picks []int
	for _, id := range r.StartHere {
		if i, ok := byID[id]; ok {
			picks = append(picks, i)
		}
	}
	out := make([]Next, 0, len(picks))
	for i, idx := range picks {
		position := i
		var next *int
		if i+1 < len(picks) {
			j := picks[i+1]
			next = &j
		}
		out = append(out, pick(r, plans, idx, &position, next))
	}
	deferred := 0
	for i := range r.Units {
		u := &r.Units[i]
		if u.Bridgeable <= 0 || (u.Status != "ready" && u.Status != "caution") {
			continue
		}
		if plans[i].Action != ActionDefer {
			continue
		}
		if deferred < maxDeferred {
			out = append(out, pick(r, plans, i, nil, nil))
		}
		deferred++
	}
	if remaining := deferred - maxDeferred; remaining > 0 {
		out = append(out, Next{
			About: "deferred",
			Why: fmt.Sprintf("%s deferred due to parse errors, export name collisions or dependencies "+
				"marked keep or blocked.", count(remaining, "more unit")),
			Undecided: []string{},
			LookAt:    []string{},
		})
	}
	return out
}

// planFor builds the plan a recommendation shows from the signals the Go plan records.
// Checks follow the upstream order: hard local stops, runtime checks, then caution.
func planFor(u *Unit) Plan {
	checks := []Evidence{}
	add := func(kind Check, at string) {
		checks = append(checks, Evidence{Kind: kind, Unit: u.ID, At: at})
	}
	if u.ParseErrors {
		add(CheckParse, "")
	}
	switch u.Status {
	case "blocked":
		add(CheckBlocked, "")
	case "keep":
		add(CheckKeep, "")
	}
	seen := map[Check]bool{}
	at := map[Check]string{}
	for _, risk := range u.Risks {
		var kind Check
		switch risk.Kind {
		case "State outside the arguments (globals, environment)", "Global and app state":
			kind = CheckState
		case "Clock and random numbers":
			kind = CheckClockOrRandom
		case "Concurrency":
			kind = CheckConcurrency
		default:
			continue
		}
		if seen[kind] {
			continue
		}
		seen[kind] = true
		if len(risk.Lines) > 0 {
			at[kind] = atLocation(risk.Lines[0])
		}
	}
	for _, kind := range []Check{CheckState, CheckClockOrRandom, CheckConcurrency} {
		if seen[kind] {
			add(kind, at[kind])
		}
	}
	if u.Status == "caution" && !u.ParseErrors {
		add(CheckCaution, "")
	}
	deps := make([]string, len(u.InternalDeps))
	copy(deps, u.InternalDeps)
	return Plan{
		Action:              actionFor(checks),
		RuntimeWave:         u.Wave,
		RuntimeDependencies: deps,
		Checks:              checks,
	}
}

// actionFor matches upstream: parse, name-collision, blocked and keep stop the unit; any other
// check asks for review; no check is ready to record.
func actionFor(checks []Evidence) Action {
	if len(checks) == 0 {
		return ActionRecord
	}
	switch checks[0].Kind {
	case CheckParse, CheckNameCollision, CheckBlocked, CheckKeep:
		return ActionDefer
	}
	return ActionReview
}

// pick renders one unit recommendation. position is nil for a deferred candidate; next points at
// the following ranked pick, when there is one, for the near-tie note.
func pick(r *Report, plans []Plan, index int, position *int, next *int) Next {
	u := &r.Units[index]
	plan := plans[index]
	var why strings.Builder
	if position != nil {
		fmt.Fprintf(&why, "Pick %d of %d: priority %d, readiness %d, %s, status %s",
			*position+1, len(r.StartHere), u.Priority, u.Readiness, count(u.Loc, "line"), u.Status)
	} else {
		why.WriteString("Defer this unit until the checks below are resolved")
	}
	fmt.Fprintf(&why, ". Runtime wave %d.", plan.RuntimeWave)
	if len(plan.RuntimeDependencies) > 0 {
		fmt.Fprintf(&why, " Check %s first.", preview(plan.RuntimeDependencies))
	}
	if plan.Action == ActionRecord {
		why.WriteString(" Record representative inputs and expected outputs before porting.")
	} else if plan.Action == ActionReview {
		why.WriteString(" Review the flagged boundaries before recording.")
	}

	undecided := []string{}
	lookAt := []string{}
	if next != nil {
		other := &r.Units[*next]
		if plans[*next].Action == plan.Action && other.Wave == u.Wave {
			gap := absDiff(u.Priority, other.Priority)
			if gap == 0 {
				undecided = append(undecided, fmt.Sprintf(
					"Ties with `%s` on priority; it comes first by %s. If the user needs `%s` sooner, "+
						"take that one first.", other.ID, settledBy(u, other), other.ID))
			} else if gap <= closePriority {
				undecided = append(undecided, fmt.Sprintf(
					"Within %d priority points of `%s`: the scores do not tell them apart. Ask which "+
						"the user needs first.", gap, other.ID))
			}
		}
	}
	for _, evidence := range plan.Checks {
		local := u.ID == evidence.Unit
		switch evidence.Kind {
		case CheckUnknownPackage, CheckUnresolved:
			if local {
				continue
			}
		case CheckCaution:
			if local || len(plan.Checks) > 1 {
				continue
			}
		}
		if evidence.At != "" {
			lookAt = append(lookAt, evidence.At)
		}
		if evidence.AlsoAt != "" {
			lookAt = append(lookAt, evidence.AlsoAt)
		}
		instruction := Advice(evidence.Kind)
		if evidence.Detail != "" {
			instruction = evidence.Detail + " " + instruction
		}
		if local {
			undecided = append(undecided, instruction)
		} else {
			undecided = append(undecided, fmt.Sprintf("Runtime dependency `%s`. %s",
				evidence.Unit, instruction))
		}
	}
	if u.Status == "caution" && len(plan.Checks) == 1 && plan.Action != ActionDefer {
		undecided = append(undecided, "Status caution: read its risks before you pick it.")
	}
	if len(u.Exports) > u.Bridgeable {
		stay := len(u.Exports) - u.Bridgeable
		pronoun := "them"
		if stay == 1 {
			pronoun = "it"
		}
		undecided = append(undecided, fmt.Sprintf(
			"%d of %s cannot cross the bridge as declared: `bridge` keeps %s in the original and "+
				"says why.", stay, count(len(u.Exports), "export"), pronoun))
	}
	for _, risk := range u.Risks {
		if risk.Weight < highRiskWeight {
			continue
		}
		limit := len(risk.Lines)
		if limit > riskSamples {
			limit = riskSamples
		}
		for _, line := range risk.Lines[:limit] {
			lookAt = append(lookAt, atLocation(line))
		}
	}
	seen := map[string]bool{}
	unique := make([]string, 0, len(lookAt))
	for _, at := range lookAt {
		if at != "" && !seen[at] {
			seen[at] = true
			unique = append(unique, at)
		}
	}
	if len(unique) > maxLookAt {
		unique = unique[:maxLookAt]
	}
	return Next{
		About:     u.ID,
		Why:       why.String(),
		Undecided: undecided,
		LookAt:    unique,
		Plan:      &plan,
	}
}

// settledBy names the score component that puts a before b when their priorities tie.
func settledBy(a, b *Unit) string {
	switch {
	case a.Readiness != b.Readiness:
		return "its higher readiness"
	case a.Wave != b.Wave:
		return "its earlier wave"
	case a.Density != b.Density:
		return "its denser loops and string work"
	}
	return "name order alone"
}

func absDiff(a, b int) int {
	if a < b {
		return b - a
	}
	return a - b
}

func names(ids []string) string {
	quoted := make([]string, len(ids))
	for i, id := range ids {
		quoted[i] = "`" + id + "`"
	}
	return strings.Join(quoted, ", ")
}

func preview(ids []string) string {
	if len(ids) <= previewLimit {
		return names(ids)
	}
	return fmt.Sprintf("%s and %d more", names(ids[:previewLimit]), len(ids)-previewLimit)
}

// count mirrors upstream's singular/plural helper ("1 line", "3 lines").
func count(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// atLocation strips the source text from a Risk line, leaving "path:line". Paths may contain
// spaces, so the location ends at the first colon followed by digits and a space or the end.
func atLocation(line string) string {
	for i := 0; i < len(line); i++ {
		if line[i] != ':' {
			continue
		}
		j := i + 1
		for j < len(line) && line[j] >= '0' && line[j] <= '9' {
			j++
		}
		if j > i+1 && (j == len(line) || line[j] == ' ') {
			return line[:j]
		}
	}
	if i := strings.IndexByte(line, ' '); i > 0 {
		return line[:i]
	}
	return line
}

// FormatNext renders a compact sentence for a recommendation.
func FormatNext(n Next) string {
	return fmt.Sprintf("%s: %s", n.About, n.Why)
}
