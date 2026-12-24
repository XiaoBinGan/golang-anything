package mapdoc

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/state"
)

// This file ports the receipt-aware planning core of rust-anything's src/port_map.rs. It keeps
// the existing Render/Run/Write API untouched and adds a typed plan that can also be rendered on
// its own. Collection of the full upstream evidence set (audit log, fingerprints, saved benches)
// is deliberately outside this bounded port; callers can provide those fields directly.

// Stage is the lifecycle state of one port. A saved result only counts when it is current for the
// port version; a newer port therefore turns an old green receipt back into work to do.
type Stage int

const (
	StageUntrusted Stage = iota
	StageNotRecorded
	StageChanged
	StageRecorded
	StageDiffers
	StageMatching
	StageGateFailed
	StageGatePassed
	StageLoggedFailed
	StageLoggedPassed
)

// String is the human-facing word printed in the map.
func (s Stage) String() string {
	switch s {
	case StageUntrusted:
		return "recording not trusted"
	case StageNotRecorded:
		return "not recorded"
	case StageChanged:
		return "original changed"
	case StageRecorded:
		return "recorded"
	case StageDiffers:
		return "differs"
	case StageMatching:
		return "matching"
	case StageGateFailed:
		return "gate failed"
	case StageGatePassed:
		return "gate passed"
	case StageLoggedFailed:
		return "gate failed in the log"
	case StageLoggedPassed:
		return "gate passed in the log"
	default:
		return "unknown"
	}
}

// Urgency orders next steps: trust problems first, finished ports last.
func (s Stage) Urgency() int {
	switch s {
	case StageUntrusted:
		return 0
	case StageChanged:
		return 1
	case StageGateFailed:
		return 2
	case StageLoggedFailed:
		return 3
	case StageDiffers:
		return 4
	case StageMatching:
		return 5
	case StageRecorded:
		return 6
	case StageNotRecorded:
		return 7
	case StageLoggedPassed:
		return 8
	case StageGatePassed:
		return 9
	default:
		return 10
	}
}

// Recorded reports whether this stage has a recording behind it.
func (s Stage) Recorded() bool {
	switch s {
	case StageRecorded, StageDiffers, StageMatching, StageGateFailed, StageGatePassed,
		StageLoggedFailed, StageLoggedPassed:
		return true
	default:
		return false
	}
}

// Standing is the freshness of a saved result. The empty value means current, preserving the
// simple zero-value Port used by callers that do not persist confidence receipts.
type Standing string

const (
	StandingCurrent Standing = "current"
)

func stillHolds(status Standing) bool { return status == "" || status == StandingCurrent }

// Count is a matched/total pair from a diff or a gate.
type Count struct {
	Matched int `json:"matched"`
	Total   int `json:"total"`
}

// Saved records which port version a diff receipt belongs to.
type Saved struct {
	At   string `json:"at"`
	Port string `json:"port"`
}

// Gate is the part of the last gate receipt the map needs.
type Gate struct {
	Passed   bool     `json:"passed"`
	Failed   []string `json:"failed,omitempty"`
	Behavior *Count   `json:"behavior,omitempty"`
	At       string   `json:"at"`
	Port     string   `json:"port"`
}

// LoggedGate is a gate outcome read from the audit log rather than run here.
type LoggedGate struct {
	Passed bool   `json:"passed"`
	At     string `json:"at"`
	Port   string `json:"port"`
}

// Bench is the timing evidence from a report.
type Bench struct {
	Speedup float64 `json:"speedup"`
	At      string  `json:"at"`
	Port    string  `json:"port"`
}

