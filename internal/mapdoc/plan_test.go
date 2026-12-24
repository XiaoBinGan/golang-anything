package mapdoc

import (
	"strings"
	"testing"
)

func testPort(unit, dir string) Port {
	return Port{
		Unit: unit, CrateDir: dir, PortVersion: "now", Recorded: true, Cases: 40,
		LastDiff: &Count{Matched: 40, Total: 40}, LastDiffStatus: StandingCurrent,
		LastDiffAt: &Saved{At: "2026-12-05T08:00:00Z", Port: "now"},
	}
}

func TestStagePrecedenceAndReceiptFreshness(t *testing.T) {
	passing := func(port string) *Gate {
		return &Gate{Passed: true, At: "2026-12-06T09:00:00Z", Port: port}
	}
	tests := []struct {
		name string
		make func() Port
		want Stage
	}{
		{"untrusted before changed", func() Port {
			p := testPort("src/a", "ports/a")
			p.RecordingProblems = []string{"cases edited"}
			p.ChangedUpstream = "src changed"
			return p
		}, StageUntrusted},
		{"not recorded", func() Port { p := testPort("src/a", "ports/a"); p.Recorded = false; return p }, StageNotRecorded},
		{"changed upstream", func() Port { p := testPort("src/a", "ports/a"); p.ChangedUpstream = "src changed"; return p }, StageChanged},
		{"gate pass overrides matching diff", func() Port { p := testPort("src/a", "ports/a"); p.LastGate = passing("now"); return p }, StageGatePassed},
		{"gate fail overrides matching diff", func() Port {
			p := testPort("src/a", "ports/a")
			p.LastGate = &Gate{Passed: false, Failed: []string{"tests"}, At: "2026-12-06T09:00:00Z", Port: "now"}
			return p
		}, StageGateFailed},
		{"stale gate is ignored", func() Port {
			p := testPort("src/a", "ports/a")
			p.LastGate = passing("before")
			p.LastDiff = &Count{Matched: 1, Total: 2}
			return p
		}, StageDiffers},
		{"stale gate status is ignored", func() Port {
			p := testPort("src/a", "ports/a")
			p.LastGate = passing("now")
			p.LastGateStatus = "stale"
			p.LastDiff = &Count{Matched: 1, Total: 2}
			return p
		}, StageDiffers},
		{"failed gate of an unbuilt port is kept", func() Port {
			p := testPort("src/a", "ports/a")
			p.LastGate = &Gate{Passed: false, At: "2026-12-06T09:00:00Z", Port: "now"}
			p.LastGateStatus = "stale"
			p.GateFailedUnbuilt = true
			return p
		}, StageGateFailed},
		{"failing diff", func() Port { p := testPort("src/a", "ports/a"); p.LastDiff = &Count{Matched: 31, Total: 40}; return p }, StageDiffers},
		{"matching diff", func() Port { p := testPort("src/a", "ports/a"); return p }, StageMatching},
		{"recorded without diff", func() Port { p := testPort("src/a", "ports/a"); p.LastDiff = nil; return p }, StageRecorded},
		{"zero-total diff needs a gate", func() Port { p := testPort("src/a", "ports/a"); p.LastDiff = &Count{}; return p }, StageRecorded},
		{"stale diff confidence", func() Port { p := testPort("src/a", "ports/a"); p.LastDiffStatus = "stale"; return p }, StageRecorded},
		{"diff from previous port", func() Port {
			p := testPort("src/a", "ports/a")
			p.LastDiffAt = &Saved{At: "2026-12-05T08:00:00Z", Port: "before"}
			return p
		}, StageRecorded},
		{"logged failure beats no diff", func() Port {
			p := testPort("src/a", "ports/a")
			p.LastDiff = nil
			p.LoggedGate = &LoggedGate{Passed: false, At: "2026-12-06T09:00:00Z", Port: "now"}
			return p
		}, StageLoggedFailed},
		{"logged pass with no diff", func() Port {
			p := testPort("src/a", "ports/a")
			p.LastDiff = nil
			p.LoggedGate = &LoggedGate{Passed: true, At: "2026-12-06T09:00:00Z", Port: "now"}
			return p
		}, StageLoggedPassed},
		{"logged pass yields to a differing current diff", func() Port {
			p := testPort("src/a", "ports/a")
			p.LastDiff = &Count{Matched: 1, Total: 2}
			p.LoggedGate = &LoggedGate{Passed: true, At: "2026-12-06T09:00:00Z", Port: "now"}
			return p
		}, StageDiffers},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := tc.make()
			if got := p.Stage(); got != tc.want {
				t.Fatalf("Stage = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestMatchesOriginalDoesNotTrustALiftedStaticGate(t *testing.T) {
	p := testPort("src/a", "ports/a")
	p.LastDiff = nil
	p.LastGate = &Gate{Passed: true, At: "2026-12-06T09:00:00Z", Port: "now"}
	if !p.MatchesOriginal() {
		t.Fatal("ordinary current gate pass must match the original")
	}
	p.Lifted = true
	if p.MatchesOriginal() {
		t.Fatal("lifted port matched on a static gate pass")
	}
	p.LastDiff = &Count{Matched: 40, Total: 40}
	if !p.MatchesOriginal() {
		t.Fatal("matching current diff must still prove parity for a lifted port")
	}
}

func TestNextActionsPrioritizeTrustProblemsAndUseLatestReceipts(t *testing.T) {
	differs := testPort("src/b", "ports/b")
	differs.LastDiff = &Count{Matched: 31, Total: 40}
	changed := testPort("src/c", "ports/c")
	changed.ChangedUpstream = "source changed"
	untrusted := testPort("src/a", "ports/a")
	untrusted.RecordingProblems = []string{"cases edited"}
	plan := &Plan{Root: "/repo", Ports: []Port{differs, changed, untrusted}}
	steps := plan.NextActions()
	if len(steps) != 3 {
		t.Fatalf("got %d next steps", len(steps))
	}
	if steps[0].Unit != "src/a" || steps[0].Stage != StageUntrusted ||
		steps[1].Unit != "src/c" || steps[2].Unit != "src/b" {
		t.Fatalf("wrong priority: %#v", steps)
	}
	line := plan.NextLine("/repo")
	want := "**Next:** `src/a` (recording not trusted): record it with `golang-anything record ports/a`. 2 more ports have a next step in the table below.\n"
	if line != want {
		t.Fatalf("NextLine:\n got %q\nwant %q", line, want)
	}
}

func TestNextStepCoversEveryStageAndCompletion(t *testing.T) {
	tests := []struct {
		name string
		make func() Port
		want string
	}{
		{"not recorded", func() Port { p := testPort("u", "c"); p.Recorded = false; return p }, "record it with `golang-anything record c`"},
		{"changed", func() Port { p := testPort("u", "c"); p.ChangedUpstream = "x"; return p }, "record it again with `golang-anything record c`, then diff it"},
		{"recorded", func() Port { p := testPort("u", "c"); p.LastDiff = nil; return p }, "diff it with `golang-anything diff c`"},
		{"differs", func() Port { p := testPort("u", "c"); p.LastDiff = &Count{Matched: 1, Total: 2}; return p }, "fix the port until `golang-anything diff c` matches"},
		{"matching", func() Port { return testPort("u", "c") }, "gate it with `golang-anything gate c`"},
		{"gate failed with names", func() Port {
			p := testPort("u", "c")
			p.LastGate = &Gate{Failed: []string{"clippy", "size"}, Port: "now"}
			return p
		}, "fix `clippy`, `size`, then run `golang-anything gate c`"},
		{"gate failed without names", func() Port {
			p := testPort("u", "c")
			p.LastGate = &Gate{Port: "now"}
			return p
		}, "fix the port, then run `golang-anything gate c`"},
		{"logged failed", func() Port {
			p := testPort("u", "c")
			p.LastDiff = nil
			p.LoggedGate = &LoggedGate{At: "2026-12-06T09:00:00Z", Port: "now"}
			return p
		}, "run `golang-anything gate c` here and fix what it names"},
		{"logged passed", func() Port {
			p := testPort("u", "c")
			p.LastDiff = nil
			p.LoggedGate = &LoggedGate{Passed: true, At: "2026-12-06T09:00:00Z", Port: "now"}
			return p
		}, "check it on this machine with `golang-anything gate c`"},
		{"enable", func() Port {
			p := testPort("u", "c")
			p.LastGate = &Gate{Passed: true, Port: "now"}
			p.CanEnable = true
			return p
		}, "switch it on with `golang-anything enable c`"},
		{"report", func() Port {
			p := testPort("u", "c")
			p.LastGate = &Gate{Passed: true, Port: "now"}
			return p
		}, "measure the speedup with `golang-anything report c`"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := tc.make()
			got, ok := p.NextStep()
			if !ok || got != tc.want {
				t.Fatalf("NextStep = %q, %v; want %q", got, ok, tc.want)
			}
		})
	}
	done := testPort("u", "c")
	done.LastGate = &Gate{Passed: true, Port: "now"}
	done.LastBench = &Bench{Speedup: 2, Port: "now"}
	if got, ok := done.NextStep(); ok || got != "" {
		t.Fatalf("completed port still has a step: %q, %v", got, ok)
	}
}

func TestProgressCountsStatusesAndKeepsUnitAndPortDenominators(t *testing.T) {
	fresh := testPort("src/a", "ports/a")
	fresh.Recorded, fresh.Cases, fresh.LastDiff, fresh.LastDiffAt = false, 0, nil, nil
	differs := testPort("src/b", "ports/b")
	differs.LastDiff = &Count{Matched: 31, Total: 40}
	done := testPort("src/c", "ports/c")
	done.LastGate = &Gate{Passed: true, Port: "now"}
	done.LastBench = &Bench{Port: "now"}
	done.Enabled, done.CanEnable = true, true
	plan := &Plan{
		Root: "/repo", Ports: []Port{fresh, differs, done},
		NotPorted: []Unported{{Unit: "src/d", Status: "ready"}},
	}
	text := plan.Markdown(".")
	for _, want := range []string{
		"| Ported | 3 of 4 units | `███████████████░░░░░` 75% |",
		"| Recorded | 2 of 3 ports | `█████████████░░░░░░░` 67% |",
		"| Matching the original | 1 of 3 ports | `███████░░░░░░░░░░░░░` 33% |",
		"| Gate passed | 1 of 3 ports |",
		"| Switched on | 1 of 1 port |",
		"**Next:** `src/b` (differs): fix the port until `golang-anything diff ports/b` matches. 1 more port has a next step",
		"| `src/c` | `ports/c` | gate passed, switched on | 40 | 40/40 | passed | none |",
		"| `src/d` | ready |",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("plan misses %q:\n%s", want, text)
		}
	}
}

func TestPlanShowsStaleReceiptsAndRenderedWords(t *testing.T) {
	p := testPort("src/a", "ports/a")
	p.LastDiffAt = &Saved{At: "2026-12-05T08:00:00Z", Port: "before"}
	p.LastGate = &Gate{Passed: true, At: "2026-12-06T09:00:00Z", Port: "before"}
	plan := &Plan{Root: "/repo", Ports: []Port{p}}
	text := plan.Markdown(".")
	for _, want := range []string{
		"| `src/a` | `ports/a` | recorded | 40 | 40/40 (previous port) | passed (previous port) | diff it with `golang-anything diff ports/a` |",
		"| Matching the original | 0 of 1 port |",
		"| Gate passed | 0 of 1 port |",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("plan misses %q:\n%s", want, text)
		}
	}
	if got := diffCell(&p); got != "40/40 (previous port)" {
		t.Fatalf("diffCell = %q", got)
	}
	if got := gateCell(&p); got != "passed (previous port)" {
		t.Fatalf("gateCell = %q", got)
	}
	p.LastDiffStatus = "stale"
	p.LastDiffAt.Port = "now"
	if got := diffCell(&p); got != "40/40 (not current)" {
		t.Fatalf("stale diffCell = %q", got)
	}
}

