// Package report writes a unit's result for a pull request or a README: REPORT.md and card.svg.
//
// Every number comes from a run made for the report — `diff` for the cases, `bench` for the speedup —
// so a report cannot claim what the port does not do. The card is drawn by hand: a small SVG that reads
// at README size and carries the same numbers.
package report

import (
	"bytes"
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
	"github.com/XiaoBinGan/golang-anything/internal/fuzz"
	"github.com/XiaoBinGan/golang-anything/internal/harness"
	"github.com/XiaoBinGan/golang-anything/internal/recording"
)

// Schema names the shape of report.json.
const Schema = "golang-anything/report@1"

// EndState is what a unit's bindings are for once the port is done. The manifest names it as
// one of replace, bindings or scaffold, the same three choices upstream's bridge --end-state
// records.
type EndState string

const (
	EndStateReplace  EndState = "replace"
	EndStateBindings EndState = "bindings"
	EndStateScaffold EndState = "scaffold"
)

// Name is the manifest spelling of the end state.
func (e EndState) Name() string { return string(e) }

// AfterCutOver is what is left to do once the port matches.
func (e EndState) AfterCutOver() string {
	switch e {
	case EndStateReplace:
		return "delete the original once callers use the Go port"
	case EndStateBindings:
		return "the bindings stay as public API: version and document them"
	case EndStateScaffold:
		return "delete the bindings at cut-over"
	default:
		return ""
	}
}

// Intended is one known-diffs.jsonl entry as reviewers read it. The arguments stay a hash or
// class description; the actual input lives in the crate's own known-diffs file.
type Intended struct {
	Function string `json:"function"`
	Args     string `json:"args"`
	Reason   string `json:"reason"`
}

// Kept is one export left in the original language, with where it is and why.
type Kept struct {
	Name   string `json:"name"`
	File   string `json:"file"`
	Line   int    `json:"line"`
	Reason string `json:"reason"`
}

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
	Schema    string   `json:"schema"`
	Unit      string   `json:"unit"`
	Crate     string   `json:"crate"`
	Functions []string `json:"functions"`
	// Language and LanguageID name the original language when the manifest knows it.
	Language   string `json:"language"`
	LanguageID string `json:"language_id"`

	Cases         int      `json:"cases"`
	Matched       int      `json:"matched"`
	Accepted      int      `json:"accepted"`
	FallbackCases int      `json:"fallback_cases"`
	Throws        int      `json:"throw_paths"`
	CoveredThrows int      `json:"covered_throw_paths"`
	Blocked       []string `json:"blocked,omitempty"`
	// Comparison is what the cases were compared under; empty means exact.
	Comparison string `json:"comparison"`
	// Notes says what the card leans on besides a clean diff: accepted differences, error
	// comparison wording, a recording caveat. Empty notes are omitted from JSON.
	Notes []string `json:"notes,omitempty"`
	// Enabled is the unit's enable state, nil where enable does not apply.
	Enabled *bool `json:"enabled"`
	// The distinct differences still left, most cases first (report keeps at most five).
	Differences []diff.Group `json:"differences,omitempty"`
	// EndState is what the bindings are for once the port is done; nil means not chosen.
	EndState *EndState `json:"end_state"`
	// Intended lists known-diffs.jsonl entries, the inputs the port is meant to answer
	// differently.
	Intended []Intended `json:"intended,omitempty"`
	// Kept lists exports left in the original language and why.
	Kept []Kept `json:"kept,omitempty"`

	Speedup float64     `json:"speedup"`
	Bench   []bench.Row `json:"bench,omitempty"`
	Bridge  string      `json:"bridge"`
	Machine string      `json:"machine"`
	At      string      `json:"at"`
	// Markdown and SVG are the two rendered files' paths.
	Markdown string `json:"markdown_file"`
	SVG      string `json:"svg_file"`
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
	if msg, err := fuzz.RecoverInterrupted(dir); err != nil {
		return Card{}, err
	} else if msg != "" {
		fmt.Fprintln(os.Stderr, msg)
	}
	unlock, err := harness.LockRecording(dir)
	if err != nil {
		return Card{}, err
	}
	defer unlock()
	verificationNotes, err := verifyRecording(dir, m)
	if err != nil {
		return Card{}, err
	}
	out, err := diff.Run(diff.Options{CrateDir: dir, Shown: 0})
	if err != nil {
		return Card{}, err
	}
	endState, err := parseEndState(m.EndState)
	if err != nil {
		return Card{}, err
	}
	intended, err := intendedDiffs(dir)
	if err != nil {
		return Card{}, err
	}
	comparison := recording.ReadLoosening(dir)
	card := Card{
		Schema:        Schema,
		Unit:          m.Unit,
		Crate:         m.Crate,
		Functions:     m.FunctionNames(),
		Language:      m.Language,
		LanguageID:    strings.ToLower(m.Language),
		Cases:         out.Cases,
		Matched:       out.Matched,
		Accepted:      out.Accepted,
		FallbackCases: fallbackCases(out.Missing, out.PerFn),
		Throws:        m.Throws(),
		Blocked:       m.BlockedNames(),
		Comparison:    comparison.Line(),
		EndState:      endState,
		Intended:      intended,
		Kept:          m.JsOnly,
		Bridge:        bridgeKind(dir),
		Machine:       machine(),
		At:            time.Now().Format("2006-01-02 15:04"),
	}
	card.Notes = append(card.Notes, verificationNotes...)
	if note, ok := acceptedNote(out.Accepted, out.Cases); ok {
		card.Notes = append(card.Notes, note)
	}
	if note, ok := comparison.MessagesLine(); ok {
		card.Notes = append(card.Notes, note)
	}
	if len(out.Groups) > 5 {
		card.Differences = append([]diff.Group(nil), out.Groups[:5]...)
	} else if len(out.Groups) > 0 {
		card.Differences = append([]diff.Group(nil), out.Groups...)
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
	raw, err := json.MarshalIndent(card, "", "  ")
	if err != nil {
		return Card{}, fmt.Errorf("report.json: %w", err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "report.json"), append(raw, '\n'), 0o644); err != nil {
		return Card{}, err
	}
	return card, nil
}

