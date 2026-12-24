package report

import (
	"encoding/xml"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/bench"
	"github.com/XiaoBinGan/golang-anything/internal/diff"
)

func validSVG(t *testing.T, svg string) {
	t.Helper()
	if !strings.HasPrefix(strings.TrimSpace(svg), "<svg") {
		t.Fatalf("not an SVG: %s", svg)
	}
	var doc struct {
		XMLName xml.Name
	}
	if err := xml.Unmarshal([]byte(svg), &doc); err != nil {
		t.Fatalf("invalid SVG: %v\n%s", err, svg)
	}
}

func TestCardSaysHowMuchWasProvedAndWhere(t *testing.T) {
	card := Card{
		Unit: "src/text.ts", Crate: "example.com/x/port-rs",
		Cases: 10, Matched: 10, Throws: 2, CoveredThrows: 2,
		Bridge: "in-process addon", Machine: "darwin/arm64, 10 CPUs", At: "2026-01-01 00:00",
	}
	text := card.Text()
	for _, want := range []string{
		"`src/text.ts` ported to Go",
		"10 / 10",
		"2 of 2",
		"in-process addon",
		"golang-anything report",
		"| Speedup, call included | nothing to compare |",
		"| Fallback to the original | 0.0% (0 of 10 recorded cases) |",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("report is missing %q:\n%s", want, text)
		}
	}
	// The card carries the same numbers and stays valid XML.
	svg := card.svg()
	validSVG(t, svg)
	for _, want := range []string{
		"10 of 10 recorded cases match",
		"Same result as the original on all 10 recorded cases",
		"Fallback to the original: 0.0% of cases",
		"in-process addon",
		"src/text.ts",
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("card is missing %q:\n%s", want, svg)
		}
	}
	if strings.Contains(svg, "&&") {
		t.Error("an unescaped ampersand would break the SVG")
	}
}

func TestAFailingCardIsDrawnInTheOtherColour(t *testing.T) {
	pass := Card{Cases: 4, Matched: 4, Unit: "u", Crate: "c"}.svg()
	fail := Card{Cases: 4, Matched: 3, Unit: "u", Crate: "c"}.svg()
	if pass == fail {
		t.Error("a report that does not pass must not look like one that does")
	}
	if !strings.Contains(fail, "#8a6d1f") {
		t.Errorf("the failing accent is missing:\n%s", fail)
	}
	if !strings.Contains(pass, "#e8561a") {
		t.Errorf("the passing accent is missing:\n%s", pass)
	}
}

func TestRunWritesBothFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"),
		[]byte(`{"unit":"src/a.ts","crate":"example.com/x","exports":[{"name":"f","throw_lines":[3]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// No cases yet: `diff` refuses, which is the right answer rather than an empty report.
	if _, err := Run(Options{CrateDir: dir, SkipBench: true}); err == nil {
		t.Error("a crate without a recording must not produce a report")
	}
}

func TestTimesAndTimingThresholds(t *testing.T) {
	if got := tableSpeed(2.0); got != "2.0x" {
		t.Errorf("tableSpeed(2.0) = %q", got)
	}
	if got := tableSpeed(0.5); got != "2.0x slower" {
		t.Errorf("tableSpeed(0.5) = %q", got)
	}
	if got := speedPhrase(0.04); got != "25x slower" {
		t.Errorf("speedPhrase(0.04) = %q", got)
	}
	if got := speedPhrase(2.0); got != "2.0x faster" {
		t.Errorf("speedPhrase(2.0) = %q", got)
	}
	for _, tt := range []struct {
		value float64
		want  string
	}{
		{999.6, "1.0 µs"},
		{999_999, "1.0 ms"},
		{999_999_999, "1.00 s"},
		{999, "999 ns"},
		{999_000, "999.0 µs"},
		{999_000_000, "999.0 ms"},
		{500, "500 ns"},
		{1_500_000, "1.5 ms"},
	} {
		if got := ns(tt.value); got != tt.want {
			t.Errorf("ns(%g) = %q, want %q", tt.value, got, tt.want)
		}
	}
	if got := times(9.96); got != "10x" {
		t.Errorf("times(9.96) = %q", got)
	}
	if got := times(9.94); got != "9.9x" {
		t.Errorf("times(9.94) = %q", got)
	}
	if got := times(31.4); got != "31x" {
		t.Errorf("times(31.4) = %q", got)
	}
}

func TestFallbackPercentNeverRoundsToNoneOrAll(t *testing.T) {
	for _, tt := range []struct {
		fallbacks, total int
		want             string
	}{
		{0, 10_000, "0.0%"},
		{10_000, 10_000, "100.0%"},
		{1, 10_000, "<0.1%"},
		{9_999, 10_000, ">99.9%"},
		{1, 4, "25.0%"},
	} {
		if got := fallbackPercent(tt.fallbacks, tt.total); got != tt.want {
			t.Errorf("fallbackPercent(%d, %d) = %q, want %q", tt.fallbacks, tt.total, got, tt.want)
		}
	}
}

func TestCardShowsTheFallbackWithoutRoundingItAway(t *testing.T) {
	card := Card{Cases: 2001, Matched: 2001, FallbackCases: 1, Unit: "u", Crate: "c"}
	if got, want := card.Text(), "| Fallback to the original | <0.1% (1 of 2001 recorded cases) |"; !strings.Contains(got, want) {
		t.Errorf("report is missing %q:\n%s", want, got)
	}
	if got := card.svg(); !strings.Contains(got, "Fallback to the original: &lt;0.1% of cases") {
		t.Errorf("card does not escape and show the fallback:\n%s", got)
	}
	card.Cases, card.Matched, card.FallbackCases = 2000, 2000, 1999
	if got, want := card.Text(), "| Fallback to the original | >99.9% (1999 of 2000 recorded cases) |"; !strings.Contains(got, want) {
		t.Errorf("report is missing %q:\n%s", want, got)
	}
	if got := card.svg(); !strings.Contains(got, "Fallback to the original: &gt;99.9% of cases") {
		t.Errorf("card does not escape and show the fallback:\n%s", got)
	}
}

func TestCardWithNothingTimedClaimsNoSpeed(t *testing.T) {
	card := Card{
		Unit: "dedupe.ts", Crate: "fuzzy-rs", Cases: 412, Matched: 412,
		Speedup: 1.0,
		Bench: []bench.Row{{
			Name: "dedupe", Cases: 412, OriginalNS: 9_120_000, PortNS: 290_000,
			Speedup: 31.4, Failing: true,
		}},
		Bridge: "in-process addon", Machine: "Apple M4, 10 cores", At: "2026-01-01 00:00",
	}
	text := card.Text()
	for _, want := range []string{
		"| Speedup, call included | nothing to compare |",
		"| `dedupe` | 412 | 9.1 ms | 290.0 µs | left out: cases do not match |",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("report is missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "geometric mean") {
		t.Errorf("a report with no matching row must not claim a geometric mean:\n%s", text)
	}
	svg := card.svg()
	validSVG(t, svg)
	for _, want := range []string{
		"nothing to compare",
		`width="0" height="14"`,
		"Fallback to the original:",
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("card is missing %q:\n%s", want, svg)
		}
	}
	if strings.Contains(svg, "faster") || strings.Contains(svg, "slower") {
		t.Errorf("card claims a speed when every row failed:\n%s", svg)
	}
	if got := (Card{Cases: 3, Matched: 3, Unit: "u", Crate: "c"}).svg(); !strings.Contains(got, "nothing to compare") {
		t.Errorf("empty bench must not claim a speed:\n%s", got)
	}
}

func TestSlowerPortSaysSlowerInTheLabelAndTables(t *testing.T) {
	card := Card{
		Unit: "dedupe.ts", Crate: "fuzzy-rs", Cases: 412, Matched: 412,
		Speedup: 0.04,
		Bench: []bench.Row{{
			Name: "dedupe", Cases: 412, OriginalNS: 290_000, PortNS: 9_120_000, Speedup: 0.04,
		}},
		Bridge: "in-process addon", Machine: "Apple M4, 10 cores",
	}
	text := card.Text()
	for _, want := range []string{
		"| Speedup, call included | 25x slower (geometric mean) |",
		"| `dedupe` | 412 | 290.0 µs | 9.1 ms | 25x slower |",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("report is missing %q:\n%s", want, text)
		}
	}
	svg := card.svg()
	validSVG(t, svg)
	for _, want := range []string{
		`aria-label="fuzzy-rs: 412 of 412 recorded cases match, 25x slower"`,
		`<tspan font-weight="700" fill="#e8561a">25x slower</tspan>`,
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("card is missing %q:\n%s", want, svg)
		}
	}
	if strings.Contains(svg, "0.0x") || strings.Contains(text, "0.0x") {
		t.Errorf("a slowdown must not print as 0.0x:\n%s\n%s", text, svg)
	}
}

func TestOneRecordedCaseReadsSingularInHeadlineAndFallback(t *testing.T) {
	card := Card{Cases: 1, Matched: 1, FallbackCases: 1, Unit: "u", Crate: "c"}
	text := card.Text()
	if !strings.Contains(text, "| Fallback to the original | 100.0% (1 of 1 recorded case) |") {
		t.Errorf("fallback row is not singular:\n%s", text)
	}
	if strings.Contains(text, "1 recorded cases") {
		t.Errorf("report says `1 recorded cases`:\n%s", text)
	}
	svg := card.svg()
	validSVG(t, svg)
	for _, want := range []string{
		"Same result as the original on all 1 recorded case:",
		`aria-label="c: 1 of 1 recorded case match, nothing to compare"`,
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("card is missing %q:\n%s", want, svg)
		}
	}
	if strings.Contains(svg, "1 recorded cases") {
		t.Errorf("card says `1 recorded cases`:\n%s", svg)
	}
}

func TestSVGEscapesProjectTextOnce(t *testing.T) {
	if got, want := esc("&<>\""), "&amp;&lt;&gt;&quot;"; got != want {
		t.Errorf("esc = %q, want %q", got, want)
	}
	if got, want := esc("&lt;"), "&amp;lt;"; got != want {
		t.Errorf("esc double-decoded: %q, want %q", got, want)
	}
	card := Card{
		Unit: "src/<a&b>.ts", Crate: "x&y", Cases: 400, Matched: 400,
		Bridge: "bridge<&>", Machine: "test&box", At: "now<&>",
	}
	svg := card.svg()
	validSVG(t, svg)
	for _, want := range []string{
		"src/&lt;a&amp;b&gt;.ts",
		"x&amp;y",
		"bridge&lt;&amp;&gt;",
		"test&amp;box",
		"now&lt;&amp;&gt;",
		"400 of 400 recorded cases match",
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("card is missing %q:\n%s", want, svg)
		}
	}
}

func TestReportVerdictLeavesFailingRowsOut(t *testing.T) {
	out := diff.Outcome{
		Missing:     []string{"gone"},
		PerFn:       map[string]int{"f": 3, "g": 2, "gone": 4, "unrecorded": 0},
		MatchedByFn: map[string]int{"f": 2, "g": 2},
	}
	rows := []bench.Row{
		{Name: "f", Speedup: 100},
		{Name: "g", Speedup: 4},
		{Name: "gone", Speedup: 9},
		{Name: "unrecorded", Speedup: 9},
	}
	markFailing(rows, out)
	if !rows[0].Failing || rows[1].Failing || !rows[2].Failing || rows[3].Failing {
		t.Fatalf("failing flags = %v, %v, %v, %v; want true, false, true, false",
			rows[0].Failing, rows[1].Failing, rows[2].Failing, rows[3].Failing)
	}
	if got := fallbackCases(out.Missing, out.PerFn); got != 4 {
		t.Errorf("fallbackCases = %d, want 4", got)
	}
	// Only g and unrecorded count; sqrt(4*9) = 6, not the failing row's 100.
	if got := timedSpeedup(rows); math.Abs(got-6) > 1e-12 {
		t.Errorf("timedSpeedup = %g, want 6", got)
	}
	if got := timedSpeedup(nil); got != 0 {
		t.Errorf("timedSpeedup(nil) = %g, want 0", got)
	}
}

func TestSVGBarsAndPerCallLabelCountOnlyMatchingRows(t *testing.T) {
	card := Card{
		Unit: "u", Crate: "c", Cases: 10, Matched: 10, Speedup: 2,
		Bench: []bench.Row{
			{Name: "ok", Cases: 5, OriginalNS: 100, PortNS: 50, Speedup: 2},
			{Name: "also-ok", Cases: 5, OriginalNS: 100, PortNS: 50, Speedup: 2},
			{Name: "bad", Cases: 5, OriginalNS: 900, PortNS: 100, Speedup: 9, Failing: true},
		},
	}
	svg := card.svg()
	validSVG(t, svg)
	if !strings.Contains(svg, "per call, matching functions") {
		t.Errorf("the label must say only matching functions were timed:\n%s", svg)
	}
	if !strings.Contains(svg, ">200 ns<") {
		t.Errorf("the original panel must count the matching row only:\n%s", svg)
	}
	if strings.Contains(svg, ">1.0 µs<") || strings.Contains(svg, ">900 ns<") {
		t.Errorf("a failing row's time leaked into the panel:\n%s", svg)
	}
	if strings.Contains(svg, ">9") || !strings.Contains(svg, "2.0x faster") {
		t.Errorf("a failing row's speed leaked into the verdict:\n%s", svg)
	}
}
