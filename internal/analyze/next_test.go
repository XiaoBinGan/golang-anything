package analyze

import (
	"testing"
)

func TestAdviceAndNext(t *testing.T) {
	if Advice(CheckClockOrRandom) == "" || Advice(CheckMutation) == "" {
		t.Fatal("missing advice")
	}
	n := Next{About: "unit x", Why: "higher readiness", LookAt: []string{"x.ts:1"}}
	if FormatNext(n) != "unit x: higher readiness" {
		t.Fatalf("got=%q", FormatNext(n))
	}
}

func TestNextStepsFollowsStartHereOrderAndExplainsEachPick(t *testing.T) {
	a := Unit{
		ID: "a", Loc: 12, Priority: 70, Readiness: 80, Wave: 3, Density: 2.5, Status: "ready",
		Exports: []Export{{Name: "a"}}, Bridgeable: 1,
		InternalDeps: []string{"dep1", "dep2", "dep3", "dep4", "dep5"},
	}
	b := Unit{
		ID: "b", Loc: 2, Priority: 70, Readiness: 80, Wave: 3, Density: 2.5, Status: "ready",
		Exports: []Export{{Name: "b"}, {Name: "c", Blocked: "is a generator"}}, Bridgeable: 1,
	}
	// Units are not in StartHere order, and StartHere names a unit that is not in the report.
	r := &Report{Units: []Unit{b, a}, StartHere: []string{"a", "missing", "b"}}

	got := NextSteps(r)
	if len(got) != 2 {
		t.Fatalf("got %d recommendations: %+v", len(got), got)
	}
	if got[0].About != "a" || got[1].About != "b" {
		t.Fatalf("order: got %q, %q; want a, b", got[0].About, got[1].About)
	}
	wantWhyA := "Pick 1 of 3: priority 70, readiness 80, 12 lines, status ready. Runtime wave 3. " +
		"Check `dep1`, `dep2`, `dep3`, `dep4` and 1 more first. Record representative inputs and " +
		"expected outputs before porting."
	if got[0].Why != wantWhyA {
		t.Errorf("why[0]:\n got %q\nwant %q", got[0].Why, wantWhyA)
	}
	wantUndecidedA := "Ties with `b` on priority; it comes first by name order alone. If the user needs " +
		"`b` sooner, take that one first."
	if len(got[0].Undecided) != 1 || got[0].Undecided[0] != wantUndecidedA {
		t.Errorf("undecided[0]: %q", got[0].Undecided)
	}
	wantWhyB := "Pick 2 of 3: priority 70, readiness 80, 2 lines, status ready. Runtime wave 3. " +
		"Record representative inputs and expected outputs before porting."
	if got[1].Why != wantWhyB {
		t.Errorf("why[1]:\n got %q\nwant %q", got[1].Why, wantWhyB)
	}
	wantUndecidedB := "1 of 2 exports cannot cross the bridge as declared: `bridge` keeps it in the " +
		"original and says why."
	if len(got[1].Undecided) != 1 || got[1].Undecided[0] != wantUndecidedB {
		t.Errorf("undecided[1]: %q", got[1].Undecided)
	}
	for i, pick := range got {
		if pick.Plan == nil {
			t.Fatalf("pick %d has no plan", i)
		}
		if pick.Plan.Action != ActionRecord || pick.Plan.RuntimeWave != 3 {
			t.Errorf("pick %d plan action/wave: %+v", i, pick.Plan)
		}
		if pick.Plan.Checks == nil || len(pick.Plan.Checks) != 0 {
			t.Errorf("pick %d checks: %+v", i, pick.Plan.Checks)
		}
		if pick.Plan.RuntimeDependencies == nil {
			t.Errorf("pick %d runtime dependencies are nil; JSON would answer null", i)
		}
	}
	if len(got[0].Plan.RuntimeDependencies) != 5 || got[0].Plan.RuntimeDependencies[4] != "dep5" {
		t.Errorf("pick 0 dependencies: %q", got[0].Plan.RuntimeDependencies)
	}
	if len(got[1].Plan.RuntimeDependencies) != 0 {
		t.Errorf("pick 1 dependencies: %q", got[1].Plan.RuntimeDependencies)
	}
}

