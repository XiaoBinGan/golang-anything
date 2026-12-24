// Package report writes a unit's result for a pull request or a README: REPORT.md and card.svg.
//
// Every number comes from a run made for the report — `diff` for the cases, `bench` for the speedup —
// so a report cannot claim what the port does not do. The card is drawn by hand: a small SVG that reads
// at README size and carries the same numbers.
package report

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/XiaoBinGan/golang-anything/internal/bench"
	"github.com/XiaoBinGan/golang-anything/internal/diff"
)

// Options is one report run.
type Options struct {
	CrateDir string
	Out      string
	MinMS    int
	// SkipBench keeps the report fast when a person only wants the case numbers.
	SkipBench bool
}

// Card is the report's content, and what gets written.
type Card struct {
	Unit          string      `json:"unit"`
	Crate         string      `json:"crate"`
	Cases         int         `json:"cases"`
	Matched       int         `json:"matched"`
	FallbackCases int         `json:"fallback_cases"`
	Throws        int         `json:"throw_paths"`
	CoveredThrows int         `json:"covered_throw_paths"`
	Blocked       []string    `json:"blocked,omitempty"`
	Speedup       float64     `json:"speedup"`
	Bench         []bench.Row `json:"bench,omitempty"`
	Bridge        string      `json:"bridge"`
	Machine       string      `json:"machine"`
	At            string      `json:"at"`
	Markdown      string      `json:"markdown_file"`
	SVG           string      `json:"svg_file"`
}

// Rate is the share of recorded cases the port answers.
func (c Card) Rate() float64 {
	if c.Cases == 0 {
		return 0
	}
	return float64(c.Matched) / float64(c.Cases) * 100
}

// Run measures the crate and writes both files.
func Run(opts Options) (Card, error) {
	dir, err := filepath.Abs(opts.CrateDir)
	if err != nil {
		return Card{}, err
	}
	m, err := readManifest(dir)
	if err != nil {
		return Card{}, err
	}
	out, err := diff.Run(diff.Options{CrateDir: dir, Shown: 0})
	if err != nil {
		return Card{}, err
	}
	card := Card{
		Unit:          m.Unit,
		Crate:         m.Crate,
		Cases:         out.Cases,
		Matched:       out.Matched,
		FallbackCases: fallbackCases(out.Missing, out.PerFn),
		Throws:        m.Throws(),
		Blocked:       m.BlockedNames(),
		Bridge:        bridgeKind(dir),
		Machine:       machine(),
		At:            time.Now().Format("2006-01-02 15:04"),
	}
	// A throw path counts as proved only when a recorded case for that function raised.
	for _, e := range m.Exports {
		if len(e.ThrowLines) > 0 && out.ErrorCases[e.Name] > 0 {
			card.CoveredThrows++
		}
	}
	if !opts.SkipBench {
		res, err := bench.Run(bench.Options{CrateDir: dir, MinMS: opts.MinMS})
		if err != nil {
			return Card{}, fmt.Errorf("bench: %w", err)
		}
		card.Bench = res.Rows
		markFailing(card.Bench, out)
		// The verdict only counts rows whose cases all match. A failing row's time is the
		// cost of a panic or a missing port, not the cost of the work a caller would do.
		card.Speedup = timedSpeedup(card.Bench)
	}
	outDir := dir
	if opts.Out != "" {
		outDir, err = filepath.Abs(opts.Out)
		if err != nil {
			return Card{}, err
		}
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			return Card{}, err
		}
	}
	card.Markdown = filepath.Join(outDir, "REPORT.md")
	card.SVG = filepath.Join(outDir, "card.svg")
	if err := os.WriteFile(card.Markdown, []byte(card.Text()), 0o644); err != nil {
		return Card{}, err
	}
	if err := os.WriteFile(card.SVG, []byte(card.svg()), 0o644); err != nil {
		return Card{}, err
	}
	return card, nil
}

// fallbackCases counts the recorded cases the original has to answer because the port lacks the
// function. It is the same count upstream reads from its diff outcome.
func fallbackCases(missing []string, perFn map[string]int) int {
	total := 0
	for _, name := range missing {
		total += perFn[name]
	}
	return total
}

// markFailing leaves out a row when any recorded case for its function does not match, or the
// port does not provide the function at all. This mirrors upstream's harness::failing.
func markFailing(rows []bench.Row, out diff.Outcome) {
	missing := make(map[string]bool, len(out.Missing))
	for _, name := range out.Missing {
		missing[name] = true
	}
	for i := range rows {
		name := strings.TrimPrefix(rows[i].Name, "class ")
		total := out.PerFn[name]
		rows[i].Failing = missing[name] || (total > 0 && out.MatchedByFn[name] < total)
	}
}