// Port is one crate that ports an analyzed unit.
type Port struct {
	Unit              string      `json:"unit"`
	CrateDir          string      `json:"crate"`
	Language          string      `json:"language,omitempty"`
	LanguageName      string      `json:"language_name,omitempty"`
	Kind              string      `json:"kind,omitempty"`
	PortVersion       string      `json:"port,omitempty"`
	Enabled           bool        `json:"enabled"`
	InRust            []string    `json:"in_rust,omitempty"`
	KeptInOriginal    []string    `json:"kept_in_original,omitempty"`
	Cases             int         `json:"cases"`
	RecordingBytes    int64       `json:"recording_bytes,omitempty"`
	Recorded          bool        `json:"recorded"`
	CanEnable         bool        `json:"can_enable"`
	Files             []string    `json:"files,omitempty"`
	LastDiff          *Count      `json:"last_diff,omitempty"`
	LastDiffAt        *Saved      `json:"last_diff_at,omitempty"`
	LastGate          *Gate       `json:"last_gate,omitempty"`
	LastDiffStatus    Standing    `json:"last_diff_status,omitempty"`
	LastGateStatus    Standing    `json:"last_gate_status,omitempty"`
	LoggedGate        *LoggedGate `json:"logged_gate,omitempty"`
	GateFailedUnbuilt bool        `json:"-"`
	Lifted            bool        `json:"-"`
	LastBench         *Bench      `json:"last_bench,omitempty"`
	ChangedUpstream   string      `json:"changed_upstream,omitempty"`
	RecordingProblems []string    `json:"recording_problems,omitempty"`
}

// Unported is a unit analyze found with no crate covering it.
type Unported struct {
	Unit      string   `json:"unit"`
	Loc       int      `json:"loc"`
	Readiness int      `json:"readiness"`
	Exports   int      `json:"exports"`
	Status    string   `json:"status"`
	Reasons   []string `json:"reasons,omitempty"`
}

// Glue is a whole-app wrapper that answers in Go and possibly falls back to the original.
type Glue struct {
	File      string `json:"file"`
	FallsBack bool   `json:"falls_back"`
}

// Plan is the typed port map. One unit may have several ports, so PortedUnits counts unique units.
type Plan struct {
	Schema          string     `json:"schema"`
	Root            string     `json:"root"`
	Ports           []Port     `json:"ports"`
	NotPorted       []Unported `json:"not_ported"`
	Glue            []Glue     `json:"glue,omitempty"`
	CrateErrors     []string   `json:"crate_errors,omitempty"`
	CoveredByBroken int        `json:"covered_by_broken,omitempty"`
	AnalyzeError    string     `json:"analyze_error,omitempty"`
	NoSource        string     `json:"no_source,omitempty"`
}

// PortedUnits counts unique unit ids with at least one port.
func (m *Plan) PortedUnits() int {
	seen := make(map[string]struct{}, len(m.Ports))
	for _, p := range m.Ports {
		seen[p.Unit] = struct{}{}
	}
	return len(seen)
}

// Changed counts ports whose original changed after recording.
func (m *Plan) Changed() int {
	n := 0
	for _, p := range m.Ports {
		if p.ChangedUpstream != "" {
			n++
		}
	}
	return n
}

// Untrusted counts ports whose recording cannot be trusted for a reason other than changes.
func (m *Plan) Untrusted() int {
	n := 0
	for _, p := range m.Ports {
		if len(p.RecordingProblems) > 0 {
			n++
		}
	}
	return n
}

// Total is the denominator of ported progress: ported units plus remaining and covered-by-broken
// units. Analyze errors leave it at whatever could still be counted.
func (m *Plan) Total() int {
	return m.PortedUnits() + len(m.NotPorted) + m.CoveredByBroken
}

// NothingToMap reports the empty-input case that should not be written as a map.
func (m *Plan) NothingToMap() bool {
	return m.NoSource != "" && len(m.Ports) == 0 && len(m.NotPorted) == 0 &&
		m.CoveredByBroken == 0 && len(m.Glue) == 0 && len(m.CrateErrors) == 0 &&
		m.AnalyzeError == ""
}

// CurrentDiff returns the last diff only when its confidence and port version still apply.
func (p *Port) CurrentDiff() (Count, bool) {
	if p == nil || p.LastDiff == nil || !stillHolds(p.LastDiffStatus) {
		return Count{}, false
	}
	if p.LastDiffAt != nil && p.LastDiffAt.Port != p.PortVersion {
		return Count{}, false
	}
	return *p.LastDiff, true
}