// parseEndState reads the manifest's end_state. An empty value means the user has not chosen
// one; any other value must be one of the three choices upstream records. A typo must fail the
// report rather than silently print "not chosen".
func parseEndState(raw string) (*EndState, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	state := EndState(raw)
	switch state {
	case EndStateReplace, EndStateBindings, EndStateScaffold:
		return &state, nil
	default:
		return nil, fmt.Errorf("golang-anything.json: unknown end_state %q (want replace, bindings or scaffold)", raw)
	}
}

// acceptedNote explains cases counted in matched that were not exact. The wording and singular /
// plural agree with the card's headline and Markdown table.
func acceptedNote(accepted, total int) (string, bool) {
	if accepted <= 0 {
		return "", false
	}
	noun := "differences"
	if accepted == 1 {
		noun = "difference"
	}
	verb := "are"
	if total == 1 {
		verb = "is"
	}
	return fmt.Sprintf("%d of %s %s accepted as known %s (%s), not matches",
		accepted, count(total, "case"), verb, noun, recording.KnownDiffsFile), true
}

// intendedDiffs reads known-diffs.jsonl for reviewers. Entries with a class are named by the
// class, not by a missing argument list; actual inputs stay in the file and in the crate.
func intendedDiffs(dir string) ([]Intended, error) {
	located, err := recording.KnownDiffsAt(dir)
	if err != nil {
		return nil, err
	}
	out := make([]Intended, 0, len(located))
	for _, item := range located {
		entry := item.Entry
		fn, _ := entry["fn"].(string)
		reason, _ := entry["reason"].(string)
		args := "null"
		if when, ok := entry["when"].(string); ok {
			args = "every input, when " + when
		} else if raw, ok := entry["args"].(json.RawMessage); ok {
			if compact, err := compactJSON(raw); err == nil {
				args = compact
			}
		} else if raw, ok := entry["args"]; ok {
			if encoded, err := json.Marshal(raw); err == nil {
				args = string(encoded)
			}
		}
		out = append(out, Intended{Function: fn, Args: args, Reason: reason})
	}
	return out, nil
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
	Unit           string   `json:"unit"`
	Crate          string   `json:"crate"`
	Language       string   `json:"language"`
	EndState       string   `json:"end_state"`
	Root           string   `json:"root"`
	Kind           string   `json:"kind"`
	Files          []string `json:"files"`
	FloatTolerance *float64 `json:"float_tolerance"`
	IgnoreKeyOrder bool     `json:"ignore_key_order"`
	Messages       bool     `json:"messages"`
	NoMessages     bool     `json:"no_messages"`
	JsOnly         []Kept   `json:"js_only"`
	Exports        []struct {
		Name       string `json:"name"`
		ThrowLines []int  `json:"throw_lines"`
		Blocked    string `json:"blocked"`
	} `json:"exports"`
	Classes []struct {
		Name string `json:"name"`
	} `json:"classes"`
}