func TestMarkdownDistinguishesUnportedWorkFromUnitsKeptOnPurpose(t *testing.T) {
	plan := &Plan{
		Root: "/repo",
		NotPorted: []Unported{
			{Unit: "src/util.ts", Status: "ready", Loc: 19, Exports: 3, Readiness: 94},
			{Unit: "src/view/", Status: "keep", Loc: 3, Exports: 0, Readiness: 100, Reasons: []string{"UI code: keep in the original language."}},
			{Unit: "src/svelte.ts", Status: "blocked", Loc: 4, Exports: 0, Readiness: 92, Reasons: []string{"`svelte` has no Go equivalent."}},
		},
	}
	text := plan.Markdown(".")
	for _, want := range []string{
		"2 of these units have no port on purpose (1 blocked, 1 kept in the original), so 1 unit is left to port:",
		"- `src/svelte.ts`: blocked, `svelte` has no Go equivalent",
		"- `src/view/`: keep, UI code: keep in the original language",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("plan misses %q:\n%s", want, text)
		}
	}
	plan.NotPorted = plan.NotPorted[1:2]
	text = plan.Markdown(".")
	if !strings.Contains(text, "1 of these units has no port on purpose (0 blocked, 1 kept in the original), so 0 units are left to port:") {
		t.Errorf("single stay uses wrong verb or count:\n%s", text)
	}
}