// Stage derives the one status word for a port. Precedence follows the upstream map: untrusted
// recording, missing recording, changed original, a current gate, then diff and log evidence.
func (p *Port) Stage() Stage {
	if p == nil {
		return StageNotRecorded
	}
	if len(p.RecordingProblems) > 0 {
		return StageUntrusted
	}
	if !p.Recorded {
		return StageNotRecorded
	}
	if p.ChangedUpstream != "" {
		return StageChanged
	}
	if g := p.LastGate; g != nil && g.Port == p.PortVersion &&
		(stillHolds(p.LastGateStatus) || p.GateFailedUnbuilt) {
		if g.Passed {
			return StageGatePassed
		}
		return StageGateFailed
	}
	logged := p.LoggedGate != nil && p.LoggedGate.Port == p.PortVersion
	diff, hasDiff := p.CurrentDiff()
	if hasDiff && diff.Total > 0 && diff.Matched != diff.Total {
		return StageDiffers
	}
	if logged && !p.LoggedGate.Passed {
		return StageLoggedFailed
	}
	if logged {
		return StageLoggedPassed
	}
	if hasDiff && diff.Total > 0 {
		return StageMatching
	}
	return StageRecorded
}

// MatchesOriginal reports proven behavioral parity. A lifted port's static gate pass is not proof
// that the generated Go reproduces the original, but a current matching diff still is.
func (p *Port) MatchesOriginal() bool {
	s := p.Stage()
	if s == StageGatePassed && !p.Lifted {
		return true
	}
	if !s.Recorded() {
		return false
	}
	diff, ok := p.CurrentDiff()
	return ok && diff.Total > 0 && diff.Matched == diff.Total
}

// NextStep is the concrete action for a port, or false when there is nothing left to do.
func (p *Port) NextStep() (string, bool) {
	if p == nil {
		return "", false
	}
	c := p.CrateDir
	switch p.Stage() {
	case StageUntrusted, StageNotRecorded:
		return fmt.Sprintf("record it with `golang-anything record %s`", c), true
	case StageChanged:
		return fmt.Sprintf("record it again with `golang-anything record %s`, then diff it", c), true
	case StageRecorded:
		return fmt.Sprintf("diff it with `golang-anything diff %s`", c), true
	case StageDiffers:
		return fmt.Sprintf("fix the port until `golang-anything diff %s` matches", c), true
	case StageMatching:
		return fmt.Sprintf("gate it with `golang-anything gate %s`", c), true
	case StageGateFailed:
		failed := listItems(p.LastGate.failed())
		if failed == "-" {
			return fmt.Sprintf("fix the port, then run `golang-anything gate %s`", c), true
		}
		return fmt.Sprintf("fix %s, then run `golang-anything gate %s`", failed, c), true
	case StageLoggedFailed:
		return fmt.Sprintf("run `golang-anything gate %s` here and fix what it names", c), true
	case StageLoggedPassed:
		return fmt.Sprintf("check it on this machine with `golang-anything gate %s`", c), true
	case StageGatePassed:
		if p.CanEnable && !p.Enabled {
			return fmt.Sprintf("switch it on with `golang-anything enable %s`", c), true
		}
		if p.LastBench == nil {
			return fmt.Sprintf("measure the speedup with `golang-anything report %s`", c), true
		}
	}
	return "", false
}

func (g *Gate) failed() []string {
	if g == nil {
		return nil
	}
	return g.Failed
}

// NextAction is one ordered port next step.
type NextAction struct {
	Unit  string
	Stage Stage
	Step  string
}

// NextActions sorts port steps by urgency, retaining map order for equal urgency.
func (m *Plan) NextActions() []NextAction {
	var steps []NextAction
	for i := range m.Ports {
		p := &m.Ports[i]
		if step, ok := p.NextStep(); ok {
			steps = append(steps, NextAction{Unit: p.Unit, Stage: p.Stage(), Step: step})
		}
	}
	sort.SliceStable(steps, func(i, j int) bool {
		return steps[i].Stage.Urgency() < steps[j].Stage.Urgency()
	})
	return steps
}

