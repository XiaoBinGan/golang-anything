package analyze

import (
	"reflect"
	"testing"
)

func orderTestPlan(t *testing.T, r *Report, id string) Plan {
	t.Helper()
	plan, ok := PlanFor(r, id)
	if !ok {
		t.Fatalf("no plan for %q", id)
	}
	return plan
}

func orderTestCheck(t *testing.T, plan Plan, kind Check) Evidence {
	t.Helper()
	for _, check := range plan.Checks {
		if check.Kind == kind {
			return check
		}
	}
	t.Fatalf("plan has no %s check: %+v", kind, plan.Checks)
	return Evidence{}
}

func TestPlansFollowRuntimeDependenciesAndPropagateNearestCheck(t *testing.T) {
	rep := &Report{Language: "typescript", Units: []Unit{
		{ID: "src/a.ts", Status: "ready"},
		{ID: "src/b.ts", Status: "ready", InternalDeps: []string{"src/a.ts"},
			Risks: []Risk{{Kind: "Clock and random numbers", Lines: []string{"src/b.ts:7 Math.random()"}}}},
		{ID: "src/c.ts", Status: "ready", InternalDeps: []string{"src/b.ts"}},
		{ID: "src/d.ts", Status: "ready", InternalDeps: []string{"src/a.ts"}},
		{ID: "src/e.ts", Status: "blocked", InternalDeps: []string{"src/a.ts"}},
		{ID: "src/f.ts", Status: "ready", InternalDeps: []string{"src/e.ts"}},
		{ID: "src/missing.ts", Status: "ready", InternalDeps: []string{"src/no.ts", "src/a.ts"}},
		// Put the lexicographically larger witness first to check the tie break by unit id.
		{ID: "src/dep-z.ts", Status: "ready", Risks: []Risk{{Kind: "state", Lines: []string{"src/dep-z.ts:2 x = 1"}}}},
		{ID: "src/dep-a.ts", Status: "ready", Risks: []Risk{{Kind: "state", Lines: []string{"src/dep-a.ts:3 x = 2"}}}},
		{ID: "src/tie.ts", Status: "ready", InternalDeps: []string{"src/dep-z.ts", "src/dep-a.ts"}},
	}}
	plans := Plans(rep)
	if len(plans) != len(rep.Units) {
		t.Fatalf("plans = %d, want %d", len(plans), len(rep.Units))
	}

	a := orderTestPlan(t, rep, "src/a.ts")
	if a.Action != ActionRecord || a.RuntimeWave != 0 || len(a.RuntimeDependencies) != 0 || len(a.Checks) != 0 {
		t.Errorf("leaf plan = %+v", a)
	}
	if a.RuntimeDependencies == nil || a.Checks == nil {
		t.Errorf("plan slices should serialize as [], got %+v", a)
	}

	b := orderTestPlan(t, rep, "src/b.ts")
	if b.Action != ActionReview || b.RuntimeWave != 1 || !reflect.DeepEqual(b.RuntimeDependencies, []string{"src/a.ts"}) {
		t.Errorf("b plan = %+v", b)
	}
	clock := orderTestCheck(t, b, CheckClockOrRandom)
	if clock.Unit != "src/b.ts" || clock.At != "src/b.ts:7" || len(b.Checks) != 1 {
		t.Errorf("b clock evidence = %+v, checks = %+v", clock, b.Checks)
	}

	c := orderTestPlan(t, rep, "src/c.ts")
	if c.Action != ActionReview || c.RuntimeWave != 2 || !reflect.DeepEqual(c.RuntimeDependencies, []string{"src/b.ts"}) {
		t.Errorf("c plan = %+v", c)
	}
	if got := orderTestCheck(t, c, CheckClockOrRandom); got.Unit != "src/b.ts" || got.At != "src/b.ts:7" || len(c.Checks) != 1 {
		t.Errorf("c propagated clock = %+v, checks = %+v", got, c.Checks)
	}

	if d := orderTestPlan(t, rep, "src/d.ts"); d.Action != ActionRecord || d.RuntimeWave != 1 ||
		!reflect.DeepEqual(d.RuntimeDependencies, []string{"src/a.ts"}) {
		t.Errorf("d plan = %+v", d)
	}
	e := orderTestPlan(t, rep, "src/e.ts")
	if e.Action != ActionDefer || e.RuntimeWave != 1 || len(e.Checks) != 1 || e.Checks[0].Kind != CheckBlocked {
		t.Errorf("e plan = %+v", e)
	}
	f := orderTestPlan(t, rep, "src/f.ts")
	if f.Action != ActionDefer || f.RuntimeWave != 2 || !reflect.DeepEqual(f.RuntimeDependencies, []string{"src/e.ts"}) {
		t.Errorf("f plan = %+v", f)
	}
	if got := orderTestCheck(t, f, CheckBlocked); got.Unit != "src/e.ts" || len(f.Checks) != 1 {
		t.Errorf("f blocked evidence = %+v, checks = %+v", got, f.Checks)
	}

	missing := orderTestPlan(t, rep, "src/missing.ts")
	if missing.Action != ActionRecord || missing.RuntimeWave != 1 ||
		!reflect.DeepEqual(missing.RuntimeDependencies, []string{"src/a.ts"}) {
		t.Errorf("plan should ignore unknown dependencies: %+v", missing)
	}
	tie := orderTestPlan(t, rep, "src/tie.ts")
	state := orderTestCheck(t, tie, CheckState)
	if state.Unit != "src/dep-a.ts" || state.At != "src/dep-a.ts:3" || len(tie.Checks) != 1 {
		t.Errorf("equal-distance checks should choose the smaller unit id: %+v, checks = %+v", state, tie.Checks)
	}

	if _, ok := PlanFor(rep, "src/absent.ts"); ok {
		t.Error("PlanFor found an absent unit")
	}
	if got := Plans(nil); got == nil || len(got) != 0 {
		t.Errorf("Plans(nil) = %#v, want non-nil empty slice", got)
	}
}

