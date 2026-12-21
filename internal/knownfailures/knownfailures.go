// Package knownfailures ports known-failures.txt parsing and progress rendering from known_failures.rs.
package knownfailures

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	mh "github.com/XiaoBinGan/golang-anything/internal/mismatch"
)

const (
	File        = "known-failures.txt"
	History     = ".golang-anything/progress.jsonl"
	HistoryRuns = 100
)

const header = "# Cases the port does not match yet, one `<function> <case>` per line; the case is the hash\n" +
	"# `golang-anything diff --redact` prints for its arguments. `diff` and `gate` count a listed case\n" +
	"# that fails as a known failure. A listed case that passes fails the gate until its line is\n" +
	"# deleted (`golang-anything diff --prune-known-failures` deletes every such line).\n"

// Entry is one line of known-failures.txt.
type Entry struct {
	Line    int    `json:"line"`
	Name    string `json:"name"`
	Case    string `json:"case"`
	Written string `json:"written"`
}

// ID returns "<function> <case>".
func (e Entry) ID() string { return e.Name + " " + e.Case }

// Fixed is a listed case that no longer fails.
type Fixed struct {
	Line  int    `json:"line"`
	Entry string `json:"entry"`
}

// Progress is the known-failure summary printed by diff and gate.
type Progress struct {
	Passing      int     `json:"passing"`
	KnownFailing int     `json:"known_failing"`
	Failing      int     `json:"failing"`
	Total        int     `json:"total"`
	Listed       int     `json:"listed"`
	Fixed        []Fixed `json:"fixed,omitempty"`
}

// Redact removes argument comments from fixed entries.
func (p *Progress) Redact() {
	for i := range p.Fixed {
		if k := strings.IndexByte(p.Fixed[i].Entry, '#'); k >= 0 {
			p.Fixed[i].Entry = strings.TrimRight(p.Fixed[i].Entry[:k], " ")
		}
	}
}

// Line renders the one-line progress summary.
func (p Progress) Line() string {
	unit := "cases"
	if p.Total == 1 {
		unit = "case"
	}
	return fmt.Sprintf("passing %d, known-failing %d, failing %d of %d %s", p.Passing, p.KnownFailing, p.Failing, p.Total, unit)
}

// FixedLines returns one deletion instruction per fixed entry.
func (p Progress) FixedLines() []string {
	out := make([]string, len(p.Fixed))
	for i, f := range p.Fixed {
		out[i] = fmt.Sprintf("%s:%d: `%s` no longer fails (it passes, or the recording no longer has it): delete this line", File, f.Line, f.Entry)
	}
	return out
}

// Read loads entries from <crate>/known-failures.txt.
func Read(crateDir string) ([]Entry, error) {
	raw, err := os.ReadFile(filepath.Join(crateDir, File))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return Parse(string(raw))
}

// Parse accepts `<function> <16 hex digits>` per line, skipping blanks and # comments.
func Parse(text string) ([]Entry, error) {
	text = strings.TrimPrefix(text, "\ufeff")
	var entries []Entry
	seen := map[string]int{}
	for i, raw := range strings.Split(text, "\n") {
		line := i + 1
		body := raw
		if k := strings.IndexByte(body, '#'); k >= 0 {
			body = body[:k]
		}
		body = strings.TrimSpace(body)
		if body == "" {
			continue
		}
		fields := strings.Fields(body)
		if len(fields) != 2 {
			return nil, fmt.Errorf("line %d: `%s` is not `<function> <case>` (the case is the 16-digit hash `diff --redact` prints)", line, body)
		}
		name, hash := fields[0], strings.ToLower(fields[1])
		if len(hash) != 16 {
			return nil, fmt.Errorf("line %d: `%s` is not a case hash (16 hex digits, as `diff --redact` prints)", line, fields[1])
		}
		for _, c := range hash {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return nil, fmt.Errorf("line %d: `%s` is not a case hash (16 hex digits, as `diff --redact` prints)", line, fields[1])
			}
		}
		key := name + " " + hash
		if first, ok := seen[key]; ok {
			return nil, fmt.Errorf("line %d: `%s %s` is listed on line %d already", line, name, hash, first)
		}
		seen[key] = line
		entries = append(entries, Entry{Line: line, Name: name, Case: hash, Written: strings.TrimSpace(raw)})
	}
	return entries, nil
}

// Header returns the file header for a new known-failures.txt.
func Header() string { return header }

// Mismatch is the subset of a diff mismatch needed to write known-failures.txt.
type Mismatch struct {
	Fn   string `json:"fn"`
	Args any    `json:"args"`
}