// NextLine renders the most urgent next step, then the first unit analyze suggests porting, or a
// finished sentence. An empty string means there is nothing useful to suggest.
func (m *Plan) NextLine(repo string) string {
	steps := m.NextActions()
	if len(steps) > 0 {
		first := steps[0]
		line := fmt.Sprintf("**Next:** `%s` (%s): %s.", first.Unit, first.Stage, first.Step)
		if more := len(steps) - 1; more > 0 {
			line += fmt.Sprintf(" %d more %s a next step in the table below.", more, plural(more, "port has", "ports have"))
		}
		return line + "\n"
	}
	if m.AnalyzeError != "" {
		return ""
	}
	for _, u := range m.NotPorted {
		if u.Status != "keep" && u.Status != "blocked" {
			return fmt.Sprintf("**Next:** port `%s`, the unit `analyze` suggests first: `golang-anything bridge %s %s`.\n", u.Unit, repo, u.Unit)
		}
	}
	if len(m.Ports) > 0 {
		return "**Next:** nothing left. Every port passed its gate, and every other unit stays in the original on purpose.\n"
	}
	return ""
}

// ProgressRow is one generated stage progress line. Progress is the rendered bar and percent.
type ProgressRow struct {
	Name     string
	Done     int
	Of       int
	One      string
	Many     string
	Progress string
}

// Progress is the stage overview. A row is present only when its denominator is non-zero.
func (m *Plan) Progress() []ProgressRow {
	var rows []ProgressRow
	add := func(name string, done, of int, one, many string) {
		rows = append(rows, ProgressRow{Name: name, Done: done, Of: of, One: one, Many: many, Progress: bar(done, of)})
	}
	if m.AnalyzeError == "" {
		if total := m.Total(); total > 0 {
			add("Ported", m.PortedUnits(), total, "unit", "units")
		}
	}
	if n := len(m.Ports); n > 0 {
		count := func(want func(*Port) bool) int {
			c := 0
			for i := range m.Ports {
				if want(&m.Ports[i]) {
					c++
				}
			}
			return c
		}
		add("Recorded", count(func(p *Port) bool { return p.Stage().Recorded() }), n, "port", "ports")
		add("Matching the original", count((*Port).MatchesOriginal), n, "port", "ports")
		add("Gate passed", count(func(p *Port) bool { return p.Stage() == StageGatePassed }), n, "port", "ports")
		if logged := count(func(p *Port) bool { return p.Stage() == StageLoggedPassed }); logged > 0 {
			add("Gate passed in the log, not checked here", logged, n, "port", "ports")
		}
		if switchable := count(func(p *Port) bool { return p.CanEnable }); switchable > 0 {
			add("Switched on", count(func(p *Port) bool { return p.CanEnable && p.Enabled }), switchable, "port", "ports")
		}
	}
	return rows
}