func TestNextLineNamesFirstUnitToPortOrSaysFinished(t *testing.T) {
	done := testPort("src/a", "ports/a")
	done.LastGate = &Gate{Passed: true, Port: "now"}
	done.LastBench = &Bench{Port: "now"}
	plan := &Plan{
		Root: "/repo", Ports: []Port{done},
		NotPorted: []Unported{{Unit: "src/view/", Status: "keep"}, {Unit: "src/b", Status: "ready"}},
	}
	line := plan.NextLine("app")
	if want := "**Next:** port `src/b`, the unit `analyze` suggests first: `golang-anything bridge app src/b`.\n"; line != want {
		t.Fatalf("NextLine = %q, want %q", line, want)
	}
	plan.NotPorted = plan.NotPorted[:1]
	if got := plan.NextLine("app"); !strings.HasPrefix(got, "**Next:** nothing left. Every port passed its gate") {
		t.Fatalf("finished NextLine = %q", got)
	}
}

func TestBarIsNeverFullOrEmptyUnlessTheCountIs(t *testing.T) {
	for _, tc := range []struct {
		n, of int
		want  string
	}{
		{0, 3, "`░░░░░░░░░░░░░░░░░░░░` 0%"},
		{3, 3, "`████████████████████` 100%"},
		{1, 1000, "`█░░░░░░░░░░░░░░░░░░░` 1%"},
		{999, 1000, "`███████████████████░` 99%"},
		{0, 0, "`░░░░░░░░░░░░░░░░░░░░` 0%"},
	} {
		if got := bar(tc.n, tc.of); got != tc.want {
			t.Errorf("bar(%d, %d) = %q, want %q", tc.n, tc.of, got, tc.want)
		}
	}

}