func preview(name string, args any) string {
	raw, _ := json.Marshal(args)
	text := name + "(" + string(raw) + ")"
	rs := []rune(text)
	if len(rs) > 60 {
		text = string(rs[:60]) + "..."
	}
	return strings.ReplaceAll(strings.ReplaceAll(text, "\n", " "), "\r", " ")
}

// Listing renders every unique failing mismatch as a known-failures list.
func Listing(mismatches []Mismatch) (string, int) {
	var b strings.Builder
	b.WriteString(Header())
	seen := map[string]bool{}
	for _, m := range mismatches {
		if m.Fn == "" || strings.ContainsAny(m.Fn, " \t\r\n#") {
			continue
		}
		h := mh.Hash(m.Args)
		key := m.Fn + " " + h
		if seen[key] {
			continue
		}
		seen[key] = true
		fmt.Fprintf(&b, "%s  # %s\n", key, preview(m.Fn, m.Args))
	}
	return b.String(), len(seen)
}

// Write replaces known-failures.txt with mismatches, removing it when nothing fails.
func Write(crateDir string, mismatches []Mismatch) (int, error) {
	text, n := Listing(mismatches)
	path := filepath.Join(crateDir, File)
	if n == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return 0, err
		}
		return 0, nil
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		return 0, err
	}
	return n, nil
}

// Prune deletes fixed entries from known-failures.txt by line number, preserving other lines.
func Prune(crateDir string, fixed []Fixed) (int, error) {
	if len(fixed) == 0 {
		return 0, nil
	}
	path := filepath.Join(crateDir, File)
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	lines := strings.Split(string(raw), "\n")
	drop := map[int]bool{}
	for _, f := range fixed {
		drop[f.Line] = true
	}
	out := make([]string, 0, len(lines))
	for i, line := range lines {
		if !drop[i+1] {
			out = append(out, line)
		}
	}
	if err := os.WriteFile(path, []byte(strings.Join(out, "\n")), 0o644); err != nil {
		return 0, err
	}
	return len(drop), nil
}

// Run is one gate history entry.
type Run struct {
	At           string `json:"at"`
	Commit       string `json:"commit,omitempty"`
	Passing      int    `json:"passing"`
	KnownFailing int    `json:"known_failing"`
	Failing      int    `json:"failing"`
	Total        int    `json:"total"`
	Passed       bool   `json:"passed"`
}

func (r Run) sameCounts(o Run) bool {
	return r.Commit == o.Commit && r.Passing == o.Passing && r.KnownFailing == o.KnownFailing &&
		r.Failing == o.Failing && r.Total == o.Total && r.Passed == o.Passed
}

// ReadHistory reads progress.jsonl oldest first, skipping malformed lines.
func ReadHistory(crateDir string) []Run {
	raw, err := os.ReadFile(filepath.Join(crateDir, History))
	if err != nil {
		return nil
	}
	var runs []Run
	for _, line := range strings.Split(string(raw), "\n") {
		var r Run
		if json.Unmarshal([]byte(line), &r) == nil {
			runs = append(runs, r)
		}
	}
	return runs
}

// Append records a run, replacing an identical tail and keeping only the last HistoryRuns.
func Append(crateDir string, run Run) error {
	runs := ReadHistory(crateDir)
	if len(runs) > 0 && runs[len(runs)-1].sameCounts(run) {
		runs[len(runs)-1] = run
	} else {
		runs = append(runs, run)
	}
	if len(runs) > HistoryRuns {
		runs = runs[len(runs)-HistoryRuns:]
	}
	var b strings.Builder
	for _, r := range runs {
		raw, err := json.Marshal(r)
		if err != nil {
			return err
		}
		b.Write(raw)
		b.WriteByte('\n')
	}
	path := filepath.Join(crateDir, History)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

// HistoryReport is the JSON shape of gate history.
type HistoryReport struct {
	Schema string `json:"schema"`
	File   string `json:"file"`
	Runs   []Run  `json:"runs"`
}

// HistoryReport builds the gate-history report.
func GetHistoryReport(crateDir string) HistoryReport {
	return HistoryReport{Schema: "golang-anything/gate-history@1", File: History, Runs: ReadHistory(crateDir)}
}

// HistoryText renders the history table.
func HistoryText(h HistoryReport) string {
	if len(h.Runs) == 0 {
		return "no gate runs in " + h.File + " yet\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d gate run(s) in %s (oldest first)\n", len(h.Runs), h.File)
	var first, last Run
	first, last = h.Runs[0], h.Runs[len(h.Runs)-1]
	fmt.Fprintf(&b, "passing %d -> %d, known-failing %d -> %d, failing %d -> %d\n",
		first.Passing, last.Passing, first.KnownFailing, last.KnownFailing, first.Failing, last.Failing)
	return b.String()
}