// Markdown renders the bounded plan document. repo is the path shown in CLI hints; m.Root names
// the map and is used for relative crate display.
func (m *Plan) Markdown(repo string) string {
	var b strings.Builder
	name := filepath.Base(filepath.Clean(m.Root))
	if name == "." || name == string(filepath.Separator) || name == "" {
		name = m.Root
	}
	fmt.Fprintf(&b, "# Port map: %s\n\n", name)
	if m.NothingToMap() {
		fmt.Fprintf(&b, "Nothing to map under `%s`: %s.\n", repo, m.NoSource)
		return b.String()
	}
	ported, total := m.PortedUnits(), m.Total()
	if total == 0 && m.AnalyzeError == "" {
		fmt.Fprintf(&b, "`analyze` found no unit to port under `%s`, and no unit has a Go port: `golang-anything analyze %s` says why.\n\n", repo, repo)
	} else {
		denom := fmt.Sprint(total)
		if m.AnalyzeError != "" {
			denom = "the"
		}
		verb := "units have"
		if total == 1 && m.AnalyzeError == "" {
			verb = "unit has"
		}
		fmt.Fprintf(&b, "%d of %s %s a Go port", ported, denom, verb)
		switch {
		case len(m.Ports) == 0:
			b.WriteString(".\n\n")
		case m.Changed() == 0 && !anyRecorded(m.Ports):
			b.WriteString("; none recorded yet.\n\n")
		case m.Changed() == 0:
			b.WriteString("; no original changed since it was recorded.\n\n")
		case m.Changed() == 1:
			b.WriteString("; **1 changed upstream** since it was recorded: re-record it and run `diff`.\n\n")
		default:
			fmt.Fprintf(&b, "; **%d changed upstream** since they were recorded: re-record them and run `diff`.\n\n", m.Changed())
		}
	}
	if n := m.Untrusted(); n > 0 {
		fmt.Fprintf(&b, "**%d %s cannot be trusted** (fingerprint missing, cases edited, removed or dropped): `golang-anything record` it again.\n\n", n, plural(n, "recording", "recordings"))
	}
	if rows := m.Progress(); len(rows) > 0 {
		b.WriteString("| Stage | Done | Progress |\n| --- | ---: | --- |\n")
		for _, row := range rows {
			fmt.Fprintf(&b, "| %s | %d of %d %s | %s |\n", row.Name, row.Done, row.Of, plural(row.Of, row.One, row.Many), row.Progress)
		}
		b.WriteString("\n")
	}
	if line := m.NextLine(repo); line != "" {
		b.WriteString(line)
		b.WriteString("\n")
	}
	if len(m.CrateErrors) > 0 {
		b.WriteString("## Crate folders that could not be read\n\n")
		for _, e := range m.CrateErrors {
			fmt.Fprintf(&b, "- %s\n", e)
		}
		b.WriteString("\n")
	}
	b.WriteString("## Ports\n\n")
	if len(m.Ports) == 0 {
		b.WriteString("None yet: `golang-anything bridge` starts one.\n\n")
	} else {
		b.WriteString("| Unit | Crate | Status | Cases | Last diff | Last gate | Next step |\n")
		b.WriteString("| --- | --- | --- | ---: | ---: | --- | --- |\n")
		for i := range m.Ports {
			p := &m.Ports[i]
			status := p.Stage().String()
			if p.Enabled {
				status += ", switched on"
			}
			next, ok := p.NextStep()
			if !ok {
				next = "none"
			}
			fmt.Fprintf(&b, "| `%s` | `%s` | %s | %d | %s | %s | %s |\n", p.Unit, p.CrateDir, status, p.Cases, diffCell(p), gateCell(p), next)
		}
		b.WriteString("\n")
	}
	if len(m.Glue) > 0 {
		b.WriteString("## Whole app\n\n| Glue | Runs |\n| --- | --- |\n")
		for _, g := range m.Glue {
			runs := "Go only"
			if g.FallsBack {
				runs = "Go, handing some cases to the original"
			}
			fmt.Fprintf(&b, "| `%s` | %s |\n", g.File, runs)
		}
		b.WriteString("\n")
	}
	b.WriteString("## Not ported yet\n\n")
	switch {
	case m.AnalyzeError != "":
		fmt.Fprintf(&b, "`analyze` could not list the units: %s\n\n", m.AnalyzeError)
	case total == 0:
		b.WriteString("No unit to port was found.\n\n")
	case len(m.NotPorted) == 0:
		b.WriteString("Every unit `analyze` found has a port.\n\n")
	default:
		b.WriteString("In the order `analyze` suggests.\n\n| Unit | Status | Lines | Exports | Readiness |\n| --- | --- | ---: | ---: | ---: |\n")
		for _, u := range m.NotPorted {
			fmt.Fprintf(&b, "| `%s` | %s | %d | %d | %d |\n", u.Unit, u.Status, u.Loc, u.Exports, u.Readiness)
		}
		b.WriteString("\n")
		var left []Unported
		var stays []Unported
		for _, u := range m.NotPorted {
			if u.Status == "keep" || u.Status == "blocked" {
				stays = append(stays, u)
			} else {
				left = append(left, u)
			}
		}
		if len(stays) > 0 {
			blocked, kept := 0, 0
			for _, u := range stays {
				if u.Status == "blocked" {
					blocked++
				} else {
					kept++
				}
			}
			fmt.Fprintf(&b, "%d of these units %s no port on purpose (%d blocked, %d kept in the original), so %d %s left to port:\n\n", len(stays), plural(len(stays), "has", "have"), blocked, kept, len(left), plural(len(left), "unit is", "units are"))
			for _, u := range stays {
				why := ""
				if len(u.Reasons) > 0 {
					reasons := make([]string, 0, len(u.Reasons))
					for _, r := range u.Reasons {
						reasons = append(reasons, strings.TrimSuffix(r, "."))
					}
					why = ", " + strings.Join(reasons, "; ")
				}
				fmt.Fprintf(&b, "- `%s`: %s%s\n", u.Unit, u.Status, why)
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

// BuildPlan collects the facts the Go map already has and leaves lifecycle evidence the map can
// not verify (fingerprints, audit gates, saved benches) for callers to fill in on Plan.Ports.
func BuildPlan(root string) (*Plan, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	rep, err := analyze.Run(abs)
	if err != nil {
		return nil, err
	}
	crates, err := cratesUnder(abs)
	if err != nil {
		return nil, err
	}
	plan := &Plan{Schema: state.Schema("map"), Root: abs, NotPorted: []Unported{}}
	for _, c := range crates {
		p := Port{
			Unit: c.Unit, CrateDir: filepath.ToSlash(relTo(abs, c.Dir)), Cases: c.Cases,
			Recorded: c.Cases > 0,
		}
		if c.Total > 0 {
			p.LastDiff = &Count{Matched: c.Match, Total: c.Total}
			p.LastDiffStatus = StandingCurrent
		}
		plan.Ports = append(plan.Ports, p)
	}
	for _, u := range rep.Units {
		covered := false
		for _, p := range plan.Ports {
			if coversUnit(p.Unit, u.ID, u.Files) {
				covered = true
				break
			}
		}
		if covered {
			continue
		}
		plan.NotPorted = append(plan.NotPorted, Unported{
			Unit: u.ID, Loc: u.Loc, Readiness: u.Readiness, Exports: len(u.Exports),
			Status: u.Status, Reasons: append([]string(nil), u.Notes...),
		})
	}
	return plan, nil
}

func coversUnit(unit, id string, files []string) bool {
	if unit == id {
		return true
	}
	for _, f := range files {
		if f == unit {
			return true
		}
	}
	return false
}

// RenderPlan is the generation entry point for the receipt-aware plan document. The existing
// Render entry point keeps its established PORT-MAP.md format.
func RenderPlan(root string) (string, error) {
	plan, err := BuildPlan(root)
	if err != nil {
		return "", err
	}
	return plan.Markdown(root), nil
}

func anyRecorded(ports []Port) bool {
	for i := range ports {
		if ports[i].Recorded {
			return true
		}
	}
	return false
}

func previous(savedPort string, p *Port) string {
	if savedPort == p.PortVersion {
		return ""
	}
	return " (previous port)"
}

func age(savedPort string, status Standing, p *Port) string {
	if prev := previous(savedPort, p); prev != "" {
		return prev
	}
	if !stillHolds(status) {
		return " (not current)"
	}
	return ""
}

func diffCell(p *Port) string {
	if p.LastDiff == nil {
		return "not run"
	}
	prev := ""
	if p.LastDiffAt != nil {
		prev = age(p.LastDiffAt.Port, p.LastDiffStatus, p)
	}
	return fmt.Sprintf("%d/%d%s", p.LastDiff.Matched, p.LastDiff.Total, prev)
}

func gateCell(p *Port) string {
	if log := p.LoggedGate; log != nil {
		outcome := "failed"
		if log.Passed {
			outcome = "passed"
		}
		suffix := ", not checked on this machine"
		if prev := previous(log.Port, p); prev != "" {
			suffix = prev
		}
		return fmt.Sprintf("%s on %s in the log%s", outcome, date(log.At), suffix)
	}
	if p.LastGate == nil {
		return "not run"
	}
	outcome := "failed"
	if p.LastGate.Passed {
		outcome = "passed"
	}
	return outcome + age(p.LastGate.Port, p.LastGateStatus, p)
}

func date(at string) string {
	if len(at) > 10 {
		return at[:10]
	}
	return at
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func listItems(items []string) string {
	if len(items) == 0 {
		return "-"
	}
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = "`" + item + "`"
	}
	return strings.Join(out, ", ")
}

func bar(n, of int) string {
	const width = 20
	if of <= 0 {
		return "`" + strings.Repeat("░", width) + "` 0%"
	}
	share := func(scale int) int {
		rounded := (n*scale + of/2) / of
		if n > 0 && rounded == 0 {
			return 1
		}
		if n < of && rounded == scale {
			return scale - 1
		}
		return rounded
	}
	filled := share(width)
	if filled < 0 {
		filled = 0
	}
	if filled > width {
		filled = width
	}
	return fmt.Sprintf("`%s%s` %d%%", strings.Repeat("█", filled), strings.Repeat("░", width-filled), share(100))
}
