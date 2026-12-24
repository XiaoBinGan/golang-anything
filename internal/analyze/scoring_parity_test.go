package analyze

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

func TestScoreCountsCatalogRiskIDsAndParsedLoops(t *testing.T) {
	u := Unit{
		Loc: 100, loops: 4, Bridgeable: 1,
		Exports: []Export{{Name: "walk"}},
		Risks:   []Risk{{Kind: "string-offsets", Weight: 6, Lines: []string{"a.ts:1 s[0]", "a.ts:2 s[1]"}}},
	}
	readiness, priority, density := score(u)
	if density != 6 {
		t.Fatalf("density = %v, want (4 loops + 2 string offsets) / 100 lines = 6", density)
	}
	// readiness is the upstream risk sum and size penalty; priority uses loops only,
	// never the already-penalized string-offset count.
	readinessF := 100 - 6*math.Log(3) - 2.5
	value := math.Min(4*4, 50) + 20
	wantPriority := int(math.Round(readinessF*0.5 + value*0.5))
	if readiness != int(math.Round(readinessF)) || priority != wantPriority {
		t.Fatalf("score = (%d, %d), want (%d, %d)", readiness, priority, int(math.Round(readinessF)), wantPriority)
	}
}

func TestScoreDensityIgnoresUnrelatedAndLegacyNumberRisks(t *testing.T) {
	u := Unit{Loc: 50, loops: 1, Risks: []Risk{
		{Kind: "number-semantics", Weight: 1, Lines: []string{"a:1", "a:2", "a:3"}},
		{Kind: "String offsets and slicing", Weight: 6, Lines: []string{"a:4 s[0]"}},
	}}
	_, _, density := score(u)
	if density != 4 {
		t.Fatalf("density = %v, want (1 loop + 1 legacy string offset) / 50 lines = 4", density)
	}
}

func TestStatusFollowsUpstreamRiskAndReadinessPrecedence(t *testing.T) {
	withExports := func(u Unit) Unit {
		u.Exports = []Export{{Name: "f"}}
		u.Bridgeable = 1
		return u
	}
	highLines := make([]string, 26)
	for i := range highLines {
		highLines[i] = fmt.Sprintf("a.ts:%d s[0]", i+1)
	}
	cases := []struct {
		name string
		unit Unit
		want string
	}{
		{"dynamic-code blocks even with a bridgeable export", withExports(Unit{Risks: []Risk{{Kind: "dynamic-code", Lines: []string{"a.ts:1 eval(x)"}}}}), "blocked"},
		{"legacy dynamic-code title blocks", withExports(Unit{Risks: []Risk{{Kind: "Dynamic code (eval, code built at runtime, computed import)"}}}), "blocked"},
		{"UI unit stays in the original", withExports(Unit{Files: []string{"src/App.tsx"}}), "keep"},
		{"platform-specific risk stays in the original", withExports(Unit{Risks: []Risk{{Kind: "platform-specific"}}}), "keep"},
		{"parse errors are caution", withExports(Unit{ParseErrors: true, Readiness: 100}), "caution"},
		{"readiness 50 is ready", withExports(Unit{Readiness: 50}), "ready"},
		{"readiness 49 is caution", withExports(Unit{Readiness: 49}), "caution"},
		{"more than 25 high-risk hits is caution", withExports(Unit{Readiness: 100, Risks: []Risk{{Kind: "string-offsets", Lines: highLines}}}), "caution"},
		{"blocked-only surface is blocked", Unit{Readiness: 0, Exports: []Export{{Blocked: "needs an object"}}}, "blocked"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := status(tc.unit); got != tc.want {
				t.Fatalf("status = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestUnitOfCarriesParsedLoopsAndDynamicCodeNote(t *testing.T) {
	u := unitOf("a.ts", &ts.File{Loc: 20, Loops: 3, ParseOK: true, Fns: []ts.Fn{{Name: "f"}}})
	if u.loops != 3 {
		t.Fatalf("unit loops = %d, want 3", u.loops)
	}
	blocked := unitOf("a.ts", &ts.File{Loc: 20, ParseOK: true,
		Fns:   []ts.Fn{{Name: "f"}},
		Risks: []ts.Risk{{Kind: "dynamic-code", Line: 1, Code: "eval(x)"}},
	})
	if !strings.Contains(strings.Join(notes(blocked), " | "), "dynamic code") {
		t.Fatalf("dynamic-code note missing: %v", notes(blocked))
	}
}