func TestNextStepsNamesClosePriorityPeers(t *testing.T) {
	r := &Report{
		StartHere: []string{"x", "y", "z"},
		Units: []Unit{
			{ID: "x", Priority: 60, Readiness: 70, Wave: 1, Status: "ready", Exports: []Export{{}}, Bridgeable: 1},
			{ID: "y", Priority: 58, Readiness: 70, Wave: 1, Status: "ready", Exports: []Export{{}}, Bridgeable: 1},
			{ID: "z", Priority: 55, Readiness: 70, Wave: 1, Status: "ready", Exports: []Export{{}}, Bridgeable: 1},
		},
	}
	got := NextSteps(r)
	if len(got) != 3 {
		t.Fatalf("got %d recommendations: %+v", len(got), got)
	}
	want := "Within 2 priority points of `y`: the scores do not tell them apart. Ask which the user needs first."
	if len(got[0].Undecided) != 1 || got[0].Undecided[0] != want {
		t.Errorf("x undecided: %q", got[0].Undecided)
	}
	// y and z are 3 points apart: outside the close band, so no note is added.
	if len(got[1].Undecided) != 0 {
		t.Errorf("y undecided: %q", got[1].Undecided)
	}
	if len(got[2].Undecided) != 0 {
		t.Errorf("z undecided: %q", got[2].Undecided)
	}
}