// timedSpeedup is the geometric mean over rows whose cases all match. No eligible row means no
// speed claim: the card says "nothing to compare" rather than showing the zero or the old mean.
func timedSpeedup(rows []bench.Row) float64 {
	sum, count := 0.0, 0
	for _, row := range rows {
		if row.Failing || row.Speedup <= 0 {
			continue
		}
		sum += math.Log(math.Max(row.Speedup, 1e-9))
		count++
	}
	if count == 0 {
		return 0
	}
	return math.Exp(sum / float64(count))
}

func (c Card) timedRows() []bench.Row {
	out := make([]bench.Row, 0, len(c.Bench))
	for _, row := range c.Bench {
		if !row.Failing {
			out = append(out, row)
		}
	}
	return out
}

// nothingTimed is true when no matching function was timed. Report suppresses the speed in that
// case because the bench ratio would describe a failing call, not the port.
func (c Card) nothingTimed() bool {
	return len(c.timedRows()) == 0 || c.Speedup <= 0
}

// manifest is the part of golang-anything.json a report needs.
type manifest struct {
	Unit    string `json:"unit"`
	Crate   string `json:"crate"`
	Exports []struct {
		Name       string `json:"name"`
		ThrowLines []int  `json:"throw_lines"`
		Blocked    string `json:"blocked"`
	} `json:"exports"`
}

// Throws counts the error paths the gate insists on.
func (m manifest) Throws() int {
	n := 0
	for _, e := range m.Exports {
		n += len(e.ThrowLines)
	}
	return n
}

// BlockedNames lists what stays in the original.
func (m manifest) BlockedNames() []string {
	var out []string
	for _, e := range m.Exports {
		if e.Blocked != "" {
			out = append(out, e.Name+" ("+e.Blocked+")")
		}
	}
	return out
}

func readManifest(dir string) (manifest, error) {
	var m manifest
	raw, err := os.ReadFile(filepath.Join(dir, "golang-anything.json"))
	if err != nil {
		return m, err
	}
	return m, json.Unmarshal(raw, &m)
}

// bridgeKind says which path the wrapper takes, because the number means nothing without it.
func bridgeKind(dir string) string {
	if fileExists(filepath.Join(dir, "addon.node")) {
		return "in-process addon"
	}
	if fileExists(filepath.Join(dir, "portctl")) {
		return "stdio process"
	}
	return "none built"
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func machine() string {
	return fmt.Sprintf("%s/%s, %d CPUs", runtime.GOOS, runtime.GOARCH, runtime.NumCPU())
}

// Text is the report body, also written to Markdown (the field names the file).
func (c Card) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "## `%s` ported to Go\n\n", c.Unit)
	b.WriteString("| | |\n| --- | --- |\n")
	fmt.Fprintf(&b, "| Crate | `%s` |\n", c.Crate)
	fmt.Fprintf(&b, "| Recorded cases matched | %d / %d (%.1f%%) |\n", c.Matched, c.Cases, c.Rate())
	if c.nothingTimed() {
		b.WriteString("| Speedup, call included | nothing to compare |\n")
	} else {
		fmt.Fprintf(&b, "| Speedup, call included | %s (geometric mean) |\n", tableSpeed(c.Speedup))
	}
	fmt.Fprintf(&b, "| Fallback to the original | %s (%d of %s) |\n",
		fallbackPercent(c.FallbackCases, c.Cases), c.FallbackCases, count(c.Cases, "recorded case"))
	fmt.Fprintf(&b, "| Throw paths with a recorded failing case | %d of %d |\n", c.CoveredThrows, c.Throws)
	fmt.Fprintf(&b, "| Bridge | %s |\n", c.Bridge)
	fmt.Fprintf(&b, "| Measured | %s on %s |\n", c.At, c.Machine)
	if len(c.Blocked) > 0 {
		fmt.Fprintf(&b, "| Stays in the original | %s |\n", strings.Join(c.Blocked, "; "))
	}
	if len(c.Bench) > 0 {
		b.WriteString("\n| Function | Cases | Original per call | Go per call | Speedup |\n| --- | ---: | ---: | ---: | ---: |\n")
		for _, r := range c.Bench {
			speed := tableSpeed(r.Speedup)
			if r.Failing {
				speed = "left out: cases do not match"
			}
			fmt.Fprintf(&b, "| `%s` | %d | %s | %s | %s |\n", r.Name, r.Cases,
				ns(r.OriginalNS), ns(r.PortNS), speed)
		}
	}
	b.WriteString("\nEvery number above comes from `golang-anything diff` and `golang-anything bench` on this crate; ")
	b.WriteString("regenerate with `golang-anything report " + c.Crate + "`.\n")
	return b.String()
}