// FunctionNames lists the exports a reviewer sees on the card.
func (m manifest) FunctionNames() []string {
	out := make([]string, 0, len(m.Exports))
	for _, e := range m.Exports {
		out = append(out, e.Name)
	}
	return out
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
	fmt.Fprintf(&b, "| Comparison | %s |\n", comparisonText(c.Comparison))
	if c.Accepted > 0 {
		exact := c.Matched - min(c.Accepted, c.Matched)
		fmt.Fprintf(&b, "| Recorded cases matched | %d / %d exactly, %d accepted as known %s |\n",
			exact, c.Cases, c.Accepted, knownDifferences(c.Accepted))
	} else {
		fmt.Fprintf(&b, "| Recorded cases matched | %d / %d (%.1f%%) |\n", c.Matched, c.Cases, c.Rate())
	}
	if c.nothingTimed() {
		b.WriteString("| Speedup, call included | nothing to compare |\n")
	} else {
		fmt.Fprintf(&b, "| Speedup, call included | %s (geometric mean) |\n", tableSpeed(c.Speedup))
	}
	fmt.Fprintf(&b, "| Fallback to the original | %s (%d of %s) |\n",
		fallbackPercent(c.FallbackCases, c.Cases), c.FallbackCases, count(c.Cases, "recorded case"))
	fmt.Fprintf(&b, "| Throw paths with a recorded failing case | %d of %d |\n", c.CoveredThrows, c.Throws)
	fmt.Fprintf(&b, "| Bridge | %s |\n", c.Bridge)
	fmt.Fprintf(&b, "| Switched on | %s |\n", switchState(c.Enabled))
	fmt.Fprintf(&b, "| End state | %s |\n", endStateText(c.EndState))
	fmt.Fprintf(&b, "| Measured | %s on %s |\n", c.At, c.Machine)
	if len(c.Blocked) > 0 {
		fmt.Fprintf(&b, "| Stays in the original | %s |\n", strings.Join(c.Blocked, "; "))
	}
	b.WriteString("\n")
	for _, note := range c.Notes {
		fmt.Fprintf(&b, "Note: %s\n\n", escapeMarkdown(note))
	}
	if len(c.Bench) > 0 {
		b.WriteString("| Function | Cases | Original per call | Go per call | Speedup |\n| --- | ---: | ---: | ---: | ---: |\n")
		for _, r := range c.Bench {
			speed := tableSpeed(r.Speedup)
			if r.Failing {
				speed = "left out: cases do not match"
			}
			fmt.Fprintf(&b, "| `%s` | %d | %s | %s | %s |\n", r.Name, r.Cases,
				ns(r.OriginalNS), ns(r.PortNS), speed)
		}
		b.WriteString("\n")
	}
	if c.Matched < c.Cases && len(c.Differences) > 0 {
		b.WriteString("### Remaining differences\n\n| Cases | Id | Difference |\n| ---: | --- | --- |\n")
		for _, g := range c.Differences {
			fmt.Fprintf(&b, "| %d | `%s` | `%s` |\n", g.Cases, g.ID, escapeMarkdown(g.Label()))
		}
		b.WriteString("\n")
	}
	if len(c.Intended) > 0 {
		fmt.Fprintf(&b, "### Intended differences\n\nFrom `%s`: the port is meant to differ on these "+
			"inputs.\n\n| Function | Input | Reason |\n| --- | --- | --- |\n",
			recording.KnownDiffsFile)
		for _, i := range c.Intended {
			fmt.Fprintf(&b, "| `%s` | `%s` | %s |\n", i.Function, cell(i.Args), cell(i.Reason))
		}
		b.WriteString("\n")
	}
	if len(c.Kept) > 0 {
		language := c.Language
		if language == "" {
			language = "the original"
		}
		fmt.Fprintf(&b, "### Kept in %s\n\n| Export | Where | Reason |\n| --- | --- | --- |\n", language)
		for _, k := range c.Kept {
			fmt.Fprintf(&b, "| `%s` | `%s:%d` | %s |\n", k.Name, k.File, k.Line, cell(k.Reason))
		}
		b.WriteString("\n")
	}
	b.WriteString("Every number above comes from `golang-anything diff` and `golang-anything bench` on this crate; ")
	b.WriteString("regenerate with `golang-anything report " + c.Crate + "`.\n")
	return b.String()
}