func TestSettledByNamesTheDecidingScore(t *testing.T) {
	cases := []struct {
		name string
		a, b Unit
		want string
	}{
		{"readiness", Unit{Readiness: 90, Wave: 1, Density: 1}, Unit{Readiness: 80, Wave: 2, Density: 2}, "its higher readiness"},
		{"wave", Unit{Readiness: 80, Wave: 1, Density: 1}, Unit{Readiness: 80, Wave: 2, Density: 2}, "its earlier wave"},
		{"density", Unit{Readiness: 80, Wave: 1, Density: 5}, Unit{Readiness: 80, Wave: 1, Density: 4}, "its denser loops and string work"},
		{"name", Unit{Readiness: 80, Wave: 1, Density: 5}, Unit{Readiness: 80, Wave: 1, Density: 5}, "name order alone"},
	}
	for _, c := range cases {
		if got := settledBy(&c.a, &c.b); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestNextStepsListsDeferredCandidatesAndCountsTheRest(t *testing.T) {
	mk := func(id, status string, parseErrors bool, bridgeable int) Unit {
		return Unit{
			ID: id, Status: status, ParseErrors: parseErrors, Bridgeable: bridgeable,
			Exports: []Export{{Name: id}}, Loc: 30, Priority: 40, Readiness: 20, Wave: 1,
		}
	}
	units := []Unit{
		mk("d1", "caution", true, 1),
		mk("d2", "caution", true, 1),
		mk("d3", "caution", true, 1),
		mk("d4", "caution", true, 1),
		mk("d5", "caution", true, 1),
		mk("d6", "caution", true, 1),
		mk("ready-no-parse", "ready", false, 1),
		mk("blocked", "blocked", true, 1),
		mk("no-bridge", "caution", true, 0),
	}
	got := NextSteps(&Report{Units: units})
	if len(got) != maxDeferred+1 {
		t.Fatalf("got %d recommendations, want %d: %+v", len(got), maxDeferred+1, got)
	}
	for i := 0; i < maxDeferred; i++ {
		pick := got[i]
		wantID := "d" + string(rune('1'+i))
		if pick.About != wantID {
			t.Errorf("deferred[%d].About = %q, want %q", i, pick.About, wantID)
		}
		wantWhy := "Defer this unit until the checks below are resolved. Runtime wave 1."
		if pick.Why != wantWhy {
			t.Errorf("deferred[%d].Why = %q, want %q", i, pick.Why, wantWhy)
		}
		if pick.Plan == nil || pick.Plan.Action != ActionDefer {
			t.Fatalf("deferred[%d].Plan: %+v", i, pick.Plan)
		}
		if len(pick.Plan.Checks) != 1 || pick.Plan.Checks[0].Kind != CheckParse {
			t.Errorf("deferred[%d].Checks: %+v", i, pick.Plan.Checks)
		}
		if len(pick.Undecided) != 1 || pick.Undecided[0] != Advice(CheckParse) {
			t.Errorf("deferred[%d].Undecided: %q", i, pick.Undecided)
		}
	}
	summary := got[maxDeferred]
	if summary.About != "deferred" || summary.Plan != nil {
		t.Errorf("summary: %+v", summary)
	}
	wantSummary := "1 more unit deferred due to parse errors, export name collisions or dependencies marked keep or blocked."
	if summary.Why != wantSummary {
		t.Errorf("summary.Why = %q, want %q", summary.Why, wantSummary)
	}
	if summary.Undecided == nil || summary.LookAt == nil {
		t.Errorf("summary lists should be empty, not nil: %+v", summary)
	}
	for _, pick := range got {
		for _, excluded := range []string{"ready-no-parse", "blocked", "no-bridge"} {
			if pick.About == excluded {
				t.Errorf("%s was recommended: %+v", excluded, pick)
			}
		}
	}
}

func TestNextStepsUsesChecksRisksAndCautionStatus(t *testing.T) {
	u := Unit{
		ID: "u", Loc: 50, Priority: 60, Readiness: 40, Wave: 2, Status: "caution",
		Exports: []Export{{Name: "u"}}, Bridgeable: 1,
		Risks: []Risk{
			{Kind: "Clock and random numbers", Weight: 1, Lines: []string{"src/u.ts:10 Date.now()", "src/u.ts:20 Math.random()"}},
			{Kind: "String offsets and slicing", Weight: 6, Lines: []string{
				"src/u.ts:30 s.slice(0,1)", "src/u.ts:40 s.slice(0,2)",
				"src/u.ts:50 s.slice(0,3)", "src/u.ts:60 s.slice(0,4)",
			}},
			{Kind: "String offsets and slicing", Weight: 6, Lines: []string{"src/u.ts:30 s.slice(0,1)"}},
		},
	}
	got := NextSteps(&Report{StartHere: []string{"u"}, Units: []Unit{u}})
	if len(got) != 1 {
		t.Fatalf("got %d recommendations: %+v", len(got), got)
	}
	pick := got[0]
	wantWhy := "Pick 1 of 1: priority 60, readiness 40, 50 lines, status caution. Runtime wave 2. " +
		"Review the flagged boundaries before recording."
	if pick.Why != wantWhy {
		t.Errorf("why:\n got %q\nwant %q", pick.Why, wantWhy)
	}
	if pick.Plan == nil || pick.Plan.Action != ActionReview {
		t.Fatalf("plan: %+v", pick.Plan)
	}
	if len(pick.Plan.Checks) != 2 ||
		pick.Plan.Checks[0].Kind != CheckClockOrRandom || pick.Plan.Checks[0].At != "src/u.ts:10" ||
		pick.Plan.Checks[1].Kind != CheckCaution {
		t.Errorf("checks: %+v", pick.Plan.Checks)
	}
	// Caution is skipped locally when other checks already explain the unit, so no duplicate advice
	// and no separate "status caution" sentence.
	if len(pick.Undecided) != 1 || pick.Undecided[0] != Advice(CheckClockOrRandom) {
		t.Errorf("undecided: %q", pick.Undecided)
	}
	wantLookAt := []string{"src/u.ts:10", "src/u.ts:30", "src/u.ts:40", "src/u.ts:50"}
	if len(pick.LookAt) != len(wantLookAt) {
		t.Fatalf("look_at: %q, want %q", pick.LookAt, wantLookAt)
	}
	for i := range wantLookAt {
		if pick.LookAt[i] != wantLookAt[i] {
			t.Errorf("look_at[%d] = %q, want %q", i, pick.LookAt[i], wantLookAt[i])
		}
	}

	// A caution unit with no other signal has just the caution check. Local caution advice is
	// skipped (the status sentence says the same thing at the right scope).
	v := Unit{ID: "v", Loc: 5, Priority: 10, Readiness: 30, Status: "caution", Exports: []Export{{}}, Bridgeable: 1}
	got = NextSteps(&Report{StartHere: []string{"v"}, Units: []Unit{v}})
	if len(got) != 1 || got[0].Plan == nil || len(got[0].Plan.Checks) != 1 ||
		got[0].Plan.Checks[0].Kind != CheckCaution || got[0].Plan.Action != ActionReview {
		t.Fatalf("v recommendation: %+v", got)
	}
	if len(got[0].Undecided) != 1 ||
		got[0].Undecided[0] != "Status caution: read its risks before you pick it." {
		t.Errorf("v undecided: %q", got[0].Undecided)
	}
}

func TestNextStepsDeduplicatesAndTruncatesLookAt(t *testing.T) {
	w := Unit{
		ID: "w", Loc: 10, Priority: 20, Readiness: 50, Wave: 1, Status: "ready",
		Exports: []Export{{Name: "w"}}, Bridgeable: 1,
		Risks: []Risk{
			{Kind: "Clock and random numbers", Weight: 1, Lines: []string{"w.ts:1 tick()"}},
			{Kind: "Dynamic code (eval, new Function, computed import)", Weight: 6, Lines: []string{
				"w.ts:2 eval()", "w.ts:3 eval()", "w.ts:4 eval()", "w.ts:8 eval()",
			}},
			{Kind: "String offsets and slicing", Weight: 6, Lines: []string{
				"w.ts:5 s.slice(0,1)", "w.ts:6 s.slice(0,1)", "w.ts:7 s.slice(0,1)",
			}},
		},
	}
	got := NextSteps(&Report{StartHere: []string{"w"}, Units: []Unit{w}})
	if len(got) != 1 {
		t.Fatalf("got %d recommendations: %+v", len(got), got)
	}
	want := []string{"w.ts:1", "w.ts:2", "w.ts:3", "w.ts:4", "w.ts:5"}
	if len(got[0].LookAt) != len(want) {
		t.Fatalf("look_at = %q, want %q", got[0].LookAt, want)
	}
	for i := range want {
		if got[0].LookAt[i] != want[i] {
			t.Errorf("look_at[%d] = %q, want %q", i, got[0].LookAt[i], want[i])
		}
	}
}

func TestNextStepsHandlesNilAndEmptyReports(t *testing.T) {
	if got := NextSteps(nil); got == nil || len(got) != 0 {
		t.Errorf("nil report: %#v", got)
	}
	if got := NextSteps(&Report{}); got == nil || len(got) != 0 {
		t.Errorf("empty report: %#v", got)
	}
}

func TestAdviceCoversEveryCheck(t *testing.T) {
	for _, check := range []Check{
		CheckParse, CheckNameCollision, CheckBlocked, CheckKeep, CheckUnresolved,
		CheckOutsideScope, CheckWorkspace, CheckUnknownPackage, CheckCycle, CheckState,
		CheckClockOrRandom, CheckConcurrency, CheckMutation, CheckStdout, CheckCaution,
	} {
		if Advice(check) == "" {
			t.Errorf("no advice for %q", check)
		}
	}
}

func TestAtLocationKeepsSpacesInPaths(t *testing.T) {
	cases := map[string]string{
		"src/unit.ts:30 s.slice(0,1)":   "src/unit.ts:30",
		"src/my file.ts:12 return x: 1": "src/my file.ts:12",
		"src/unit.ts:7":                 "src/unit.ts:7",
	}
	for line, want := range cases {
		if got := atLocation(line); got != want {
			t.Errorf("atLocation(%q) = %q, want %q", line, got, want)
		}
	}
}

func TestStepsUsesProvidedPlansAndRendersDependencyEvidence(t *testing.T) {
	r := &Report{
		StartHere: []string{"main"},
		Units: []Unit{
			{ID: "main", Loc: 10, Priority: 50, Readiness: 60, Status: "ready", Exports: []Export{{}}, Bridgeable: 1},
			{ID: "dep", Loc: 2, Status: "ready", Exports: []Export{{}}, Bridgeable: 1},
		},
	}
	plans := []Plan{
		{
			Action: ActionReview, RuntimeWave: 1, RuntimeDependencies: []string{"dep"},
			Checks: []Evidence{{
				Kind: CheckCaution, Unit: "dep", At: "dep.ts:2", AlsoAt: "dep.ts:9",
				Detail: "Ignoring README.",
			}},
		},
		{Action: ActionReview, RuntimeWave: 0},
	}
	got := steps(r, plans)
	if len(got) != 1 {
		t.Fatalf("got %d recommendations: %+v", len(got), got)
	}
	pick := got[0]
	if pick.Plan == nil || pick.Plan.Action != ActionReview {
		t.Fatalf("provided plan was not used: %+v", pick.Plan)
	}
	if want := "Pick 1 of 1: priority 50, readiness 60, 10 lines, status ready. Runtime wave 1. " +
		"Check `dep` first. Review the flagged boundaries before recording."; pick.Why != want {
		t.Errorf("why:\n got %q\nwant %q", pick.Why, want)
	}
	wantUndecided := "Runtime dependency `dep`. Ignoring README. Review this dependency's risks before relying on it."
	if len(pick.Undecided) != 1 || pick.Undecided[0] != wantUndecided {
		t.Errorf("undecided: %q", pick.Undecided)
	}
	if len(pick.LookAt) != 2 || pick.LookAt[0] != "dep.ts:2" || pick.LookAt[1] != "dep.ts:9" {
		t.Errorf("look_at: %q", pick.LookAt)
	}
}