// svg draws the card: the original and Go panels, the verdict, and the limits of that verdict.
// The shape follows upstream's light report card, using only the measurements Go's report has.
func (c Card) svg() string {
	const width, height = 1200, 600
	const font = "-apple-system, BlinkMacSystemFont, 'Segoe UI', Helvetica, Arial, sans-serif"
	const mono = "ui-monospace, SFMono-Regular, Menlo, Consolas, monospace"

	accent := "#e8561a"
	if c.Matched != c.Cases || c.Cases == 0 {
		accent = "#8a6d1f" // a report that does not pass says so in colour too
	}
	timed := c.timedRows()
	nothing := c.nothingTimed()
	var original, port float64
	for _, row := range timed {
		original += row.OriginalNS
		port += row.PortNS
	}
	scale := math.Max(original, port)
	if scale < 1 {
		scale = 1
	}
	bar := func(v float64) float64 {
		if nothing {
			return 0
		}
		return math.Max(5, 470*v/scale)
	}
	timing := func(v float64) string {
		if nothing {
			return "–"
		}
		return ns(v)
	}
	speed := "nothing to compare"
	if !nothing {
		speed = speedPhrase(c.Speedup)
	}
	headline := fmt.Sprintf("%d of %s match the original", c.Matched, count(c.Cases, "recorded case"))
	if c.Cases > 0 && c.Matched == c.Cases {
		headline = "Same result as the original on all " + count(c.Cases, "recorded case")
	}
	perCall := "per call, all functions"
	switch {
	case len(timed) == 1:
		perCall = "per call"
	case len(timed) < len(c.Bench):
		perCall = "per call, matching functions"
	}
	// The Go header is wider than upstream's brand, and a crate can be a full import path.
	// Keep the title in its column instead of drawing it over the brand or off the card.
	titleSize := 34
	switch n := utf8.RuneCountInString(c.Crate); {
	case n > 68:
		titleSize = 14
	case n > 58:
		titleSize = 16
	case n > 48:
		titleSize = 18
	case n > 38:
		titleSize = 20
	case n > 22:
		titleSize = 24
	}
	state := c.Bridge
	if state == "" {
		state = "none built"
	}
	subtitle := c.Unit
	if c.Bridge != "" {
		subtitle += " · " + c.Bridge
	}
	measured := ""
	if c.At != "" {
		measured = "Measured " + c.At
	}
	label := fmt.Sprintf("%s: %d of %s match, %s", c.Crate, c.Matched,
		count(c.Cases, "recorded case"), speed)

	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="1200" height="600" viewBox="0 0 1200 600" role="img" aria-label="` + esc(label) + `">` + "\n")
	b.WriteString(`<rect width="1200" height="600" fill="#ffffff"/>` + "\n")
	fmt.Fprintf(&b, `<g font-family="%s">`+"\n", font)
	fmt.Fprintf(&b, `<rect x="64" y="52" width="60" height="60" rx="14" fill="%s"/>`+"\n", accent)
	fmt.Fprintf(&b, `<text x="94" y="93" text-anchor="middle" font-family="%s" font-size="26" font-weight="700" fill="#ffffff">Go</text>`+"\n", mono)
	fmt.Fprintf(&b, `<text x="140" y="94" font-size="34" font-weight="700" fill="#1a1a1a">golang-anything</text>`+"\n")
	fmt.Fprintf(&b, `<text x="430" y="94" font-size="%d" font-weight="700" fill="#1a1a1a">%s, ported to <tspan fill="%s">Go</tspan></text>`+"\n",
		titleSize, esc(c.Crate), accent)
	fmt.Fprintf(&b, `<text x="64" y="140" font-size="18" fill="#666666">%s</text>`+"\n", esc(subtitle))
	fmt.Fprintf(&b, `<rect x="64" y="172" width="520" height="230" rx="20" fill="#ffffff" stroke="#e5e5e5" stroke-width="3"/>`+"\n")
	fmt.Fprintf(&b, `<text x="96" y="218" font-size="26" font-weight="700" fill="#1a1a1a">Original</text>`+"\n")
	fmt.Fprintf(&b, `<text x="552" y="218" font-size="17" fill="#666666" text-anchor="end">%s</text>`+"\n", esc(perCall))
	fmt.Fprintf(&b, `<text x="96" y="318" font-family="%s" font-size="64" font-weight="700" fill="#1a1a1a">%s</text>`+"\n", mono, esc(timing(original)))
	fmt.Fprintf(&b, `<rect x="96" y="360" width="%.0f" height="14" rx="7" fill="#9e9e9e"/>`+"\n", bar(original))
	fmt.Fprintf(&b, `<rect x="616" y="172" width="520" height="230" rx="20" fill="#fdf4ef" stroke="#f2b89a" stroke-width="3"/>`+"\n")
	fmt.Fprintf(&b, `<text x="648" y="218" font-size="26" font-weight="700" fill="#1a1a1a">Go port</text>`+"\n")
	fmt.Fprintf(&b, `<text x="1104" y="218" font-size="17" fill="#666666" text-anchor="end">%s</text>`+"\n", esc(state))
	fmt.Fprintf(&b, `<text x="648" y="318" font-family="%s" font-size="64" font-weight="700" fill="%s">%s</text>`+"\n", mono, accent, esc(timing(port)))
	fmt.Fprintf(&b, `<rect x="648" y="360" width="%.0f" height="14" rx="7" fill="%s"/>`+"\n", bar(port), accent)
	fmt.Fprintf(&b, `<text x="600" y="460" font-size="28" fill="#1a1a1a" text-anchor="middle">%s: <tspan font-weight="700" fill="%s">%s</tspan></text>`+"\n",
		esc(headline), accent, esc(speed))
	fmt.Fprintf(&b, `<text x="600" y="500" font-size="18" fill="#777777" text-anchor="middle">Fallback to the original: %s of cases · call included · %s</text>`+"\n",
		esc(fallbackPercent(c.FallbackCases, c.Cases)), esc(c.Machine))
	fmt.Fprintf(&b, `<text x="600" y="528" font-size="16" fill="#b45309" text-anchor="middle">%s</text>`+"\n", esc(measured))
	b.WriteString(`<text x="600" y="556" font-size="17" fill="#888888" text-anchor="middle">github.com/XiaoBinGan/golang-anything</text>` + "\n")
	b.WriteString("</g>\n</svg>\n")
	return b.String()
}

// count writes one as singular and everything else as plural, as upstream report.rs does.
func count(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// fallbackPercent keeps a non-zero share from rounding to 0.0%, and a share below the total from
// rounding to 100.0%. Only exact none and all keep those two labels.
func fallbackPercent(fallbacks, total int) string {
	share := fmt.Sprintf("%.1f", 100*float64(fallbacks)/float64(max(total, 1)))
	if fallbacks > 0 && share == "0.0" {
		return "<0.1%"
	}
	if fallbacks < total && share == "100.0" {
		return ">99.9%"
	}
	return share + "%"
}

// times prints a speedup with a whole number from 10x up, where one decimal adds nothing.
func times(x float64) string {
	if x >= 9.95 {
		return fmt.Sprintf("%.0fx", x)
	}
	return fmt.Sprintf("%.1fx", x)
}

// speedPhrase reads as a verdict at or above parity and names the slowdown below it, so a ratio
// like 0.04 can never print as "0.0x".
func speedPhrase(speedup float64) string {
	if speedup >= 1.0 {
		return times(speedup) + " faster"
	}
	return times(1.0/math.Max(speedup, 1e-9)) + " slower"
}

// tableSpeed keeps the bare "Nx" for a faster port and names the slowdown below parity.
func tableSpeed(speedup float64) string {
	if speedup >= 1.0 {
		return times(speedup)
	}
	return speedPhrase(speedup)
}

// ns rounds into the unit a reader expects: 999.6 ns is 1.0 µs, and 999_999 ns is 1.0 ms.
func ns(v float64) string {
	switch {
	case v >= 999_950_000:
		return fmt.Sprintf("%.2f s", v/1e9)
	case v >= 999_950:
		return fmt.Sprintf("%.1f ms", v/1e6)
	case v >= 999.5:
		return fmt.Sprintf("%.1f µs", v/1e3)
	}
	return fmt.Sprintf("%.0f ns", v)
}

// esc keeps the SVG well formed: a unit path can hold `&` or `<`.
func esc(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return r.Replace(s)
}