func TestPlansCondenseCyclesAndKeepTheirChecksTogether(t *testing.T) {
	rep := &Report{Language: "typescript", Units: []Unit{
		{ID: "src/z.ts", Status: "ready", InternalDeps: []string{"src/a.ts"},
			Risks: []Risk{{Kind: "State outside the arguments (globals, environment)", Lines: []string{"src/z.ts:5 globalThis.x"}}}},
		{ID: "src/a.ts", Status: "ready", InternalDeps: []string{"src/z.ts", "src/base.ts"}},
		{ID: "src/base.ts", Status: "ready"},
		{ID: "src/caller.ts", Status: "ready", InternalDeps: []string{"src/z.ts"}},
	}}
	if base := orderTestPlan(t, rep, "src/base.ts"); base.Action != ActionRecord || base.RuntimeWave != 0 {
		t.Errorf("base plan = %+v", base)
	}
	for _, id := range []string{"src/a.ts", "src/z.ts"} {
		plan := orderTestPlan(t, rep, id)
		if plan.Action != ActionReview || plan.RuntimeWave != 1 {
			t.Errorf("%s plan = %+v", id, plan)
		}
		if !reflect.DeepEqual(plan.RuntimeDependencies, []string{"src/base.ts"}) {
			t.Errorf("%s dependencies = %v, want the external dependency only", id, plan.RuntimeDependencies)
		}
		if len(plan.Checks) != 2 || plan.Checks[0].Kind != CheckCycle || plan.Checks[1].Kind != CheckState {
			t.Fatalf("%s checks = %+v, want cycle then state", id, plan.Checks)
		}
		cycle, state := plan.Checks[0], plan.Checks[1]
		if cycle.Unit != "src/a.ts" || cycle.At != "" {
			t.Errorf("%s cycle evidence = %+v", id, cycle)
		}
		if state.Unit != "src/a.ts" || state.At != "src/z.ts:5" {
			t.Errorf("%s state evidence = %+v, want the cycle's smallest id and the real location", id, state)
		}
	}

	caller := orderTestPlan(t, rep, "src/caller.ts")
	if caller.Action != ActionReview || caller.RuntimeWave != 2 ||
		!reflect.DeepEqual(caller.RuntimeDependencies, []string{"src/a.ts"}) {
		t.Errorf("caller plan = %+v", caller)
	}
	if len(caller.Checks) != 2 || caller.Checks[0].Kind != CheckCycle || caller.Checks[1].Kind != CheckState {
		t.Fatalf("caller checks = %+v", caller.Checks)
	}
	state := caller.Checks[1]
	if state.Unit != "src/a.ts" || state.At != "src/z.ts:5" {
		t.Errorf("caller state evidence = %+v", state)
	}
}