func TestBuildPlanAndRenderPlanUseExistingCrateEvidence(t *testing.T) {
	root := crateFolder(t)
	plan, err := BuildPlan(root)
	if err != nil {
		t.Fatalf("BuildPlan: %v", err)
	}
	if got, want := plan.PortedUnits(), 1; got != want {
		t.Fatalf("PortedUnits = %d, want %d", got, want)
	}
	if len(plan.Ports) != 1 || plan.Ports[0].Cases != 2 || !plan.Ports[0].Recorded {
		t.Fatalf("unexpected collected port: %#v", plan.Ports)
	}
	if got := plan.Ports[0].Stage(); got != StageRecorded {
		t.Fatalf("stage = %q, want recorded", got)
	}
	text, err := RenderPlan(root)
	if err != nil {
		t.Fatalf("RenderPlan: %v", err)
	}
	for _, want := range []string{
		"# Port map: ",
		"1 of 1 unit has a Go port; no original changed since it was recorded.",
		"| Ported | 1 of 1 unit | `████████████████████` 100% |",
		"**Next:** `src/text.ts` (recorded): diff it with `golang-anything diff go-ports/port-rs`.",
		"| `src/text.ts` | `go-ports/port-rs` | recorded | 2 | not run | not run | diff it with `golang-anything diff go-ports/port-rs` |",
		"Every unit `analyze` found has a port.",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("RenderPlan misses %q:\n%s", want, text)
		}
	}
}