// comparisonText drops the `comparison: ` prefix Markdown already says in its first column,
// leaving `exact` or `loosened: ...`; an empty comparison means exact.
func comparisonText(comparison string) string {
	if comparison == "" {
		return "exact"
	}
	return strings.TrimPrefix(strings.TrimPrefix(comparison, "comparison: "), "comparison ")
}

// compactJSON renders a listed argument value the way serde_json's Value::to_string does:
// without insignificant whitespace and without reordering object keys.
func compactJSON(raw json.RawMessage) (string, error) {
	var out bytes.Buffer
	if err := json.Compact(&out, raw); err != nil {
		return "", err
	}
	return out.String(), nil
}

func knownDifferences(n int) string {
	if n == 1 {
		return "difference"
	}
	return "differences"
}

func switchState(enabled *bool) string {
	if enabled == nil {
		return "not switched by `enable`"
	}
	if *enabled {
		return "on"
	}
	return "off"
}

func endStateText(state *EndState) string {
	if state == nil {
		return "not chosen"
	}
	if after := state.AfterCutOver(); after != "" {
		return fmt.Sprintf("%s: %s", state.Name(), after)
	}
	return state.Name()
}

func escapeMarkdown(s string) string {
	return strings.NewReplacer("`", "'", "|", "\\|").Replace(s)
}

// cell makes text safe inside a Markdown table cell, flattening line endings first.
func cell(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return escapeMarkdown(s)
}

// svg draws the card: the original and Go panels, the verdict, and the limits of that verdict.
// The shape follows upstream's light report card, using only the measurements Go's report has.
func (c Card) svg() string {
	const width, height = 1200, 600
	const font = "-apple-system, BlinkMacSystemFont, 'Segoe UI', Helvetica, Arial, sans-serif"
	const mono = "ui-monospace, SFMono-Regular, Menlo, Consolas, monospace"

	accent := "#e8561a"
	if c.Matched != c.Cases || c.Cases == 0 || c.Accepted > 0 {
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
	exact := c.Matched - min(c.Accepted, c.Matched)
	headline := fmt.Sprintf("%d of %s match the original", c.Matched, count(c.Cases, "recorded case"))
	if c.Cases > 0 && c.Matched == c.Cases && c.Accepted == 0 {
		headline = "Same result as the original on all " + count(c.Cases, "recorded case")
	}
	if c.Accepted > 0 {
		headline = fmt.Sprintf("%d of %s match, %d accepted as known %s",
			exact, count(c.Cases, "recorded case"), c.Accepted, knownDifferences(c.Accepted))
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
	label := fmt.Sprintf("%s: %d of %s match", c.Crate, exact, count(c.Cases, "recorded case"))
	if c.Accepted > 0 {
		label += fmt.Sprintf(", %d accepted as known %s", c.Accepted, knownDifferences(c.Accepted))
	}
	label += ", " + speed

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
	footer := measured
	if comparison := strings.TrimSpace(c.Comparison); comparison != "" && comparison != "comparison: exact" {
		footer = comparison
	}
	fmt.Fprintf(&b, `<text x="600" y="528" font-size="16" fill="#b45309" text-anchor="middle">%s</text>`+"\n", esc(footer))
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