func TestPlansFlagNameCollisionsAndDeferTheirCallers(t *testing.T) {
	rep := &Report{Language: "typescript", Units: []Unit{
		{ID: "src/dup.ts", Status: "ready", Files: []string{"src/dup.ts"}, Exports: []Export{
			{Name: "twice", Line: 1}, {Name: "twice", Line: 4}, {Name: "once", Line: 7},
		}},
		{ID: "src/caller.ts", Status: "ready", InternalDeps: []string{"src/dup.ts"}},
		{ID: "src/default.ts", Status: "ready", Files: []string{"src/default.ts"}, Exports: []Export{
			{Name: "default", Line: 1}, {Name: "default", Line: 2},
		}},
	}}
	dup := orderTestPlan(t, rep, "src/dup.ts")
	if dup.Action != ActionDefer || dup.RuntimeWave != 0 || len(dup.Checks) != 1 {
		t.Fatalf("dup plan = %+v", dup)
	}
	collision := orderTestCheck(t, dup, CheckNameCollision)
	if collision.Unit != "src/dup.ts" || collision.At != "src/dup.ts:1" || collision.AlsoAt != "src/dup.ts:4" ||
		collision.Detail != "`twice` is defined twice." {
		t.Errorf("collision = %+v", collision)
	}

	caller := orderTestPlan(t, rep, "src/caller.ts")
	if caller.Action != ActionDefer || caller.RuntimeWave != 1 || len(caller.Checks) != 1 {
		t.Fatalf("caller plan = %+v", caller)
	}
	propagated := orderTestCheck(t, caller, CheckNameCollision)
	if propagated.Unit != "src/dup.ts" || propagated.At != "src/dup.ts:1" ||
		propagated.AlsoAt != "src/dup.ts:4" || propagated.Detail != collision.Detail {
		t.Errorf("propagated collision = %+v", propagated)
	}

	if plain := orderTestPlan(t, rep, "src/default.ts"); plain.Action != ActionRecord || len(plain.Checks) != 0 {
		t.Errorf("a repeated TypeScript default export should not collide: %+v", plain)
	}
}

func TestPlansClassifyParseStatusesAndRisksInCheckOrder(t *testing.T) {
	rep := &Report{Units: []Unit{
		{ID: "src/parse.ts", Status: "caution", ParseErrors: true, Files: []string{"src/parse.ts"}},
		{ID: "src/blocked.ts", Status: "blocked"},
		{ID: "src/keep.ts", Status: "keep"},
		{ID: "src/caution.ts", Status: "caution", Risks: []Risk{
			{Kind: "clock-and-random", Lines: []string{"src/caution.ts:9 now()"}},
			{Kind: "app-state", Lines: []string{"src/caution.ts:4 cache"}},
		}},
		{ID: "src/plain.ts"},
	}}
	parse := orderTestPlan(t, rep, "src/parse.ts")
	if parse.Action != ActionDefer || len(parse.Checks) != 1 || parse.Checks[0].Kind != CheckParse ||
		parse.Checks[0].Unit != "src/parse.ts" || parse.Checks[0].At != "src/parse.ts" {
		t.Errorf("parse plan = %+v", parse)
	}
	if got := orderTestPlan(t, rep, "src/blocked.ts"); got.Action != ActionDefer || len(got.Checks) != 1 ||
		got.Checks[0].Kind != CheckBlocked {
		t.Errorf("blocked plan = %+v", got)
	}
	if got := orderTestPlan(t, rep, "src/keep.ts"); got.Action != ActionDefer || len(got.Checks) != 1 ||
		got.Checks[0].Kind != CheckKeep {
		t.Errorf("keep plan = %+v", got)
	}
	caution := orderTestPlan(t, rep, "src/caution.ts")
	if caution.Action != ActionReview || len(caution.Checks) != 3 {
		t.Fatalf("caution plan = %+v", caution)
	}
	wantKinds := []Check{CheckState, CheckClockOrRandom, CheckCaution}
	for i, want := range wantKinds {
		if caution.Checks[i].Kind != want {
			t.Errorf("check %d = %s, want %s (%+v)", i, caution.Checks[i].Kind, want, caution.Checks)
		}
	}
	if caution.Checks[0].At != "src/caution.ts:4" || caution.Checks[1].At != "src/caution.ts:9" {
		t.Errorf("risk locations = %+v", caution.Checks)
	}
	if plain := orderTestPlan(t, rep, "src/plain.ts"); plain.Action != ActionRecord {
		t.Errorf("plain plan = %+v", plain)
	}
}
